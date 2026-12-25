package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis"
	"github.com/caelis-labs/caelis-bot/internal/caelisruntime"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

func TestRuntimeHomeIsolation(t *testing.T) {
	if len(os.Args) == 5 && os.Args[3] == "--app-home-probe" {
		outer := os.Args[len(os.Args)-1]
		home, err := os.UserHomeDir()
		if err != nil || home == outer || home != os.Getenv("HOME") || home != os.Getenv("USERPROFILE") || os.Getenv("CODEX_HOME") != filepath.Join(home, ".codex") {
			t.Fatal("inherited runtime home")
		}
		for _, key := range []string{"CODEX_BIN", "CAELIS_CODEX_SOCKET", "CAELIS_CONTROL_ENDPOINT", "CAELIS_BOT_PORTABLE_ROOT", "CAELIS_STORE"} {
			if os.Getenv(key) != "" {
				t.Fatal("inherited", key)
			}
		}
		for _, name := range []string{"codex", "caelis", "agy"} {
			path, err := exec.LookPath(name)
			if err != nil || filepath.Dir(path) != filepath.Join(home, "bin") {
				t.Fatal("unisolated CLI", name)
			}
		}
		store, err := caelisruntime.Store("")
		if err != nil || store != filepath.Join(home, ".caelis") {
			t.Fatal("unexpected default Store")
		}
		if err := os.WriteFile(filepath.Join(outer, "child"), []byte(home), 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	outer := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestRuntimeHomeIsolation$", "--", "--app-home-probe", outer)
	cmd.Env = append(os.Environ(),
		"HOME="+outer, "USERPROFILE="+outer, "PATH="+outer,
		"CODEX_HOME="+outer, "CODEX_BIN="+outer, "CAELIS_CODEX_SOCKET="+outer,
		"CAELIS_CONTROL_ENDPOINT="+outer, "CAELIS_BOT_PORTABLE_ROOT="+outer, "CAELIS_STORE="+outer)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("home isolation: %v %s", err, out)
	}
	child, err := os.ReadFile(filepath.Join(outer, "child"))
	if err != nil || len(child) == 0 {
		t.Fatal("missing child home receipt")
	}
	if _, err := os.Stat(string(child)); !os.IsNotExist(err) {
		t.Fatal("child home not removed")
	}
}

// Even an available Host must never see a request. Check discovery itself so
// a broken fixture cannot make the zero-request assertion pass vacuously.
func watchCatalogHost(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	var calls atomic.Int32
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(func() {
		host.Close()
		if n := calls.Load(); n != 0 {
			t.Errorf("unexpected Host requests: %d", n)
		}
	})
	dir := filepath.Join(home, ".caelis", "runtime", "service")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	discovery := fmt.Sprintf(`{"schema_version":"caelis.control.service-discovery/v1","principal_id":"fixture","instance_id":"mock","endpoint":%q}`, host.URL)
	for name, data := range map[string]string{"discovery.json": discovery, "auth.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := localstate.ProtectFile(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if d, _, err := caelis.Discover(api.RuntimeSettings{}); err != nil || d.Endpoint != host.URL {
		t.Fatal("Host sentinel not discoverable")
	}
}

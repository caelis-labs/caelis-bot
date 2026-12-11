package websurface

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/desktop"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/weixin"
)

const weixinPausePath = "/api/v1/channels/pause-weixin"

func weixinPauseFixture(t *testing.T) (string, func() (*Server, func())) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("Web service requires Unix private filesystem; Windows uses WSL")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("XDG_DATA_HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex"))

	root := t.TempDir()
	path := filepath.Join(root, "weixin.json")
	initial := json.RawMessage(`{"version":1,"enabled":true,"binding":"synthetic-pair","botId":"fixture-bot","ownerId":"fixture-owner","baseURL":"https://ilinkai.weixin.qq.com","inputs":{},"outputs":{}}`)
	if err := localstate.WriteConfirmed(path, initial); err != nil {
		t.Fatal(err)
	}

	open := func() (*Server, func()) {
		t.Helper()
		// Open the production services without starting the product or loading credentials.
		core, surface, err := desktop.NewHeadlessProduct(root, nil)
		if err != nil {
			t.Fatal(err)
		}
		s, err := New(Config{Directory: filepath.Join(root, "Web"), Origins: []string{testOrigin}},
			Services{Backend: backend.NewService(testEngine{}, func([]string) ([]api.InputFile, error) { return nil, nil }, nil, nil, nil), Surface: surface},
			fstest.MapFS{"web.html": {Data: []byte("Fixture")}})
		if err != nil {
			_ = core.Close()
			t.Fatal(err)
		}
		return s, sync.OnceFunc(func() {
			s.Close()
			if err := core.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	return path, open
}

func readWebWeixinStatus(t *testing.T, c *client) weixin.Status {
	t.Helper()
	w := c.request("/api/v1/channels/weixin-status", actionRequest{})
	var body struct{ Value weixin.Status }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &body) != nil || !body.Value.Paired {
		t.Fatalf("invalid Weixin status: %d %s", w.Code, w.Body)
	}
	return body.Value
}

func TestWeixinPauseWriteFailureKeepsOriginalWebReceipt(t *testing.T) {
	path, open := weixinPauseFixture(t)
	s, closeProduct := open()
	t.Cleanup(closeProduct)
	c := pairClient(t, s)
	if !readWebWeixinStatus(t, c).Enabled {
		t.Fatal("fixture did not start enabled")
	}

	failed := actionRequest{ID: "original-pause-write-failure"}
	assertRejected := func() {
		t.Helper()
		rejectedResponse(t, c.request(weixinPausePath, failed), "weixin_pause_not_applied")
		receipt := operationResponse(t, c.s, c, failed.ID)
		if receipt["state"] != "complete" || receipt["error"] != "operation_rejected" ||
			receipt["detail"] != "weixin_pause_not_applied" || receipt["value"] != nil {
			t.Fatalf("wrong original receipt: %v", receipt)
		}
	}

	// A directory at the destination deterministically rejects the atomic rename.
	savedPath := filepath.Join(filepath.Dir(path), "before-pause.json")
	if err := os.Rename(path, savedPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	assertRejected()
	afterFailure := readWebWeixinStatus(t, c)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(savedPath, path); err != nil {
		t.Fatal(err)
	}
	reopened, err := weixin.Open(filepath.Dir(path), weixin.Host{})
	if err != nil {
		t.Fatal(err)
	}
	durable := reopened.Status()
	reopened.Close()
	t.Logf("failed pause: receipt=complete/operation_rejected liveEnabled=%t reopenedEnabled=%t", afterFailure.Enabled, durable.Enabled)
	if !afterFailure.Enabled || !durable.Enabled || afterFailure.Phase != "connected" {
		t.Fatal("failed write changed the running channel while the persisted channel stayed enabled")
	}

	assertRejected()
	if !readWebWeixinStatus(t, c).Enabled {
		t.Fatal("reusing the original ID after storage recovery paused the channel")
	}
	fresh := actionRequest{ID: "fresh-pause-after-recovery"}
	w := c.request(weixinPausePath, fresh)
	receipt := operationResponse(t, s, c, fresh.ID)
	if w.Code != http.StatusOK || receipt["state"] != "complete" || receipt["error"] != "" {
		t.Fatalf("fresh pause did not succeed: %d %s, receipt=%v", w.Code, w.Body, receipt)
	}
	if paused := readWebWeixinStatus(t, c); paused.Enabled || paused.Phase != "paused" {
		t.Fatal("fresh pause did not stop the running channel")
	}

	closeProduct()
	s, closeProduct = open()
	t.Cleanup(closeProduct)
	c.s = s // Keep the original authenticated browser and request identity.
	if paused := readWebWeixinStatus(t, c); paused.Enabled || paused.Phase != "paused" {
		t.Fatal("fresh pause was lost after product and Web service reopen")
	}
	assertRejected()
	if settled := operationResponse(t, s, c, fresh.ID); settled["state"] != "complete" || settled["error"] != "" {
		t.Fatalf("fresh pause receipt was lost after reopen: %v", settled)
	}
	t.Log("recovered storage: original ID stayed rejected without pausing; fresh ID succeeded and remained paused after reopen")
}

func TestWeixinPauseParentSyncFailureStaysUnconfirmed(t *testing.T) {
	path, open := weixinPauseFixture(t)
	if os.Getuid() == 0 {
		t.Skip("requires an ordinary user's directory read permissions")
	}
	s, closeProduct := open()
	t.Cleanup(closeProduct)
	c := pairClient(t, s)
	if !readWebWeixinStatus(t, c).Enabled {
		t.Fatal("fixture did not start enabled")
	}
	root := filepath.Dir(path)
	// Child files can be created, replaced and read, but SyncParent cannot open the directory.
	if err := os.Chmod(root, 0300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0700) })
	sentinel := filepath.Join(root, "parent-sync-probe")
	var failure *localstate.WriteError
	err := localstate.WriteConfirmed(sentinel, true)
	if !errors.As(err, &failure) || failure.Stage != "parent_sync" || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected a native parent sync permission failure, got %v", err)
	}
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "true\n" {
		t.Fatalf("parent sync fault did not leave a readable replacement: %v", err)
	}
	failed := actionRequest{ID: "original-pause-parent-sync"}
	assertUnknown := func() {
		t.Helper()
		w := c.request(weixinPausePath, failed)
		var body map[string]string
		receipt := operationResponse(t, c.s, c, failed.ID)
		if w.Code != http.StatusConflict || json.Unmarshal(w.Body.Bytes(), &body) != nil ||
			len(body) != 1 || body["error"] != "operation_unconfirmed" ||
			receipt["state"] != "complete" || receipt["error"] != "operation_unconfirmed" || receipt["detail"] != nil {
			t.Fatalf("published pause incorrectly settled: %d %s, receipt=%v", w.Code, w.Body, receipt)
		}
	}
	assertUnknown()
	if live := readWebWeixinStatus(t, c); live.Enabled || live.Phase != "paused" {
		t.Fatal("running status did not follow the visible replacement")
	}
	var saved weixin.Status
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &saved) != nil || saved.Enabled {
		t.Fatalf("expected a readable paused replacement: %v", err)
	}

	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	closeProduct()
	s, closeProduct = open()
	t.Cleanup(closeProduct)
	c.s = s
	if reopened := readWebWeixinStatus(t, c); reopened.Enabled || reopened.Phase != "paused" {
		t.Fatal("reopened status did not follow the visible replacement")
	}
	assertUnknown()
	t.Log("parent_sync: endpoint 409, original receipt unconfirmed, live/file/reopen paused")
}

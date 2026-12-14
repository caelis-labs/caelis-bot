package hostfixture

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWindowsPrivateHostProfile(t *testing.T) {
	store := &Store{Root: t.TempDir()}
	store.IsolateRecoveryEnvironment(t)
	home := filepath.Join(store.Root, "home")
	for key, want := range map[string]string{
		"USERPROFILE":  home,
		"LOCALAPPDATA": filepath.Join(home, "AppData", "Local"),
		"APPDATA":      filepath.Join(home, "AppData", "Roaming"),
	} {
		info, err := os.Lstat(want)
		if err != nil || !info.IsDir() {
			t.Fatalf("missing private profile directory for %s", key)
		}
		if os.Getenv(key) != want || !slices.ContainsFunc(store.Env, func(entry string) bool {
			return strings.EqualFold(entry, key+"="+want)
		}) {
			t.Fatalf("private Host and reconnect must share %s", key)
		}
	}
}

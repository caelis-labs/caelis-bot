package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Remember only path names so live tests cannot opt back into the default Store.
var (
	launchingHome, _ = os.UserHomeDir()
	launchingCodex   = os.Getenv("CODEX_HOME")
	launchingGemini  = os.Getenv("GEMINI_HOME")
)

// Install once before m.Run. Parallel tests share an empty discovery environment,
// never the launching user's. Native fixtures own their own per-test Stores.
func runIsolated(run func() int) (code int) {
	root, err := os.MkdirTemp("", "bot-app-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() {
		if err := os.RemoveAll(root); err != nil {
			fmt.Fprintln(os.Stderr, err)
			code = 1
		}
	}()
	home, err := filepath.Abs(root)
	if err == nil {
		err = installRuntimeHome(home)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return run()
}

func installRuntimeHome(home string) error {
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		upper := strings.ToUpper(key)
		// Keep explicit integration switches and the state-I/O trace destination.
		if strings.HasPrefix(upper, "CAELIS_BOT_TEST_") || upper == "CAELIS_BOT_PERF_PROFILE" {
			continue
		}
		if strings.HasPrefix(upper, "CODEX_") || strings.HasPrefix(upper, "CAELIS_") ||
			strings.HasPrefix(upper, "OPENAI_") || strings.HasPrefix(upper, "GEMINI_") ||
			upper == "GOOGLE_API_KEY" || upper == "GOOGLE_APPLICATION_CREDENTIALS" {
			if err := os.Unsetenv(key); err != nil {
				return err
			}
		}
	}
	bin := filepath.Join(home, "bin")
	paths := map[string]string{
		"HOME": home, "USERPROFILE": home, "CFFIXED_USER_HOME": home,
		"APPDATA": filepath.Join(home, "AppData", "Roaming"), "LOCALAPPDATA": filepath.Join(home, "AppData", "Local"),
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"), "XDG_DATA_HOME": filepath.Join(home, ".local", "share"),
		"XDG_CACHE_HOME": filepath.Join(home, ".cache"), "XDG_RUNTIME_DIR": filepath.Join(home, "run"),
		"CODEX_HOME": filepath.Join(home, ".codex"), "GEMINI_HOME": home, "PATH": bin,
	}
	for key, path := range paths {
		if err := os.MkdirAll(path, 0700); err != nil {
			return err
		}
		if err := os.Setenv(key, path); err != nil {
			return err
		}
	}

	// Empty PATH alone still permits /opt/homebrew and /usr/local fallbacks.
	for _, name := range []string{"codex", "caelis", "agy"} {
		if runtime.GOOS == "windows" {
			// Invalid executable stops lookup without launching a process.
			name += ".exe"
		}
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 127\n"), 0700); err != nil {
			return err
		}
	}
	if runtime.GOOS == "windows" {
		if err := os.Setenv("PATHEXT", ".EXE;.COM;.BAT;.CMD"); err != nil {
			return err
		}
		return os.Setenv("PATH", bin+";"+filepath.Join(os.Getenv("SystemRoot"), "System32"))
	}
	return os.Setenv("PATH", bin+":/usr/bin:/bin")
}

func requiredTestPath(t *testing.T, key string) string {
	t.Helper()
	p := os.Getenv(key)
	if !filepath.IsAbs(p) {
		t.Fatalf("set %s to an absolute isolated fixture path", key)
	}
	return p
}

// Live probes must explicitly identify an independent, preconfigured directory.
// Reject aliases of the launcher's standard profiles as well.
func liveDirectory(t *testing.T, key string) string {
	t.Helper()
	p := requiredTestPath(t, key)
	info, err := os.Stat(p)
	if err != nil || !info.IsDir() || launchingHome == "" {
		t.Fatalf("invalid live fixture %s", key)
	}
	for _, path := range []string{launchingHome, filepath.Join(launchingHome, ".caelis"), filepath.Join(launchingHome, ".codex"), launchingCodex, launchingGemini} {
		if path == "" {
			continue
		}
		original, err := os.Stat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || os.SameFile(original, info) {
			t.Fatalf("%s requires a dedicated test directory", key)
		}
	}
	return p
}

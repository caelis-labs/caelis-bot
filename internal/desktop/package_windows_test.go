package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsShellIntegrationRequiresOwnedSetup(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "caelis-bot.exe")
	const id = "dev.caelis.bot"
	if windowsShellIntegration(exe, id) {
		t.Fatal("unpackaged application registered shell integration")
	}
	marker := "[CaelisBot]\nIdentity=" + id + "\nLocation=" + dir + "\n"
	if err := os.WriteFile(filepath.Join(dir, "installation.ini"), []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
	if !windowsShellIntegration(exe, id) || windowsShellIntegration(exe, "dev.caelis.bot.preview") {
		t.Fatal("Setup ownership was not checked")
	}
	// A ZIP marker wins even if a stale Setup marker is present.
	if err := os.WriteFile(filepath.Join(dir, "portable.json"), []byte(`{"schema":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if windowsShellIntegration(exe, id) {
		t.Fatal("ZIP registered shell integration")
	}
}

func TestWindowsPortableProfileOwnsChildDefaults(t *testing.T) {
	dir := t.TempDir()
	const identity = "dev.caelis.bot"
	t.Setenv("CAELIS_BOT_DATA_DIR", "")
	os.Unsetenv("CAELIS_BOT_DATA_DIR")
	t.Setenv("LOCALAPPDATA", filepath.Join(dir, "must-not-open"))
	for _, k := range []string{"HOME", "USERPROFILE", "APPDATA", "TEMP", "TMP", "TMPDIR", "CODEX_HOME", "CAELIS_BOT_PORTABLE_ROOT"} {
		t.Setenv(k, "")
	}
	if _, _, err := windowsProfile(dir, identity, true); err == nil {
		t.Fatal("unmarked release used account data")
	}
	setup := filepath.Join(dir, "installation.ini")
	if err := os.WriteFile(setup, []byte("[CaelisBot]\nIdentity="+identity+"\nLocation="+dir+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	name, _ := applicationIdentity()
	if got, portable, err := windowsProfile(dir, identity, true); err != nil || portable || got != filepath.Join(os.Getenv("LOCALAPPDATA"), name) {
		t.Fatal("setup profile", got, err)
	}
	if err := os.Remove(setup); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "portable.json")
	if err := os.WriteFile(path, []byte("malformed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := windowsProfile(dir, identity, false); err == nil {
		t.Fatal("invalid portable marker fell back")
	}
	const hash = "1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"
	marker := `{"schema":1,"identity":"dev.caelis.bot","version":"0.37.1","files":[{"name":"build.json","sha256":"` + hash + `"},{"name":"caelis-bot.exe","sha256":"` + hash + `"}]}`
	if err := os.WriteFile(path, []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
	root, portable, err := windowsProfile(dir, identity, true)
	if err != nil || !portable || root != filepath.Join(dir, "Data") {
		t.Fatal(root, portable, err)
	}
	if err = os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err = preparePortableEnvironment(root); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP", "TMPDIR", "CODEX_HOME"} {
		rel, err := filepath.Rel(root, os.Getenv(key))
		if err != nil || !filepath.IsLocal(rel) {
			t.Fatal("escaped portable root", key)
		}
	}
	if _, err = os.Stat(filepath.Join(dir, "must-not-open")); !os.IsNotExist(err) {
		t.Fatal("touched account data")
	}
	override := filepath.Join(dir, "selected")
	t.Setenv("CAELIS_BOT_DATA_DIR", override)
	if got, ok, err := windowsProfile(dir, identity, true); err != nil || !ok || got != override {
		t.Fatal(got, err)
	}
	t.Setenv("CAELIS_BOT_DATA_DIR", "relative")
	if _, _, err := windowsProfile(dir, identity, true); err == nil {
		t.Fatal("invalid override fell back")
	}
}

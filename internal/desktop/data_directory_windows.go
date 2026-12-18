//go:build windows

package desktop

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/windowsupdate"
)

// Inspect the package before selecting any account defaults, even in a
// development ZIP. Never consult active-profile.json from portable mode.
func windowsProfile(dir, identity string, packaged bool) (string, bool, error) {
	portable, err := windowsupdate.PortablePackage(dir, identity)
	if err != nil {
		return "", false, err
	}
	if !portable {
		if packaged {
			if _, err = windowsupdate.Installation(dir, identity); err != nil {
				return "", false, err
			}
		}
		if err = prepareDevelopmentProfileEnvironment(); err != nil {
			return "", false, err
		}
		root, err := applicationDataDirectory()
		return root, false, err
	}
	if _, explicit := os.LookupEnv("CAELIS_BOT_DATA_DIR"); explicit {
		root, err := applicationDataDirectory()
		return root, true, err
	}
	return filepath.Join(dir, "Data"), true, nil
}

// Process-only defaults are inherited by the bundled CLI, service staging,
// MCP and updater children. No global profile lookup or machine settings.
func preparePortableEnvironment(root string) error {
	home, cache, temp := filepath.Join(root, "Home"), filepath.Join(root, "Local"), filepath.Join(root, "Temp")
	for _, dir := range []string{home, cache, temp} {
		if err := localstate.EnsurePrivateDirectory(dir); err != nil {
			return err
		}
	}
	probe, err := os.CreateTemp(root, ".writable-")
	if err != nil {
		return err
	}
	if err = errors.Join(probe.Close(), os.Remove(probe.Name())); err != nil {
		return err
	}
	vars := map[string]string{
		"CAELIS_BOT_DATA_DIR": root, "CAELIS_BOT_PORTABLE_ROOT": root,
		"USERPROFILE": home, "HOME": home, "LOCALAPPDATA": cache, "APPDATA": cache,
		"TEMP": temp, "TMP": temp, "TMPDIR": temp,
	}
	if homeOverride := os.Getenv("CODEX_HOME"); homeOverride != "" && !filepath.IsAbs(homeOverride) {
		return errors.New("CODEX_HOME must be absolute")
	}
	if os.Getenv("CODEX_HOME") == "" {
		vars["CODEX_HOME"] = filepath.Join(home, ".codex")
	}
	for k, v := range vars {
		if err := os.Setenv(k, v); err != nil {
			return err
		}
	}
	return nil
}

// Product data is machine-local and survives package replacement. The Dev and
// release identities remain separate names under the same base directory.
func nativeDataDirectoryBase() (string, error) {
	root := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(root) {
		return "", errors.New("LOCALAPPDATA must be an absolute directory")
	}
	return root, nil
}

func environmentNotebookHomes() []string { return nil }

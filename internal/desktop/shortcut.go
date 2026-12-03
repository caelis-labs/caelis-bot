package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
)

// Physical key codes and platform-neutral modifiers; native drivers own mapping.
type Shortcut struct {
	Enabled bool   `json:"enabled"`
	Key     string `json:"key"`
	Control bool   `json:"control"`
	Alt     bool   `json:"alt"`
	Shift   bool   `json:"shift"`
	Meta    bool   `json:"meta"`
}
type ShortcutState struct {
	Shortcut   Shortcut `json:"shortcut"`
	Registered bool     `json:"registered"`
	Message    string   `json:"message"`
	Status     string   `json:"status"`
}

var shortcutKey = regexp.MustCompile(`^(Space|Key[A-Z]|Digit[0-9]|F([1-9]|1[0-2]))$`)

func saveShortcut(path string, v Shortcut) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".shortcut-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(v)
	if err == nil {
		err = f.Sync()
	}
	closed := f.Close()
	if err == nil {
		err = closed
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	return err
}

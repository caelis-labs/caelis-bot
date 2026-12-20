package notebook

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/testutil"
)

func TestContextUsesMemoryOnlyAndPreservesLegacyHandoffFile(t *testing.T) {
	v, err := OpenVault(filepath.Join(t.TempDir(), "Notebook"))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	path := filepath.Join(v.Path(), "HANDOFF.md")
	legacy := "<!-- caelis-dream: original-call -->\nCurrent goal and pending task receipt."
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	seed, err := v.PrepareContext(t.Context())
	if err != nil || !strings.Contains(seed.Text, "MEMORY.md:") || strings.Contains(seed.Text, legacy) {
		t.Fatal("legacy handoff entered normal context", seed, err)
	}
	if body, err := os.ReadFile(path); err != nil || string(body) != legacy {
		t.Fatal("legacy user data changed", err)
	}
}

func TestContextIgnoresUntrustedLegacyHandoffAndRejectsUnsafeMemory(t *testing.T) {
	v, err := OpenVault(filepath.Join(t.TempDir(), "Notebook"))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	outside := filepath.Join(t.TempDir(), "secret.md")
	if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(v.Path(), "HANDOFF.md")
	if err := testutil.Redirect(outside, path); err != nil {
		t.Fatal(err)
	}
	if _, err := v.PrepareContext(t.Context()); err != nil {
		t.Fatal("legacy file should not enter context", err)
	}
	_ = os.Remove(path)
	memory := filepath.Join(v.Path(), "MEMORY.md")
	_ = os.Remove(memory)
	if err := testutil.Redirect(outside, memory); err != nil {
		t.Fatal(err)
	}
	if _, err := v.PrepareContext(t.Context()); err == nil {
		t.Fatal("read redirected memory")
	}
}

package botworkspace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/dirlink"
)

func TestSyncSkillLinksLifecycleAndUserProtection(t *testing.T) {
	notebook := t.TempDir()
	skillDir := filepath.Join(notebook, ".agents", "skills")
	userSkillDir := filepath.Join(skillDir, "user-custom")
	if err := os.MkdirAll(userSkillDir, 0700); err != nil {
		t.Fatal(err)
	}
	userSkillFile := filepath.Join(userSkillDir, "SKILL.md")
	if err := os.WriteFile(userSkillFile, []byte("# User Skill\n"), 0600); err != nil {
		t.Fatal(err)
	}
	userNote := filepath.Join(skillDir, "notes.txt")
	if err := os.WriteFile(userNote, []byte("keep me"), 0600); err != nil {
		t.Fatal(err)
	}
	userLinkTarget := t.TempDir()
	userLink := filepath.Join(skillDir, "user-link")
	if err := dirlink.Create(userLinkTarget, userLink); err != nil {
		t.Fatal(err)
	}

	store := t.TempDir()
	skillV1 := filepath.Join(store, "versions", "acme", "v1", "skills", "helper")
	skillV2 := filepath.Join(store, "versions", "acme", "v2", "skills", "helper")
	for _, dir := range []string{skillV1, skillV2} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}

	// Enable plugin v1.
	if err := SyncSkillLinks(notebook, nil, []string{skillV1}); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(skillDir, PluginSkillLinkName(skillV1))
	if got, err := os.Readlink(linkPath); err != nil || got != skillV1 {
		t.Fatalf("v1 link = %q, %v; want %q", got, err, skillV1)
	}

	// Upgrade plugin v1 -> v2 keeps the same link name and retargets cleanly.
	if err := SyncSkillLinks(notebook, nil, []string{skillV2}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(linkPath); err != nil || got != skillV2 {
		t.Fatalf("v2 link = %q, %v; want %q", got, err, skillV2)
	}

	// Disable plugin removes only the managed link.
	if err := SyncSkillLinks(notebook, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(linkPath); !os.IsNotExist(err) {
		t.Fatalf("disabled plugin link still exists: %v", err)
	}

	// User-created directory, file, and symlink remain untouched.
	if data, err := os.ReadFile(userSkillFile); err != nil || string(data) != "# User Skill\n" {
		t.Fatalf("user skill dir altered: %q %v", data, err)
	}
	if data, err := os.ReadFile(userNote); err != nil || string(data) != "keep me" {
		t.Fatalf("user file altered: %q %v", data, err)
	}
	if got, err := os.Readlink(userLink); err != nil || got != userLinkTarget {
		t.Fatalf("user link altered: %q %v", got, err)
	}
}

func TestSyncSkillLinksProtectsCollidingUserDirectoryAndExternalTamper(t *testing.T) {
	notebook := t.TempDir()
	skillDir := filepath.Join(notebook, ".agents", "skills")
	store := t.TempDir()
	skillV1 := filepath.Join(store, "versions", "acme", "v1", "skills", "helper")
	skillV2 := filepath.Join(store, "versions", "acme", "v2", "skills", "helper")
	for _, dir := range []string{skillV1, skillV2} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	linkName := PluginSkillLinkName(skillV1)
	collidingDir := filepath.Join(skillDir, linkName)
	if err := os.MkdirAll(collidingDir, 0700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(collidingDir, "SKILL.md")
	if err := os.WriteFile(sentinel, []byte("user owned"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSkillLinks(notebook, nil, []string{skillV1}); err == nil {
		t.Fatal("ValidateSkillLinks accepted collision with user directory")
	}
	if err := SyncSkillLinks(notebook, nil, []string{skillV1}); err == nil {
		t.Fatal("SyncSkillLinks overwrote user directory")
	}
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "user owned" {
		t.Fatalf("user directory modified on collision: %q %v", data, err)
	}

	// Remove user dir, project v1, then tamper externally with link target.
	if err := os.RemoveAll(collidingDir); err != nil {
		t.Fatal(err)
	}
	if err := SyncSkillLinks(notebook, nil, []string{skillV1}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(collidingDir); err != nil {
		t.Fatal(err)
	}
	if err := dirlink.Create(skillV2, collidingDir); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSkillLinks(notebook, nil, nil); err == nil {
		t.Fatal("ValidateSkillLinks accepted externally replaced link")
	}
	if err := SyncSkillLinks(notebook, nil, nil); err == nil {
		t.Fatal("SyncSkillLinks removed externally replaced link")
	}
	if got, err := os.Readlink(collidingDir); err != nil || got != skillV2 {
		t.Fatalf("externally replaced link modified: %q %v", got, err)
	}
}

package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis"
	"github.com/caelis-labs/caelis-bot/internal/backend/codex"
	"github.com/caelis-labs/caelis-bot/internal/botskills"
	"github.com/caelis-labs/caelis-bot/internal/botworkspace"
	"github.com/caelis-labs/caelis-bot/internal/plugins"
)

func TestPluginSkillLinksStaySyncedAcrossAGYCodexAndCaelisSwitch(t *testing.T) {
	root := t.TempDir()
	notebookDir := filepath.Join(root, "Notebook")
	if err := os.MkdirAll(notebookDir, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := botskills.InstallProject(notebookDir, nil); err != nil {
		t.Fatal(err)
	}
	skillsDir := filepath.Join(notebookDir, ".agents", "skills")
	userDir := filepath.Join(skillsDir, "user-authored")
	if err := os.MkdirAll(userDir, 0700); err != nil {
		t.Fatal(err)
	}
	userFile := filepath.Join(userDir, "SKILL.md")
	if err := os.WriteFile(userFile, []byte("# User Skill\n"), 0600); err != nil {
		t.Fatal(err)
	}

	store := t.TempDir()
	skillA1 := filepath.Join(store, "versions", "alpha", "v1", "skills", "docs")
	skillA2 := filepath.Join(store, "versions", "alpha", "v2", "skills", "docs")
	skillB1 := filepath.Join(store, "versions", "beta", "v1", "skills", "lint")
	for _, dir := range []string{skillA1, skillA2, skillB1} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	linkA := filepath.Join(skillsDir, botworkspace.PluginSkillLinkName(skillA1))
	linkB := filepath.Join(skillsDir, botworkspace.PluginSkillLinkName(skillB1))

	// 1. Start on AGY alone with alpha v1 enabled.
	agyEngine, err := acp.New(acp.Options{
		Agent:     acp.AntigravityAgent("agy"),
		Directory: filepath.Join(root, "acp-agy"),
		Notebook:  notebookDir,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = agyEngine.Close(t.Context()) }()
	sel1 := plugins.Selection{Revision: 1, SkillRoots: []string{skillA1}}
	if err := agyEngine.ConfigureBotTools(&api.ToolConnection{
		Command:           "fixture-bot",
		NotebookDirectory: notebookDir,
		PublishCaelisMCP:  func(dir string) (string, error) { return filepath.Join(dir, "mcp.json"), nil },
		Plugins:           sel1,
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(linkA); err != nil || got != skillA1 {
		t.Fatalf("step 1 (AGY) linkA = %q %v", got, err)
	}

	// 2. Switch to Codex: upgrade alpha v1 -> v2 and enable beta v1.
	codexSession := codex.NewSession(codex.SessionOptions{
		Directory: notebookDir,
		StateFile: filepath.Join(root, "codex-binding.json"),
	})
	sel2 := plugins.Selection{Revision: 2, SkillRoots: []string{skillA2, skillB1}}
	if err := codexSession.ConfigureBotTools(&api.ToolConnection{
		Command:           "fixture-bot",
		NotebookDirectory: notebookDir,
		Plugins:           sel2,
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(linkA); err != nil || got != skillA2 {
		t.Fatalf("step 2 (Codex) linkA = %q %v", got, err)
	}
	if got, err := os.Readlink(linkB); err != nil || got != skillB1 {
		t.Fatalf("step 2 (Codex) linkB = %q %v", got, err)
	}

	// 3. Switch to Caelis and disable alpha, keeping only beta v1.
	caelisSession := caelis.New(caelis.Options{Directory: filepath.Join(root, "caelis-state")})
	if err := caelisSession.ConfigureBotTools(&api.ToolConnection{
		Command:           "fixture-bot",
		NotebookDirectory: notebookDir,
		Plugins:           sel2,
	}); err != nil {
		t.Fatal(err)
	}
	sel3 := plugins.Selection{Revision: 3, SkillRoots: []string{skillB1}}
	if err := caelisSession.UpdateBotPlugins(t.Context(), sel3); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(linkA); !os.IsNotExist(err) {
		t.Fatalf("step 3 (Caelis) disabled alpha link remained: %v", err)
	}
	if got, err := os.Readlink(linkB); err != nil || got != skillB1 {
		t.Fatalf("step 3 (Caelis) linkB = %q %v", got, err)
	}

	// 4. Switch back to AGY and disable beta as well.
	if err := agyEngine.UpdateBotPlugins(t.Context(), plugins.Selection{Revision: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(linkB); !os.IsNotExist(err) {
		t.Fatalf("step 4 (AGY) disabled beta link remained: %v", err)
	}

	// bot-core and user-authored files survive all backend switches intact.
	if _, err := os.Stat(filepath.Join(skillsDir, "caelis-bot-core", "SKILL.md")); err != nil {
		t.Fatalf("bot-core damaged across switches: %v", err)
	}
	if data, err := os.ReadFile(userFile); err != nil || string(data) != "# User Skill\n" {
		t.Fatalf("user skill altered across switches: %q %v", data, err)
	}
}

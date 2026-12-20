package acp

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/botskills"
	"github.com/caelis-labs/caelis-bot/internal/botworkspace"
	"github.com/caelis-labs/caelis-bot/internal/plugins"
)

func TestResidentInstructionsOmitSelectedSkillsForNativeDiscovery(t *testing.T) {
	skillRoot := filepath.Join(t.TempDir(), "versions", "acme", "v1", "skills", "helper")
	tools := &api.ToolConnection{
		SkillInstructions: "\nBot core guide: /tmp/caelis-bot-core/SKILL.md\n",
		Plugins:           plugins.Selection{Revision: 1, SkillRoots: []string{skillRoot}},
	}
	if got := residentInstructions(tools, true); got != "" {
		t.Fatalf("native discovery should omit SkillInstructions and Selected Bot skills, got %q", got)
	}
	fallback := residentInstructions(tools, false)
	if !strings.Contains(fallback, tools.SkillInstructions) ||
		!strings.Contains(fallback, "Selected Bot skills.") ||
		!strings.Contains(fallback, filepath.Join(skillRoot, "SKILL.md")) {
		t.Fatalf("non-native ACP lost fallback skill guidance: %q", fallback)
	}
}

func TestAGYStandalonePluginSkillLinksMCPAndCleanFirstPrompt(t *testing.T) {
	options := fixtureOptions(t, "resident-input")
	options.Agent.nativeWorkspaceDiscovery = true

	// Install bot-core and user-authored files inside Notebook/.agents/skills.
	if err := os.MkdirAll(options.Notebook, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := botskills.InstallProject(options.Notebook, nil); err != nil {
		t.Fatal(err)
	}
	skillsDir := filepath.Join(options.Notebook, ".agents", "skills")
	userSkillDir := filepath.Join(skillsDir, "my-custom-skill")
	if err := os.MkdirAll(userSkillDir, 0700); err != nil {
		t.Fatal(err)
	}
	userSkillFile := filepath.Join(userSkillDir, "SKILL.md")
	if err := os.WriteFile(userSkillFile, []byte("# Custom User Skill\n"), 0600); err != nil {
		t.Fatal(err)
	}
	userNote := filepath.Join(skillsDir, "README.txt")
	if err := os.WriteFile(userNote, []byte("keep user file"), 0600); err != nil {
		t.Fatal(err)
	}

	store := t.TempDir()
	pkgV1 := filepath.Join(store, "versions", "acme", "v1")
	pkgV2 := filepath.Join(store, "versions", "acme", "v2")
	skillV1 := filepath.Join(pkgV1, "skills", "helper")
	skillV2 := filepath.Join(pkgV2, "skills", "helper")
	dataDir := filepath.Join(store, "data", "acme")
	for _, dir := range []string{skillV1, skillV2, dataDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	selV1 := plugins.Selection{
		Revision:   1,
		SkillRoots: []string{skillV1},
		Servers: []plugins.SelectedServer{{
			PackageID: "acme", Name: "mcp-tool", Root: pkgV1, Data: dataDir,
			Server: plugins.Server{Type: "stdio", Command: "echo"},
		}},
	}
	rulesReads := 0
	tools := &api.ToolConnection{
		Command:           options.Agent.Command,
		NotebookDirectory: options.Notebook,
		SkillInstructions: "Should not be injected for AGY.",
		ReadWorkspaceRules: func() (string, error) {
			rulesReads++
			return "# Personal Agent\nUser rules.\n", nil
		},
		PublishCaelisMCP: func(string) (string, error) {
			return filepath.Join(options.Directory, "fixture-mcp.json"), nil
		},
		Plugins: selV1,
	}

	e := fixtureEngine(t, options, false)
	if err := e.ConfigureBotTools(tools); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(skillsDir, botworkspace.PluginSkillLinkName(skillV1))
	if got, err := os.Readlink(linkPath); err != nil || got != skillV1 {
		t.Fatalf("AGY ConfigureBotTools did not project plugin skill link: %q %v", got, err)
	}
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Verify MCP servers remain intact while first user prompt stays clean.
	e.mu.Lock()
	conn := e.resident.connection
	e.mu.Unlock()
	pluginServers, issues := conn.pluginServers()
	if len(issues) != 0 || len(pluginServers) != 1 || pluginServers[0].Stdio == nil || pluginServers[0].Stdio.Name != plugins.RuntimeName("acme", "mcp-tool") {
		t.Fatalf("plugin MCP server lost on AGY: %+v issues=%+v", pluginServers, issues)
	}
	if conn.promptInstructions != "" {
		t.Fatalf("AGY injected promptInstructions: %q", conn.promptInstructions)
	}

	const promptText = "hello native agy"
	if receipt, err := e.Submit(t.Context(), api.Submission{ID: "agy-clean-first", Text: promptText}, nil); err != nil || receipt.Outcome == "rejected" {
		t.Fatalf("submit failed: %+v %v", receipt, err)
	}
	view := waitFor(t, e, func(v api.Snapshot) bool {
		return v.Phase == "completed" && v.LastReceipt.ID == "agy-clean-first"
	})
	if !slices.ContainsFunc(view.Items, func(item api.Item) bool {
		return item.Kind == "assistant" && item.Text == promptText
	}) {
		t.Fatalf("AGY first prompt was polluted: %+v", view.Items)
	}
	if rulesReads != 0 {
		t.Fatalf("AGY read workspace rules via host fallback %d times", rulesReads)
	}

	// Upgrade plugin v1 -> v2.
	selV2 := plugins.Selection{Revision: 2, SkillRoots: []string{skillV2}, Servers: selV1.Servers}
	if err := e.UpdateBotPlugins(t.Context(), selV2); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(linkPath); err != nil || got != skillV2 {
		t.Fatalf("AGY upgrade did not retarget skill link: %q %v", got, err)
	}

	// Disable plugin removes link without touching bot-core or user files.
	if err := e.UpdateBotPlugins(t.Context(), plugins.Selection{Revision: 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(linkPath); !os.IsNotExist(err) {
		t.Fatalf("disabled plugin link remained: %v", err)
	}

	// User creates a directory with the exact colliding name: enabling must fail
	// cleanly and protect both the user directory and existing e.tools state.
	if err := os.MkdirAll(linkPath, 0700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(linkPath, "SKILL.md")
	if err := os.WriteFile(sentinel, []byte("user owned collision"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := e.UpdateBotPlugins(t.Context(), selV2); err == nil {
		t.Fatal("AGY overwrote colliding user directory")
	}
	if body, err := os.ReadFile(sentinel); err != nil || string(body) != "user owned collision" {
		t.Fatalf("colliding user directory modified: %q %v", body, err)
	}
	e.mu.Lock()
	revAfterErr := e.tools.Plugins.Revision
	e.mu.Unlock()
	if revAfterErr != 3 {
		t.Fatalf("failed UpdateBotPlugins mutated e.tools revision to %d", revAfterErr)
	}

	// Verify bot-core and all user files remained untouched throughout.
	if _, err := os.Stat(filepath.Join(skillsDir, "caelis-bot-core", "SKILL.md")); err != nil {
		t.Fatalf("bot-core damaged: %v", err)
	}
	if body, err := os.ReadFile(userSkillFile); err != nil || string(body) != "# Custom User Skill\n" {
		t.Fatalf("user skill dir altered: %q %v", body, err)
	}
	if body, err := os.ReadFile(userNote); err != nil || string(body) != "keep user file" {
		t.Fatalf("user file altered: %q %v", body, err)
	}
}

func TestACPWorkerStartSendsExactUserPromptWithoutFixedPrefix(t *testing.T) {
	options := fixtureOptions(t, "resident-input")
	e := fixtureEngine(t, options, false)
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	const workerID = "clean-worker-prompt"
	const userPrompt = "Implement feature X and run unit tests.\nKeep existing comments."
	task, err := e.StartWork(t.Context(), api.WorkStart{
		ID:        workerID,
		Workspace: t.TempDir(),
		TaskStart: api.TaskStart{RequestID: "clean-worker-start", Title: "Clean worker", Prompt: userPrompt},
	})
	if err != nil || task.Outcome == "rejected" {
		t.Fatalf("StartWork failed: %+v %v", task, err)
	}
	waitFor(t, e, func(api.Snapshot) bool {
		cur, _ := e.ReadWork(t.Context(), workerID)
		return cur.Status == "completed"
	})
	view, err := e.ObserveWork(t.Context(), workerID)
	if err != nil || !slices.ContainsFunc(view.Items, func(item api.Item) bool {
		return item.Kind == "assistant" && item.Text == userPrompt
	}) {
		t.Fatalf("ACP Worker did not receive exact user prompt: %+v %v", view.Items, err)
	}
}

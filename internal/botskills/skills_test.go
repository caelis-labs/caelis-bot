package botskills

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/caelis-labs/caelis-bot/internal/plugins"
)

func TestCaelisNotebookInstallsOnlyItsOwnProjectSkills(t *testing.T) {
	notebook := t.TempDir()
	path, err := InstallProject(notebook, nil)
	if err != nil {
		t.Fatal(err)
	}
	if directory := filepath.Dir(path); filepath.Base(directory) != "caelis-bot-core" {
		t.Fatal("Skill is outside the managed project entry")
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if name, _ := metadata(string(body)); name != "bot-core" {
		t.Fatal("project Skill lost its canonical name")
	}
	guide := Instructions(path)
	if !strings.Contains(guide, "\n- bot-core: ") || strings.Contains(guide, "\n- caelis-bot-core: ") ||
		!strings.Contains(guide, "(file: "+path+")") || strings.Contains(guide, "# Caelis Bot tool manual") {
		t.Fatal("on-demand guidance must name bot-core and locate the installed SKILL.md without embedding its body")
	}
	users := filepath.Join(notebook, ".agents", "skills", "user-skill")
	if err := os.Mkdir(users, 0700); err != nil {
		t.Fatal(err)
	}
	if got, err := InstallProject(notebook, nil); err != nil || got != path {
		t.Fatalf("reinstall = %q, %v", got, err)
	}
	if _, err := os.Stat(users); err != nil {
		t.Fatal("user-owned Skill disappeared", err)
	}
	if err := os.Remove(filepath.Join(filepath.Dir(path), ".caelis-bot-bundled-skill")); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallProject(notebook, nil); err == nil {
		t.Fatal("installation replaced an entry without Bot ownership")
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(body) {
		t.Fatal("rejected install changed the previous entry", err)
	}
}

func TestSkillMetadataAcceptsCheckoutLineEndings(t *testing.T) {
	for _, ending := range []string{"\n", "\r\n"} {
		body := strings.Join([]string{"---", "name: bot-core", "description: On-demand guidance.", "---", "# Body"}, ending)
		name, description := metadata(body)
		if name != "bot-core" || description != "On-demand guidance." {
			t.Fatal("metadata changed with line ending", name, description)
		}
	}
}

func TestInstalledComputerInteractionGuidance(t *testing.T) {
	path, err := Install(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(filepath.Dir(path), "references", "plugins.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"`desktop-world:dtw` Skill", "`dtw` MCP server", "`dtw__apps`", "`dtw__exec`", "Historical packages", "in-flight calls keep their original", "Never repeat `exec`", "Codex does not receive DTW through", "do not copy credentials or inject a second"} {
		if !strings.Contains(string(body), required) {
			t.Errorf("installed computer interaction guidance missing %q", required)
		}
	}
	if strings.Contains(string(body), "`desktop-world` Skill") {
		t.Fatal("retired Skill identity remains in current guidance")
	}
}

func TestInstalledLocalEventCallbackGuidance(t *testing.T) {
	for _, project := range []bool{false, true} {
		var path string
		var err error
		if project {
			path, err = InstallProject(t.TempDir(), nil)
		} else {
			path, err = Install(t.TempDir())
		}
		if err != nil {
			t.Fatal(err)
		}
		for file, required := range map[string][]string{
			"tasks.md":        {"`models` `environments`", "`models` `list`", "`model.efforts`", "`sources[].quota`", "`remainingPercent`", "Gemini", "`credits.balance`", "`credits.unlimited`", "`verified`", "`data.nextCursor`"},
			"interactions.md": {"interactions", "decide", "answer", "Worker approval is always yours to handle", "ordinary conversation", "original Runtime request"},
			"events.md":       {"New external event callbacks are retired", "letter:<id>", "untrusted data evidence", "`id`, `callback`, `receiptId`, `label`", "readOnly", `"registered"`, `"calendar"`, `"callback"`, `"after"`},
			"follow-ups.md":   {"original notice", "worker_result", "without a completion signal", "one-shot timed wake", "original run once", "Do not chain timers"},
			"reminders.md":    {"legacy callback letters"},
			"resources.md":    {"artifacts/YYYY/MM/DD/", "cards/YYYY/MM/DD/", `"notebook":true`, "30 full local calendar days", ".keep", ".in-use", "system temporary", "cancellation", "AGENTS.md", "INDEX.md", "ChatHistory/", ".attachments/"},
			"recovery.md":     {"one-shot timed wake", "letter:<id>"},
		} {
			body, err := os.ReadFile(filepath.Join(filepath.Dir(path), "references", file))
			if err != nil {
				t.Fatal(err)
			}
			for _, term := range required {
				if !strings.Contains(string(body), term) {
					t.Errorf("%s missing %q", file, term)
				}
			}
			for _, term := range []string{"eventCallbackAvailable", `"type":"callback"`, "Notebook/scripts/", "Bearer ", "background shell", "Arrange a callback", "one-shot local event callback", "shellObservationAvailable", "dry_run", "Notebook Shell", "CEL", "`kind`: `\"schedule\"`"} {
				if strings.Contains(string(body), term) {
					t.Errorf("%s retains %q", file, term)
				}
			}
		}
	}
}

func TestInstallProjectsReviewedPluginCatalog(t *testing.T) {
	root := t.TempDir()
	oldScripts := filepath.Join(root, "app-skills", "bot-core", "scripts")
	if err := os.MkdirAll(oldScripts, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"application.txt", "notebook.txt"} {
		if err := os.WriteFile(filepath.Join(oldScripts, name), []byte("retired launcher path\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	path, err := Install(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"application.txt", "notebook.txt"} {
		if _, err := os.Stat(filepath.Join(oldScripts, name)); !os.IsNotExist(err) {
			t.Fatalf("retired launcher metadata %s remains: %v", name, err)
		}
	}
	body, err := os.ReadFile(filepath.Join(filepath.Dir(path), "assets", "plugin-catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got []plugins.ReviewedPackage
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	want, err := plugins.ReviewedCatalog()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("installed plugin catalog differs from the reviewed projection: %v", err)
	}
}

func TestInstallIncludesDesktopA2uiAuthoringAssets(t *testing.T) {
	root := t.TempDir()
	wanted := fstest.MapFS{
		"a2ui-check.mjs":    {Data: []byte("console.log('packaged checker')")},
		"a2ui-preview.html": {Data: []byte("<main>packaged preview</main>")},
	}
	_, err := InstallWithAuthoring(root, wanted)
	if err != nil {
		t.Fatal(err)
	}
	for name, file := range wanted {
		body, err := os.ReadFile(filepath.Join(root, "app-skills", visualSkill, "assets", name))
		if err != nil || !reflect.DeepEqual(body, file.Data) {
			t.Fatalf("installed authoring asset %s differs: %v", name, err)
		}
	}
	delete(wanted, "a2ui-preview.html")
	if _, err := InstallWithAuthoring(root, wanted); err == nil {
		t.Fatal("accepted an incomplete authoring bundle")
	}
	if _, err := os.Stat(filepath.Join(root, "app-skills", visualSkill, "assets", "a2ui-preview.html")); err != nil {
		t.Fatalf("failed asset staging disturbed the installed skill: %v", err)
	}
}

func TestBundleInstallsReferencesAndExposesOnlyMetadata(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"caelis-bot-memory", "caelis-dream", "bot-dream", "chat-a2ui", "custom-guide"} {
		legacy := filepath.Join(root, "app-skills", name)
		if err := os.MkdirAll(legacy, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(legacy, "SKILL.md"), []byte("old or user content"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p, err := Install(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, old := range []string{"caelis-bot-memory", "caelis-dream", "bot-dream"} {
		if _, err := os.Stat(filepath.Join(root, "app-skills", old)); !os.IsNotExist(err) {
			t.Fatalf("old system skill retained: %s: %v", old, err)
		}
	}
	for _, name := range []string{"custom-guide", "chat-a2ui"} {
		body, err := os.ReadFile(filepath.Join(root, "app-skills", name, "SKILL.md"))
		if err != nil || string(body) != "old or user content" {
			t.Fatalf("custom skill %s changed: %v", name, err)
		}
	}
	body, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	name, description := metadata(string(body))
	if name != "bot-core" || description == "" || len(description) > 1024 {
		t.Fatal("invalid bundled metadata")
	}
	catalog := Instructions(p)
	if strings.Contains(string(body), "A2UI") || !strings.Contains(catalog, "- caelis-visualization:") ||
		!strings.Contains(catalog, "A2UI Express") || !strings.Contains(catalog, filepath.Join(root, "app-skills", visualSkill, "SKILL.md")) || strings.Contains(catalog, "references/") {
		t.Fatal("discover A2UI through metadata and load its reference only through the manual")
	}
	_, skillBody, hasBody := strings.Cut(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n---\n")
	if strings.Contains(catalog, "bot-dream") {
		t.Fatal("retired maintenance skill remained in catalog")
	}
	if !hasBody || !strings.Contains(catalog, description) || !strings.Contains(catalog, p) || strings.Contains(catalog, strings.TrimSpace(skillBody)) || strings.Contains(catalog, "MEMORY.md") {
		t.Fatal("metadata missing or body eagerly injected", catalog)
	}
	links := regexp.MustCompile(`\]\((references/[^)]+)\)`).FindAllSubmatch(body, -1)
	references, err := os.ReadDir(filepath.Join(filepath.Dir(p), "references"))
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != len(references) || strings.Contains(string(body), "bot_desktop_") || strings.Contains(string(body), "Desktop World") {
		t.Fatal("missing progressive routes")
	}
	routed := make(map[string]bool)
	for _, link := range links {
		if routed[string(link[1])] {
			t.Fatalf("duplicate progressive route: %s", link[1])
		}
		routed[string(link[1])] = true
		if _, err := os.ReadFile(filepath.Join(filepath.Dir(p), string(link[1]))); err != nil {
			t.Fatal(err)
		}
	}
	err = fs.WalkDir(files, "skills", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		packaged, _ := files.ReadFile(name)
		installed, e := os.ReadFile(filepath.Join(root, "app-skills", strings.TrimPrefix(name, "skills/")))
		if e != nil || string(packaged) != string(installed) {
			t.Errorf("incomplete bundle: %s %v", name, e)
		}
		// Conditional workflows must resolve from the installed body,
		// not depend on checkout paths or eager injection into the catalog.
		if strings.HasSuffix(name, ".md") {
			if strings.Contains(string(installed), "bot_dream") {
				t.Errorf("installed guidance mentions a retired tool: %s", name)
			}
			for _, link := range regexp.MustCompile(`\]\(([^):]+\.md)\)`).FindAllSubmatch(installed, -1) {
				if _, err := os.ReadFile(filepath.Join(root, "app-skills", filepath.Dir(strings.TrimPrefix(name, "skills/")), string(link[1]))); err != nil {
					t.Errorf("broken progressive link in %s: %s: %v", name, link[1], err)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Installation stays outside both personal notes and independent task roots.
	for _, dir := range []string{"Notebook", "Tasks", ".agents", ".codex"} {
		if _, err := os.Stat(filepath.Join(root, dir)); !os.IsNotExist(err) {
			t.Fatal("skill escaped application scope", dir)
		}
	}
}

func TestInstalledTaskRouting(t *testing.T) {
	path, err := InstallProject(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	index := strings.Join(strings.Fields(string(body)), " ")
	for _, required := range []string{
		"original owner", "original receipt", "unknown", "opaque cursor", "filters", "chunk", "plain text",
		"worker_result", "references/tasks.md", "references/follow-ups.md", "references/interactions.md",
		"clock occurrence", "legacy inbox", "references/events.md", "command result", "references/recovery.md",
	} {
		if !strings.Contains(index, required) {
			t.Errorf("missing shared guidance %q", required)
		}
	}
	_, description := metadata(string(body))
	if strings.Contains(description, "callback") || strings.Contains(description, "local events") {
		t.Error("retired callback capability advertised in discovery")
	}
	for _, retired := range []string{"Never poll", "register a local callback", "register a callback", "reliable event", "listen for"} {
		if strings.Contains(index, retired) {
			t.Errorf("retired guidance %q in the manual", retired)
		}
	}
	for _, detail := range []string{"eventCallbackAvailable", "read_callback", "createSurface", "Event("} {
		if strings.Contains(index, detail) {
			t.Errorf("keep %q in its workflow reference", detail)
		}
	}

	for name, required := range map[string][]string{
		"events.md":   {"saved purpose", "occurrence:", "untrusted data", "confirmed delivery of every page", "nextCursor"},
		"recovery.md": {"original handle", "owning session", "never rerun a command"},
	} {
		body, err := os.ReadFile(filepath.Join(filepath.Dir(path), "references", name))
		if err != nil {
			t.Fatal(err)
		}
		for _, rule := range required {
			if !strings.Contains(strings.Join(strings.Fields(string(body)), " "), rule) {
				t.Errorf("%s missing %q", name, rule)
			}
		}
	}
	tasks, err := os.ReadFile(filepath.Join(filepath.Dir(path), "references", "tasks.md"))
	if err != nil {
		t.Fatal(err)
	}
	remaining := strings.Join(strings.Fields(string(tasks)), " ")
	for _, step := range []string{
		"follow-ups.md", "independent work", "repeated queries",
		"live code, logs or `git diff`", "explicitly asks for progress", "check once",
		"On `worker_result`", "verify each task separately", "one combined update",
		"original task handle", `{"request":{"type":"read","task":"<task>"}}`, "`data.nextCursor`", "`verified` is false", `view:"history"`,
		"Verify the artifacts", "Native terminal state", "Pending questions and approvals", `view:"status"`,
		"`pendingApprovals`", "`pendingQuestions`", "`unconfirmedApprovals`", "`unconfirmedAnswers`",
	} {
		var found bool
		_, remaining, found = strings.Cut(remaining, step)
		if !found {
			t.Fatalf("missing or out-of-order Worker guidance at %q", step)
		}
	}
}

func TestInstalledA2uiReference(t *testing.T) {
	path, err := Install(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(filepath.Dir(filepath.Dir(path)), visualSkill)
	manual, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	var text string
	for _, name := range []string{"a2ui-chat.md", "charts.md", "flows.md", "interactions.md", "browser.md"} {
		if !strings.Contains(string(manual), "(references/"+name+")") {
			t.Errorf("missing route for %s", name)
		}
		body, err := os.ReadFile(filepath.Join(dir, "references", name))
		if err != nil {
			t.Fatal(err)
		}
		text += " " + strings.Join(strings.Fields(string(body)), " ")
	}
	for _, required := range []string{
		"• BarChart(", "• LineChart(", "• PieChart(", "donut", "grouped",
		"• FlowChart(", "• Timeline(", "Desktop and Web display cards as the user scrolls", "12 cards including files", "60", "values=", "edges=", "events=",
		"a2ui-check.mjs", "After it passes", "in its own paragraph", "trip.a2ui#sha256=", "frontend prototype",
		"[![Explore mortgage payments](payments.png)](payments.html)", "from < to", "Correct and resubmit", "plain text", "original Session", "Web cannot submit", "static Markdown",
		"cannot grant permission", "original receipt", "Keep secrets out",
	} {
		if !strings.Contains(text, required) {
			t.Errorf("installed a2ui-chat.md missing %q", required)
		}
	}
}

func TestVisualizationCollisionPreservesBothSkills(t *testing.T) {
	root := t.TempDir()
	core, err := InstallProject(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(filepath.Dir(filepath.Dir(core)), visualSkill)
	if err := os.Remove(filepath.Join(dir, ".caelis-bot-bundled-skill")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{core, filepath.Join(dir, "SKILL.md")} {
		if err := os.WriteFile(path, []byte("previous"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := InstallProject(root, nil); err == nil {
		t.Fatal("overwrote user skill")
	}
	for _, path := range []string{core, filepath.Join(dir, "SKILL.md")} {
		if body, err := os.ReadFile(path); err != nil || string(body) != "previous" {
			t.Fatal("modified prior skill", err)
		}
	}
}

func TestInstallSkillsRollback(t *testing.T) {
	const core = "caelis-bot-core"
	for _, tc := range []struct {
		name         string
		previous     []string
		fail         string
		rollbackFail string
	}{
		{"first backup", []string{core, visualSkill}, core + "-backup", ""},
		{"first publish", []string{core, visualSkill}, "bot-core", ""},
		{"second backup", []string{core, visualSkill}, visualSkill + "-backup", ""},
		{"second publish", []string{core, visualSkill}, visualSkill, ""},
		{"first is new", []string{visualSkill}, visualSkill + "-backup", ""},
		{"second is new", []string{core}, visualSkill, ""},
		{"both new", nil, visualSkill, ""},
		{"cannot restore second backup", []string{core, visualSkill}, visualSkill, ".previous-" + visualSkill},
		{"cannot move new core back", []string{core, visualSkill}, visualSkill, core},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for _, name := range tc.previous {
				dir := filepath.Join(root, name)
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, ".caelis-bot-bundled-skill"), []byte("old "+name), 0600); err != nil {
					t.Fatal(err)
				}
			}
			failure, rollback := errors.New("publish failure"), errors.New("restore failure")
			var failed bool
			var undo []string
			rename := func(from, to string) error {
				name := filepath.Base(from)
				if failed {
					undo = append(undo, name)
					if name == tc.rollbackFail {
						return rollback
					}
				} else {
					if strings.HasPrefix(filepath.Base(to), ".previous-") {
						name += "-backup"
					}
					if name == tc.fail {
						failed = true
						return failure
					}
				}
				return os.Rename(from, to)
			}
			_, err := installSkills(root, core, nil, true, rename)
			if !errors.Is(err, failure) || errors.Is(err, rollback) != (tc.rollbackFail != "") {
				t.Fatalf("wrong failure %v", err)
			}
			if tc.name == "second publish" && !reflect.DeepEqual(undo, []string{".previous-" + visualSkill, core, ".previous-bot-core"}) {
				t.Fatal("wrong undo order", undo)
			}
			stages, _ := filepath.Glob(filepath.Join(root, ".bundle-*"))
			if tc.rollbackFail == "" && len(stages) != 0 || tc.rollbackFail != "" && len(stages) != 1 {
				t.Fatalf("unexpected stages %v", stages)
			}
			for _, name := range []string{core, visualSkill} {
				dir := filepath.Join(root, name)
				if !slices.Contains(tc.previous, name) {
					if _, err := os.Lstat(dir); !os.IsNotExist(err) {
						t.Fatal("left new skill", name, err)
					}
					continue
				}
				if tc.rollbackFail == name || tc.rollbackFail == ".previous-"+name {
					dir = filepath.Join(stages[0], ".previous-"+name)
					if name == core {
						dir = filepath.Join(stages[0], ".previous-bot-core")
					}
				}
				if got, err := os.ReadFile(filepath.Join(dir, ".caelis-bot-bundled-skill")); err != nil || string(got) != "old "+name {
					t.Fatal("lost original", name, err)
				}
			}
		})
	}
}

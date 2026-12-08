package acp

import (
	"encoding/base64"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

const pngFixture = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAusB9Y9Z1E4AAAAASUVORK5CYII="

func TestACPArtifactsRequireTypedContentAndRetainOriginalBytes(t *testing.T) {
	options := fixtureOptions(t, "")
	e := fixtureEngine(t, options, false)
	if err := os.MkdirAll(options.Notebook, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(options.Notebook, "local.png"), []byte("local marker"), 0600); err != nil {
		t.Fatal(err)
	}
	s := e.resident
	s.Session, s.Workspace = "original-session", options.Notebook
	turn := &turn{id: "original-turn"}
	e.appendContent(s, turn, "assistant", "assistant", wire.TextBlock("![local](local.png)"), false)
	e.appendContent(s, turn, "assistant", "assistant", wire.ContentBlock{ResourceLink: &wire.ContentBlockResourceLink{
		Type: "resource_link", Name: "referenced", Uri: "file://" + filepath.Join(options.Notebook, "local.png"),
	}}, false)
	if item := s.Items[0]; len(item.Artifacts) != 0 || len(item.Links) != 0 {
		t.Fatalf("local path granted access: %+v", item)
	}
	e.appendContent(s, turn, "assistant", "assistant", wire.ContentBlock{Image: &wire.ContentBlockImage{
		Type: "image", MimeType: "image/png", Data: pngFixture,
	}}, false)
	item := s.Items[0]
	if len(item.Links) != 1 || len(item.Artifacts) != 1 || item.Text != "![local](local.png)" {
		t.Fatalf("typed content = %+v", item)
	}
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	restored := fixtureEngine(t, options, false)
	item = restored.Snapshot().Items[0]
	if item.Links[0].Source == nil {
		t.Fatal("reopened item lost its media source")
	}
	path, err := restored.Artifact(item.Artifacts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil || base64.StdEncoding.EncodeToString(content) != pngFixture {
		t.Fatalf("retained image length = %d, error = %v", len(content), err)
	}
}

func TestWorkerToolPartialUpdatesPreserveOrderAndExplicitContentReplacement(t *testing.T) {
	e := fixtureEngine(t, fixtureOptions(t, ""), false)
	s := &session{savedSession: savedSession{Task: api.Task{ID: "worker"}}}
	turn := &turn{id: "original-turn"}
	title, kind := "Update report", wire.ToolKindEdit
	e.updateTool(s, turn, wire.SessionToolCallUpdate{ToolCallId: "edit", Title: &title, Kind: &kind})
	e.appendContent(s, turn, "reply", "assistant", wire.TextBlock("Continuing"), false)
	before := "old"
	text := wire.ToolCallContent{Content: &wire.ToolCallContentContent{Type: "content", Content: wire.TextBlock("The typed result")}}
	diff := wire.ToolCallContent{Diff: &wire.ToolCallContentDiff{Type: "diff", Path: "/fixture/report.go", OldText: &before, NewText: "new"}}
	e.updateTool(s, turn, wire.SessionToolCallUpdate{ToolCallId: "edit", Content: []wire.ToolCallContent{text, diff}})
	status := wire.ToolCallStatusCompleted
	e.updateTool(s, turn, wire.SessionToolCallUpdate{ToolCallId: "edit", Status: &status})
	got := s.Items[0]
	if len(s.Items) != 2 || got.Status != "completed" || got.WorkerTool.Title != title || got.WorkerTool.Output != "The typed result" || len(got.WorkerTool.Diffs) != 1 || *got.WorkerTool.Diffs[0].Before != "old" {
		t.Fatalf("original tool or partial update lost: %+v / %+v", s.Items, got.WorkerTool)
	}
	e.updateTool(s, turn, wire.SessionToolCallUpdate{ToolCallId: "edit", Content: []wire.ToolCallContent{}})
	if len(s.Items) != 2 || s.Items[0].WorkerTool.Output != "" || len(s.Items[0].WorkerTool.Diffs) != 0 || s.Items[0].WorkerTool.Title != title {
		t.Fatal("explicit empty ACP content did not replace only the payload")
	}
}

func TestACPWorkerWorkspaceFileURIAndPermissionBoundaries(t *testing.T) {
	options := fixtureOptions(t, "")
	e := fixtureEngine(t, options, true)
	workspace := filepath.Join(t.TempDir(), "Application Support", "Caelis Bot", "Tasks", "task-acp-img")
	if err := os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	pngBytes, err := base64.StdEncoding.DecodeString(pngFixture)
	if err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(workspace, "demo shot.png")
	if err := os.WriteFile(inside, pngBytes, 0600); err != nil {
		t.Fatal(err)
	}
	outsideDir := filepath.Join(t.TempDir(), "brain")
	if err := os.MkdirAll(outsideDir, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(outsideDir, "external.png")
	if err := os.WriteFile(outside, pngBytes, 0600); err != nil {
		t.Fatal(err)
	}
	escape := filepath.Join(workspace, "escape.png")
	if err := os.Symlink(outside, escape); err != nil {
		t.Fatal(err)
	}

	insideURI := (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(inside), "/")}).String()
	outsideURI := (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(outside), "/")}).String()
	escapeURI := (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(escape), "/")}).String()

	text := "成果：[工作区截图](" + insideURI + ") · [外部路径](" + outsideURI + ") · [逃逸链接](" + escapeURI + ")"
	s := &session{
		path: filepath.Join(options.Directory, "acp-workers", "task-acp-img.json"),
		savedSession: savedSession{
			Version:    1,
			Session:    "acp-session-1",
			Workspace:  workspace,
			Phase:      "idle",
			Task:       api.Task{ID: "task-acp-img", Workspace: workspace, Status: "completed"},
			Operations: map[string]operation{},
			Items: []api.Item{{
				ID:      "turn-1/assistant",
				TurnKey: "turn-1",
				Kind:    "assistant",
				Status:  "completed",
				Text:    text,
			}},
		},
	}
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	e.workers[s.Task.ID] = s

	obs, err := e.ObserveWork(t.Context(), s.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(obs.Items) != 1 || len(obs.Items[0].Links) != 1 || obs.Items[0].Links[0].Image == nil {
		t.Fatalf("expected 1 authorized workspace image link in observation, got %+v", obs.Items)
	}
	link := obs.Items[0].Links[0]
	if link.Destination != insideURI || link.File.Name != "demo shot.png" {
		t.Fatalf("unexpected link: %+v", link)
	}
	file, err := e.ReadWorkFile(t.Context(), s.Task.ID, link.Image.ID)
	if err != nil || file.MediaType != "image/png" || string(file.Data) != string(pngBytes) {
		t.Fatalf("ReadWorkFile failed: %+v %v", file, err)
	}
	// Cross-task ownership check must fail.
	if _, err := e.ReadWorkFile(t.Context(), "other-task", link.Image.ID); err == nil {
		t.Fatal("foreign task read another ACP Worker's file")
	}
	// Reopen from persisted JSON (historical reference recovery).
	reopened := fixtureEngine(t, options, true)
	history, err := reopened.ReadWorkConversation(t.Context(), s.Task.ID)
	if err != nil || len(history) != 1 || len(history[0].Links) != 1 || history[0].Links[0].Image == nil {
		t.Fatalf("reopened ACP Worker lost workspace image link: %+v %v", history, err)
	}
	reopenedFile, err := reopened.ReadWorkFile(t.Context(), s.Task.ID, history[0].Links[0].Image.ID)
	if err != nil || string(reopenedFile.Data) != string(pngBytes) {
		t.Fatalf("reopened ReadWorkFile failed: %v", err)
	}
	// Deleting the workspace file makes ReadWorkFile fail cleanly.
	if err := os.Remove(inside); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.ReadWorkFile(t.Context(), s.Task.ID, link.Image.ID); err == nil {
		t.Fatal("deleted workspace file remained readable")
	}
}

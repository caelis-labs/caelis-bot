package acp

import (
	"encoding/base64"
	"os"
	"path/filepath"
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

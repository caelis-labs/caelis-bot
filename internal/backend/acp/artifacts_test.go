package acp

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestACPOriginalNotebookCardRemainsBoundToVerifiedBytes(t *testing.T) {
	options := fixtureOptions(t, "")
	e := fixtureEngine(t, options, false)
	if err := os.MkdirAll(options.Notebook, 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(options.Notebook, "original.a2ui")
	body := []byte(`{"synthetic":"original"}`)
	if err := os.WriteFile(source, body, 0600); err != nil {
		t.Fatal(err)
	}
	hidden := filepath.Join(options.Notebook, ".bot-runtime")
	if err := os.Mkdir(hidden, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hidden, "fixture.json"), []byte("private marker"), 0600); err != nil {
		t.Fatal(err)
	}
	item := api.Item{ID: "original-assistant", Kind: "assistant", Status: "completed", Text: fmt.Sprintf("[Card](original.a2ui#sha256=%x) [Wrong](original.a2ui#sha256=%064d) [Private](.bot-runtime/fixture.json)", sha256.Sum256(body), 0)}
	e.resident.Session = "original-session"
	e.resident.Workspace = options.Notebook
	e.publishLinks(e.resident, &item)
	if len(item.Links) != 1 || len(item.Artifacts) != 1 || !item.Artifacts[0].A2UI {
		t.Fatalf("unexpected scoped links: %+v", item.Links)
	}
	e.resident.Items = []api.Item{item}
	if err := e.resident.save(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	restored := fixtureEngine(t, options, false)
	path, err := restored.Artifact(item.Artifacts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != string(body) {
		t.Fatalf("retained card = %q %v", content, err)
	}
}

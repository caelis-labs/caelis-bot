package acp

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	wire "github.com/caelis-labs/acp-go-sdk"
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

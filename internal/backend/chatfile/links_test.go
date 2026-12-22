package chatfile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestLinkedPrototypeScreenshot(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"report (1).HtM", "preview.png"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const text = "[![Revenue](preview.png)](<report (1).HtM>)"
	view := api.Item{ID: "reply", Text: text}
	projector := Projector{Notebook: root, Register: func(string, string) bool { return true }}
	projector.Project(&view)
	if view.ChatText != text || view.Text != "Revenue" || len(view.Links) != 2 || view.Links[0].File.ID == "" || view.Links[1].Source == nil {
		t.Fatalf("lost document or cover: %#v", view)
	}
	files, links, paths := WorkerCitations(root, text, filepath.Base)
	if len(files) != 2 || len(links) != 2 || len(paths) != 2 || links[0].File.Name != "report (1).HtM" || links[1].Image == nil || links[1].Image.ID != "preview.png" {
		t.Fatal("missing worker cover", links)
	}
}

func TestLinkedImageTextProjection(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"preview.png", "report one.html"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	projector := Projector{Notebook: root, Register: func(string, string) bool { return true }}
	const remote = "[![Cover](preview.png)](https://example.com/page)"
	const outside = "[![Cover](preview.png)](../outside.html)"
	for _, tc := range []struct{ source, want string }{
		{"[![](preview.png)](report%20one.html)", "report one.html"},
		{"[![  ](preview.png)](<report one.html>)", "report one.html"},
		{remote, remote},
		{outside, outside},
		{remote + " [Report](report%20one.html) [![](preview.png)](<report one.html>)", remote + " Report report one.html"},
	} {
		view := api.Item{ID: "reply", Text: tc.source}
		projector.Project(&view)
		if view.Text != tc.want || view.ChatText != tc.source || len(view.Links) == 0 || view.Links[0].File.ID == "" {
			t.Errorf("%s projected as %q, links %#v", tc.source, view.Text, view.Links)
		}
	}
}

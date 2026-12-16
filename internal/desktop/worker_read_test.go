package desktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestWorkerReadUsesOnlyOwnedFile(t *testing.T) {
	root, err := api.ResolveTaskWorkspace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "data")
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "example.ts")
	if err = os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "example.ts"), []byte("wrong"), 0600); err != nil {
		t.Fatal(err)
	}
	task := api.Task{ID: "task", Workspace: root}
	var opened int
	s := &Service{workerTasks: func() []api.Task { return []api.Task{task} }, openArtifactPreview: func() { opened++ }}
	locate := func(loc string) *api.WorkerReadFile {
		return s.registerWorkerRead(task, api.Item{ID: "tool", TurnKey: "turn", WorkerReadLocation: loc})
	}
	ref := locate(filepath.Join("data", "example.ts"))
	if ref == nil || ref.Path != path || ref.Name != "example.ts" || locate(path).ID != ref.ID {
		t.Fatal("missing or ambiguous selection")
	}
	if err = s.ShowArtifactPreview(ref.ID); err != nil || opened != 1 || s.artifactPreview.ID != ref.ID {
		t.Fatalf("reader %v", err)
	}
	if got, err := s.PreviewWorkerRead(ref.ID); err != nil || got.Text != "original" {
		t.Fatalf("preview %v %v", got, err)
	}
	if _, err := s.PreviewArtifact(ref.ID); err == nil {
		t.Fatal("local read escaped to Web")
	}
	for _, loc := range []string{"", "../example.ts", "data/../example.ts", filepath.Join(t.TempDir(), "example.ts"), "file:///example.ts", dir} {
		if locate(loc) != nil {
			t.Fatal("unsafe location", loc)
		}
	}
	if os.Symlink(path, filepath.Join(root, "link.ts")) == nil && locate("link.ts") != nil {
		t.Fatal("followed symlink")
	}
	task.Machine = "peer"
	if locate(path) != nil || s.ShowArtifactPreview(ref.ID) == nil {
		t.Fatal("remote read")
	}
	task.Machine = ""
	if err = os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewWorkerRead(ref.ID); err == nil {
		t.Fatal("deleted file")
	}
	if err = os.WriteFile(path, []byte("replaced"), 0600); err != nil {
		t.Fatal(err)
	}
	if s.ShowArtifactPreview(ref.ID) == nil || opened != 1 {
		t.Fatal("replacement file")
	}
}

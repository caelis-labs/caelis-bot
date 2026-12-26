package bot

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
)

type taskCopyToolFixture struct {
	api.TaskProvider
	copy      api.TaskFileCopy
	task, ref string
}

func (f *taskCopyToolFixture) MaterializeTaskFile(_ context.Context, task, ref string, refresh bool) (api.TaskFileCopy, error) {
	f.task, f.ref = task, ref
	return f.copy, nil
}
func TestTaskFileToolProvidesActualReadableALocalCopy(t *testing.T) {
	r, _, _ := fixture(t)
	path := filepath.Join(t.TempDir(), "result.csv")
	if err := os.WriteFile(path, []byte("name,value\nfixture,42\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f := &taskCopyToolFixture{copy: api.TaskFileCopy{ID: api.TaskArtifactID("owned-task", "native-file"), Name: "result.csv", Path: path, SHA256: "checked-native-bytes", Bytes: 22, Cached: true, FetchedAt: 12345}}
	if err := r.ConfigureTasks(f, nil); err != nil {
		t.Fatal(err)
	}
	out := r.callTasksV3(t.Context(), map[string]any{"type": "read", "task": "owned-task", "file": "native-file"})
	if out.IsError || f.task != "owned-task" || f.ref != "native-file" {
		t.Fatal(out)
	}
	data := out.StructuredContent["data"].(map[string]any)
	actual, err := os.ReadFile(data["localPath"].(string))
	if err != nil || string(actual) != "name,value\nfixture,42\n" || data["cached"] != true || data["sha256"] != f.copy.SHA256 {
		t.Fatal("Agent received only a remote handle, not readable bytes", data, err)
	}
}

func TestNotebookWorkerFileTool(t *testing.T) {
	r, _, now := fixture(t)
	// The workspace can become available through another resident after
	// this one has already connected.
	peer := r.ForProvider("caelis")
	defer peer.Close()
	root := t.TempDir()
	vault, err := notebook.OpenVault(filepath.Join(root, "Notebook"))
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	peer.ConfigureNotebook(vault)
	source := filepath.Join(root, "worker-output")
	data := []byte("verified bytes")
	if err = os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	f := &taskCopyToolFixture{copy: api.TaskFileCopy{ID: api.TaskArtifactID("owned", "file"), Name: "report.csv", SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), Bytes: int64(len(data)), Path: source}}
	if err = r.ConfigureTasks(f, nil); err != nil {
		t.Fatal(err)
	}
	ctx := api.WithToolInvocation(t.Context(), api.ToolInvocation{Provider: "codex", Session: "resident", Turn: "turn", CallID: "copy"})
	req := []byte(`{"request":{"type":"read","task":"owned","file":"file","notebook":true}}`)
	if !r.CallTool(t.Context(), "tasks", req).IsError {
		t.Fatal("unbound invocation staged a file")
	}
	var last string
	for range 2 {
		reply := r.CallTool(ctx, "tasks", req)
		if reply.IsError {
			t.Fatal(reply)
		}
		path := reply.StructuredContent["data"].(map[string]any)["localPath"].(string)
		if filepath.Dir(filepath.Dir(path)) != filepath.Join(vault.Path(), "artifacts", now.Format("2006/01/02")) || last != "" && last != path {
			t.Fatal("unexpected delivery target", path)
		}
		last = path
	}
	if err := os.WriteFile(last, []byte("user edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if !r.CallTool(ctx, "tasks", req).IsError {
		t.Fatal("replay claimed edited output")
	}
	if data, err := os.ReadFile(last); err != nil || string(data) != "user edit" {
		t.Fatal("user edit lost")
	}
}

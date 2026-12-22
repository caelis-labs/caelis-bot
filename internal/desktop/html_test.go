package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerfiles"
)

func TestHTMLDocumentClicks(t *testing.T) {
	root, err := api.ResolveTaskWorkspace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	task := api.Task{ID: "worker", Workspace: root}
	path := filepath.Join(root, "原型 #1 (A+B) 50% & 'test'.HtMl")
	if err := os.WriteFile(path, []byte("<button>Open</button>"), 0600); err != nil {
		t.Fatal(err)
	}
	var opened []string
	s := &Service{
		workerTasks:         func() []api.Task { return []api.Task{task} },
		openHTMLFile:        func(p string) error { opened = append(opened, p); return nil },
		openArtifactFile:    func(string) error { t.Fatal("used file association"); return nil },
		openArtifactPreview: func() { t.Fatal("opened reader") },
	}
	s.localChat.files = map[string]localChatFile{}
	item := api.Item{ID: "msg", Kind: "assistant", Status: "completed", Text: markdownFile("原型", path)}
	projectLocalChatFiles(&item, s.localChat.files)
	read := s.registerWorkerRead(task, api.Item{ID: "read", TurnKey: "turn", WorkerReadLocation: filepath.Base(path)})
	if len(item.Links) != 1 || item.Links[0].File.ID == "" || read == nil {
		t.Fatal("missing handle")
	}
	local := item.Links[0].File.ID
	if _, err := s.PreviewLocalDocument(local); err == nil {
		t.Fatal("local HTML remains previewable")
	}
	if _, err := s.PreviewWorkerRead(read.ID); err == nil {
		t.Fatal("Worker HTML remains previewable")
	}
	if len(opened) != 0 {
		t.Fatal("passive open")
	}
	for i, id := range []string{local, read.ID} {
		if err := s.OpenHTMLDocument(id); err != nil || len(opened) != i+1 || opened[i] != path {
			t.Fatal("wrong browser target", opened, err)
		}
	}
	task.Machine = "remote"
	if s.OpenHTMLDocument(read.ID) == nil {
		t.Fatal("lost task ownership")
	}
	task.Machine = ""
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{path, "", local, read.ID} {
		if s.OpenHTMLDocument(id) == nil || len(opened) != 2 {
			t.Fatal("accepted stale or unowned handle")
		}
	}
}

func TestHTMLAttachmentUsesRetainedBytes(t *testing.T) {
	root := t.TempDir()
	name := "附件 1.HTM"
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, []byte("<p>original</p>"), 0600); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(root, "uploads")
	inputs, err := workerfiles.OpenInputs(store)
	if err != nil {
		t.Fatal(err)
	}
	prepared, refs, err := inputs.Retain(t.Context(), "upload", "caption", []api.InputFile{{Name: name, Path: path}})
	if err != nil || len(refs) != 1 {
		t.Fatal(err)
	}
	b := backend.NewService(nil, nil, nil, nil, nil)
	backend.ConfigureWorkerInputs(b, store)
	b.ConfigureUploadArtifactCopies(workerfiles.OpenOutputs(filepath.Join(root, "copies")))
	var calls int
	var copied string
	s := &Service{
		copyText:            func(text string) bool { copied = text; return true },
		resolveArtifact:     func(id string) (string, error) { return backend.ResolveRemoteArtifact(b, id) },
		resolveArtifactCopy: func(id string) (api.TaskFileCopy, error) { return backend.ResolveRemoteArtifactCopy(b, id) },
		openHTMLFile: func(p string) error {
			calls++
			data, err := os.ReadFile(p)
			if err != nil || string(data) != "<p>original</p>" || filepath.Base(p) != "content.HTM" {
				t.Fatal("wrong attachment", p, err)
			}
			return nil
		},
	}
	if err := s.CopyArtifactContent(refs[0].ID); err != nil || copied != "<p>original</p>" || calls != 0 {
		t.Fatal("copy HTML source without launching a browser", err)
	}
	if err := s.OpenHTMLDocument(refs[0].ID); err != nil || calls != 1 {
		t.Fatal("attachment open", err)
	}
	if err := os.WriteFile(prepared[0].Path, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if s.OpenHTMLDocument(refs[0].ID) == nil || calls != 1 {
		t.Fatal("used stale copy")
	}
}

func TestHTMLDocumentRejectsUnsafeFilesAndReportsLaunchFailure(t *testing.T) {
	root := t.TempDir()
	var calls int
	var path string
	s := &Service{
		resolveArtifactCopy: func(id string) (api.TaskFileCopy, error) {
			if id != "owned" {
				return api.TaskFileCopy{}, errLocalChatFile
			}
			return api.TaskFileCopy{Name: "display.html", Path: path}, nil
		},
		openHTMLFile: func(string) error { calls++; return errors.New("private system error") },
	}
	for _, sample := range []struct{ name, data string }{
		{"fake.html.txt", "plain"}, {"renamed.htm", "MZ"}, {"shell.html", "#!/bin/sh"}, {"fake.HTML.exe", "program"}, {"actual.html", "<html>"},
	} {
		path = filepath.Join(root, sample.name)
		if err := os.WriteFile(path, []byte(sample.data), 0600); err != nil {
			t.Fatal(err)
		}
		if s.OpenHTMLDocument(path) == nil || calls != 0 {
			t.Fatal("accepted raw path")
		}
		if err := s.OpenHTMLDocument("owned"); err != errLocalChatFile {
			t.Fatal("unsanitized or missing error", err)
		}
		if sample.name != "actual.html" && calls != 0 {
			t.Fatal("launched", sample.name)
		}
	}
	if calls != 1 {
		t.Fatal("missing or repeated launch")
	}
}

package caelis

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
	"github.com/caelis-labs/caelis-bot/internal/testutil"
)

func TestResidentFileCopiesAndReceipts(t *testing.T) {
	for _, outcome := range []string{"accepted", "unknown"} {
		t.Run(outcome, func(t *testing.T) {
			var calls atomic.Int32
			received := make(chan wire.PromptRequest, 1)
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				var request wire.PromptRequest
				if !strings.HasSuffix(r.URL.Path, "/main/prompt") || json.NewDecoder(r.Body).Decode(&request) != nil {
					t.Error("unexpected native operation")
				}
				// Publish the decoded request before deliberately losing the response.
				if calls.Add(1) == 1 {
					received <- request
				}
				if outcome == "unknown" {
					drop(w)
					return
				}
				writeFixture(w, wire.CommandResult{OperationId: value(request.OperationId), Outcome: "accepted", Target: &wire.CommandTarget{TurnId: pointer("turn")}})
			})
			in := api.Submission{ID: "original", Text: "Check the reports"}
			var files []api.InputFile
			for i, name := range []string{"报告 1.pdf", "报告 1.pdf", "sales.xlsx", "archive.zip"} {
				path := filepath.Join(t.TempDir(), "selected")
				if err := os.WriteFile(path, []byte{byte(i)}, 0600); err != nil {
					t.Fatal(err)
				}
				files = append(files, api.InputFile{Name: name, Path: path})
			}
			r, err := s.Submit(t.Context(), in, files)
			var request wire.PromptRequest
			select {
			case request = <-received:
			default:
				t.Fatal("native request was not received", r.Outcome, err)
			}
			if err != nil || r.Outcome != outcome || len(request.ContentParts) != 5 || value(request.ContentParts[0].Text) != in.Text {
				t.Fatal("native submission lost its text or files", r.Outcome, err)
			}
			var paths []string
			for i, part := range request.ContentParts[1:] {
				note := value(part.Text)
				_, rest, _ := strings.Cut(note, `path="`)
				path, _, _ := strings.Cut(rest, `"`)
				path = filepath.FromSlash(path)
				data, err := os.ReadFile(path)
				if err != nil || len(data) != 1 || data[0] != byte(i) || !filepath.IsAbs(path) || filepath.Dir(filepath.Dir(path)) != filepath.Join(filepath.Dir(s.path), residentInputs) || !strings.HasSuffix(path, files[i].Name) || strings.Contains(note, "ReadResource") {
					t.Fatal("native file copy unavailable or misbound", i, err)
				}
				info, err := os.Lstat(path)
				if err != nil || !localstate.HasPrivateMode(path, info, 0600) || privateDir(filepath.Dir(path)) != nil || privateDir(filepath.Dir(filepath.Dir(path))) != nil {
					t.Fatal("file or parent is not private")
				}
				paths = append(paths, path)
				if err := os.Remove(files[i].Path); err != nil {
					t.Fatal(err)
				}
			}
			restored := New(Options{Directory: filepath.Dir(s.path)})
			restored.client, restored.connected = s.client, true
			v := restored.state.Views["main"]
			v.CommandCaughtUp = true
			v.Items = []api.Item{{Kind: "user", RequestID: in.ID, Text: value(request.ContentParts[1].Text)}}
			if got := restored.Snapshot().Items[0].Text; got != in.Text {
				t.Fatal("native file note reached user history")
			}
			retry := func() {
				t.Helper()
				if got, err := restored.Submit(t.Context(), in, files); err != nil || got.Outcome != outcome || calls.Load() != 1 {
					t.Fatal("retried attachment changed the original receipt", got.Outcome, calls.Load(), err)
				}
			}
			retry()
			changed := append([]api.InputFile(nil), files...)
			changed[0].Name = "another.pdf"
			if got, err := restored.Submit(t.Context(), in, changed); err != nil || got.Outcome != "rejected" || calls.Load() != 1 {
				t.Fatal("reused the original receipt for different files")
			}
			storage, err := restored.AttachmentStorage()
			if err != nil || storage.Files != 4 || storage.EligibleFiles != 0 {
				t.Fatal(storage, err)
			}
			dir := filepath.Dir(paths[0])
			old := time.Now().Add(-31 * 24 * time.Hour)
			for _, p := range append(paths, dir) {
				if err := os.Chtimes(p, old, old); err != nil {
					t.Fatal(err)
				}
			}
			trash := func(p string) error {
				if p != dir {
					t.Fatal("unrelated path")
				}
				return os.Rename(p, filepath.Join(t.TempDir(), "trashed"))
			}
			v.State.Run.Active = pointer(true)
			if _, err := restored.TrashOldAttachments(t.Context(), trash); err == nil {
				t.Fatal("cleaned during a turn")
			}
			v.State.Run.Active = pointer(false)
			_, err = restored.TrashOldAttachments(t.Context(), trash)
			if (err != nil) != (outcome == "unknown") {
				t.Fatal("cleanup ignored original receipt", err)
			}
			retry()
			if _, err := os.Stat(paths[0]); os.IsNotExist(err) != (outcome == "accepted") {
				t.Fatal("cleanup or retry changed protected copies", err)
			}
		})
	}
}

func TestResidentFileStagingRejectsChanges(t *testing.T) {
	s := fixtureSession(t, func(http.ResponseWriter, *http.Request) { t.Error("invalid input reached native transport") })
	file := workerInput{Name: "a.zip", Data: []byte("one")}
	stage := func() (string, error) {
		return s.inputFilePath(t.Context(), residentInputs, "main", "op", 0, file, true)
	}
	first, err := stage()
	if err != nil {
		t.Fatal(err)
	}
	if again, err := stage(); err != nil || again != first {
		t.Fatal("unstable copy", err)
	}
	file.Data = []byte("two")
	if _, err = stage(); err == nil {
		t.Fatal("replaced previously staged bytes")
	}
	for _, bad := range []string{"..", "../a.zip", `..\a.zip`, "bad\nname"} {
		file.Name = bad
		if _, err = stage(); err == nil {
			t.Fatal("accepted invalid name")
		}
	}
	if data, err := os.ReadFile(first); err != nil || string(data) != "one" {
		t.Fatal("original changed", err)
	}
	for _, path := range []string{t.TempDir(), filepath.Join(t.TempDir(), "absent")} {
		got, err := s.Submit(t.Context(), api.Submission{ID: "failed", Text: "check"}, []api.InputFile{{Name: "missing.zip", Path: path}})
		if err != nil || got.Outcome != "rejected" || strings.Contains(got.Message, path) {
			t.Fatal("exposed attachment failure")
		}
	}
}

func TestResidentFileLinksRetainCardAcrossReplay(t *testing.T) {
	notebook := t.TempDir()
	card := filepath.Join(notebook, "first card.a2ui")
	original := []byte(`root = Text("original")`)
	if err := os.WriteFile(card, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(notebook, "report.xlsx"), []byte("report"), 0600); err != nil {
		t.Fatal(err)
	}
	text := "Before\n\n[card](first%20card.a2ui)\n\n[checked](first%20card.a2ui#sha256=" + digest(original) + ")\n\n[report](report.xlsx)"
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("after") == "" {
			historyFrames(w, wire.SessionFeedDelivery{Kind: "sync", Source: "exact"},
				wire.SessionFeedDelivery{Kind: "append_page", Source: "exact", NextCursor: pointer("live"), Events: []wire.Envelope{historyMessage("answer", "turn", text)}})
			return
		}
		historyFrames(w, wire.SessionFeedDelivery{Kind: "replace_begin", Source: "replacement", SnapshotId: pointer("snap")}, wire.SessionFeedDelivery{Kind: "replace_page", Source: "replacement", SnapshotId: pointer("snap"), Events: []wire.Envelope{historyMessage("answer", "turn", text)}}, wire.SessionFeedDelivery{Kind: "replace_end", Source: "replacement", SnapshotId: pointer("snap"), Page: pointer(1)}, wire.SessionFeedDelivery{Kind: "sync", Source: "exact", NextCursor: pointer("next")})
	})
	var first string
	for i := range 2 {
		s.tools = &api.ToolConnection{NotebookDirectory: notebook}
		if err := s.watch(t.Context(), s.client, "main", "instance"); err != io.EOF {
			t.Fatal(err)
		}
		items := s.Snapshot().Items
		if len(items) != 1 || items[0].ChatText != text || len(items[0].Links) != 3 || len(items[0].Artifacts) != 3 {
			t.Fatal("missing inline links", items)
		}
		for n, link := range items[0].Links {
			if link.File.A2UI != (n < 2) || link.File.ID == "" {
				t.Fatal("file type or handle", link)
			}
			path, err := s.Artifact(link.File.ID)
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil || n < 2 && string(got) != string(original) || n == 2 && string(got) != "report" {
				t.Fatal("snapshot changed", err)
			}
		}
		if i == 0 {
			first = items[0].Links[0].File.ID
			if err := os.WriteFile(card, []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
			restored := New(Options{Directory: filepath.Dir(s.path)})
			restored.client, restored.connected = s.client, true
			s = restored
		} else if items[0].Links[0].File.ID != first {
			t.Fatal("different handle on replay")
		}
	}
	if _, err := s.Artifact("chat-a2ui-forged"); err == nil {
		t.Fatal("accepted forged handle")
	}
}

func TestResidentFileHistoryKeepsOnlyVerifiedMedia(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{"preview.png": "image bytes", "card.a2ui": `root = Text("earlier")`} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		event := historyMessage("older", "turn", "[image](preview.png)\n\n[card](card.a2ui#sha256="+digest([]byte(`root = Text("earlier")`))+")")
		historyFrames(w, wire.SessionFeedDelivery{Kind: "append_page", Source: "exact", Events: []wire.Envelope{event}},
			wire.SessionFeedDelivery{Kind: "sync", Source: "exact"})
	})
	s.tools = &api.ToolConnection{NotebookDirectory: root}
	s.state.Views["main"].HistoryBefore = "before"
	if err := s.LoadEarlier(t.Context()); err != nil {
		t.Fatal(err)
	}
	items := s.Snapshot().Items
	if len(items) != 1 || len(items[0].Links) != 2 || !items[0].Links[1].File.A2UI {
		t.Fatal("earlier reply lost its links or card")
	}
	link := items[0].Links[0]
	if link.Source != nil || link.File.ID != "" || link.Image == nil || !link.Image.Unavailable || !strings.Contains(items[0].ChatText, "[image](preview.png)") {
		t.Fatal("earlier reply adopted the current image or lost its Markdown")
	}
	restored := New(Options{Directory: filepath.Dir(s.path)})
	if _, err := restored.Artifact(items[0].Links[1].File.ID); err != nil {
		t.Fatal("older card was not retained", err)
	}
}

func TestResidentFileLinksRejectUnownedAndInvalidSources(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.a2ui")
	for path, data := range map[string][]byte{outside: []byte("outside"), filepath.Join(root, "card.a2ui"): []byte("changed"), filepath.Join(root, "large.a2ui"): make([]byte, api.MaxA2UISourceBytes+1), filepath.Join(root, "invalid.a2ui"): {0xff}, filepath.Join(root, ".attachments", "hidden.a2ui"): []byte("hidden")} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := testutil.Redirect(filepath.Dir(outside), filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	s := New(Options{Directory: t.TempDir()})
	s.tools = &api.ToolConnection{NotebookDirectory: root}
	for _, target := range []string{filepath.ToSlash(outside), "escape/outside.a2ui", ".attachments/hidden.a2ui", "missing.a2ui", "invalid.a2ui", "large.a2ui", "card.a2ui#sha256=" + strings.Repeat("a", 64), "card.a2ui#sha256=broken", "file://example.com/file.a2ui", "https://example.com/file.a2ui"} {
		items := []api.Item{{ID: "one", Kind: "assistant", Status: "completed", Text: "[x](<" + target + ">)"}}
		s.projectResidentFiles("main", items, false)
		if len(items[0].Artifacts) != 0 || len(s.state.ChatFiles) != 0 {
			t.Fatal("unowned or invalid card acquired a handle", target)
		}
	}
	for _, item := range []api.Item{{Kind: "user", Status: "completed"}, {Kind: "assistant", Status: "inProgress"}, {Kind: "tool", Status: "completed"}} {
		item.ID, item.Text = "id", "[card](card.a2ui)"
		s.projectResidentFiles("main", []api.Item{item}, false)
		if len(s.state.ChatFiles) != 0 {
			t.Fatal("non-final assistant content registered a file")
		}
	}
}

func TestNotebookSnapshotSurvivesResidentRestart(t *testing.T) {
	root := t.TempDir()
	vault, err := notebook.OpenVault(filepath.Join(root, "Notebook"))
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	source := filepath.Join(root, "source")
	bytes := []byte("report")
	if err := os.WriteFile(source, bytes, 0600); err != nil {
		t.Fatal(err)
	}
	original, err := vault.StageWorkerFile("copy", api.TaskFileCopy{ID: "owned", Name: "result.csv", Bytes: int64(len(bytes)), Path: source, SHA256: digest(bytes)}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(vault.Path(), original)
	if err != nil {
		t.Fatal(err)
	}
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		historyFrames(w, wire.SessionFeedDelivery{Kind: "sync", Source: "exact"}, wire.SessionFeedDelivery{Kind: "append_page", Source: "exact", NextCursor: pointer("live"), Events: []wire.Envelope{historyMessage("answer", "turn", "[report]("+filepath.ToSlash(rel)+")")}})
	})
	s.tools = &api.ToolConnection{NotebookDirectory: vault.Path()}
	if err := s.watch(t.Context(), s.client, "main", "instance"); err != io.EOF {
		t.Fatal(err)
	}
	items := s.Snapshot().Items
	if len(items) != 1 || len(items[0].Links) != 1 {
		t.Fatal("no delivery")
	}
	id := items[0].Links[0].File.ID
	if err := os.Remove(original); err != nil {
		t.Fatal(err)
	}
	restored := New(Options{Directory: filepath.Dir(s.path)})
	copy, err := restored.Artifact(id)
	if err != nil || copy == original {
		t.Fatal("no durable copy", err)
	}
	if got, err := os.ReadFile(copy); err != nil || string(got) != string(bytes) {
		t.Fatal("wrong bytes", err)
	}
}

package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/chatfile"
	"github.com/caelis-labs/caelis-bot/internal/chatlog"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
)

func TestNotebookDeliveryLifecycle(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 2, 20, 23, 59, 0, 0, zone)
	for _, scenario := range []string{
		"expire", "card", "undelivered", "busy", "cancelled", "edit", "replacement",
		"hold", "lease", "companion", "note", "report.py", "files.csv", "extensionless relative",
		"unreadable", "large unrelated", "path citation", "lost snapshot", "link", "directory link",
		"hardlink", "delayed", "unknown receipt", "history only", "no owner", "commentary",
	} {
		t.Run(scenario, func(t *testing.T) {
			root := t.TempDir()
			vault, err := notebook.OpenVault(filepath.Join(root, "Notebook"))
			if err != nil {
				t.Fatal(err)
			}
			defer vault.Close()
			opts := SessionOptions{Directory: vault.Path(), StateFile: filepath.Join(root, "codex", "binding.json")}
			write := func(p, s string) {
				t.Helper()
				if err := os.WriteFile(p, []byte(s), 0600); err != nil {
					t.Fatal(err)
				}
			}
			name, body := "result.csv", "name,value\nvalue,42"
			if scenario == "card" {
				name, body = "brief.a2ui", `root = Text("Hello")`
			}
			src := filepath.Join(root, "worker")
			write(src, body)
			file := api.TaskFileCopy{ID: "owned", Name: name, Path: src, Bytes: int64(len(body)), SHA256: chatfile.Digest([]byte(body))}
			path, err := vault.StageWorkerFile("unique", file, day)
			if err != nil {
				t.Fatal(err)
			}
			if again, err := vault.StageWorkerFile("unique", file, day.AddDate(0, 0, 1)); err != nil || again != path {
				t.Fatal("replay", again, err)
			}
			dir := filepath.Dir(path)
			rel, err := filepath.Rel(vault.Path(), path)
			if err != nil {
				t.Fatal(err)
			}
			destination := filepath.ToSlash(rel)
			if scenario == "card" {
				destination += "#sha256=" + file.SHA256
			}
			item := api.Item{ID: "result", ChatOwner: "codex-fixture", Kind: "assistant", Status: "completed", SeenAt: day.UnixMicro(), Text: "[Report](" + destination + ")"}
			NewSession(opts).projectChatLinks(&item, false)
			if len(item.Links) != 1 || item.Links[0].File.ID == "" {
				t.Fatalf("missing projection %#v", item)
			}
			id := item.Links[0].File.ID
			reopened := NewSession(opts)
			saved, err := reopened.Artifact(id)
			if err != nil || saved == path {
				t.Fatal("missing independent handle", saved, err)
			}
			var extra []api.Item
			switch scenario {
			case "edit":
				write(path, "changed")
			case "replacement":
				st, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path, filepath.Join(root, "replaced")); err != nil {
					t.Fatal(err)
				}
				write(path, body)
				if err := os.Chtimes(path, st.ModTime(), st.ModTime()); err != nil {
					t.Fatal(err)
				}
			case "hold":
				write(filepath.Join(dir, ".keep"), "")
			case "lease":
				write(filepath.Join(dir, ".in-use"), "")
			case "companion":
				write(filepath.Join(dir, "style.css"), "")
			case "note":
				write(filepath.Join(vault.Path(), "MEMORY.md"), "[keep]("+destination+")")
			case "report.py":
				write(filepath.Join(vault.Path(), scenario), "source = r'"+path+"'\n")
			case "files.csv":
				write(filepath.Join(vault.Path(), scenario), "source,path\nreport,"+path+"\n")
			case "extensionless relative":
				write(filepath.Join(vault.Path(), "manifest"), "./"+destination+"\n")
			case "unreadable":
				manifest := filepath.Join(vault.Path(), "inventory")
				write(manifest, path)
				if err := os.Chmod(manifest, 0); err != nil {
					t.Fatal(err)
				}
				if _, err := os.ReadFile(manifest); !errors.Is(err, os.ErrPermission) {
					t.Skip("host does not enforce read permissions")
				}
			case "large unrelated":
				manifest := filepath.Join(vault.Path(), "large.txt")
				write(manifest, "no references")
				if err := os.Truncate(manifest, api.MaxWorkFileBytes+1); err != nil {
					t.Fatal(err)
				}
			case "path citation":
				other := item
				other.ID = "path-only"
				other.Links = []api.ChatLink{{Destination: destination, File: api.Artifact{ID: "path-only", Name: name}}}
				extra = append(extra, other)
			case "lost snapshot":
				write(saved, "wrong")
			case "link":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(src, path); err != nil {
					t.Skip(err)
				}
			case "directory link":
				outside := filepath.Join(root, "outside")
				if err := os.Rename(dir, outside); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, dir); err != nil {
					t.Skip(err)
				}
			case "hardlink":
				if err := os.Link(path, filepath.Join(root, "alias")); err != nil {
					t.Skip(err)
				}
			case "delayed":
				item.SeenAt = day.AddDate(0, 0, 1).UnixMicro()
			case "unknown receipt":
				write(filepath.Join(root, "notebook-deliveries", filepath.Base(dir), "receipt.json"), "{}")
			case "no owner":
				item.ChatOwner = ""
			case "commentary":
				item.WorkerPhase = "commentary"
			case "history only":
				item.ChatHistoryOnly = true
			}
			log := chatlog.Open(filepath.Join(root, "chat.sqlite"))
			if scenario != "undelivered" {
				log.Observe(append(extra, item))
			}
			log.Close()
			calls := 0
			m := notebook.Maintenance{Messages: func(ctx context.Context) ([]api.Item, error) { calls++; return log.NotebookMessages(ctx) }, Resolve: reopened.Artifact, Idle: func() bool { return scenario != "busy" }}
			check := func(want bool) {
				t.Helper()
				_, e := os.Lstat(path)
				if (want && e != nil) || (!want && !errors.Is(e, os.ErrNotExist)) {
					t.Fatalf("want original present=%v, err=%v", want, e)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if scenario == "cancelled" {
				cancel()
			}
			m.Sweep(ctx, vault.Path(), day.AddDate(0, 0, 30))
			check(true)
			due := time.Date(2026, 3, 23, 0, 0, 0, 0, zone)
			m.Sweep(ctx, vault.Path(), due)
			before := calls
			m.Sweep(ctx, vault.Path(), due.Add(time.Hour))
			if calls != before {
				t.Fatal("repeat scan on same day")
			}
			if scenario == "unreadable" {
				check(true)
				manifest := filepath.Join(vault.Path(), "inventory")
				if err := os.Chmod(manifest, 0600); err != nil {
					t.Fatal(err)
				}
				write(manifest, "reference removed")
			}
			// A fresh application can re-enter the same day's sweep.
			restarted := notebook.Maintenance{Messages: m.Messages, Resolve: m.Resolve, Idle: m.Idle}
			restarted.Sweep(ctx, vault.Path(), due)
			expire := scenario == "expire" || scenario == "card" || scenario == "large unrelated" || scenario == "unreadable"
			check(!expire)
			if data, err := os.ReadFile(src); err != nil || string(data) != body {
				t.Fatal("Worker source affected")
			}
			if expire {
				if _, err := vault.StageWorkerFile("unique", file, due); err == nil {
					t.Fatal("deleted content regenerated")
				}
				if scenario == "expire" && !strings.HasPrefix(id, notebook.SnapshotPrefix) {
					t.Fatal("path-backed file expired")
				}
				kept, err := reopened.Artifact(id)
				data, e := os.ReadFile(kept)
				if err != nil || e != nil || string(data) != body {
					t.Fatal("history broken", err, e)
				}
			}
		})
	}
}

func TestNotebookReplayIsBoundToOriginalMessage(t *testing.T) {
	root := t.TempDir()
	vault, err := notebook.OpenVault(filepath.Join(root, "Notebook"))
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	src := filepath.Join(root, "source")
	if err := os.WriteFile(src, []byte("report"), 0600); err != nil {
		t.Fatal(err)
	}
	path, err := vault.StageWorkerFile("copy", api.TaskFileCopy{ID: "source", Name: "report.csv", Path: src, Bytes: 6, SHA256: chatfile.Digest([]byte("report"))}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	opts := SessionOptions{Directory: vault.Path(), StateFile: filepath.Join(root, "codex", "binding.json")}
	project := func(message string, history bool) string {
		t.Helper()
		view := api.Item{ID: message, Text: "[report](<" + filepath.ToSlash(path) + ">)"}
		NewSession(opts).projectChatLinks(&view, history)
		if len(view.Links) != 1 {
			t.Fatal("missing link")
		}
		return view.Links[0].File.ID
	}
	id := project("original", false)
	if !strings.HasPrefix(id, notebook.SnapshotPrefix) {
		t.Fatal("missing live snapshot")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if project("original", true) != id {
		t.Error("lost original history link")
	}
	if project("original", false) != id {
		t.Error("lost original live replay")
	}
	if other := project("older", true); other != "" {
		t.Error("older message acquired another message's snapshot")
	}
}

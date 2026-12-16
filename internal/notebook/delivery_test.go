package notebook

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestNotebookUnknownFilesAndProtectedAreas(t *testing.T) {
	root := t.TempDir()
	v, err := OpenVault(filepath.Join(root, DirectoryName))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	day := time.Date(2026, 1, 1, 18, 0, 0, 0, time.Local)
	write := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("private"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, day, day); err != nil {
			t.Fatal(err)
		}
	}
	src := filepath.Join(root, "worker")
	write(src)
	copy := api.TaskFileCopy{ID: "worker", Name: "report.md", SHA256: contentDigest([]byte("private")), Path: src, Bytes: 7}
	staged, err := v.StageWorkerFile("stage", copy, day)
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{"AGENTS.md", "MEMORY.md", "2026/01/01/note.md", "ChatHistory/2026/01/01.log", ".attachments/input-1/report.md", ".agents/skills/caelis-bot-core/SKILL.md", ".codex/config.toml", ".mcp.json", "cards/2026/01/01/old.a2ui", "artifacts/2026/01/01/old.md", "artifacts/2026/01/01/bot-out-" + strings.Repeat("a", 40) + "/report.md"}
	for _, name := range paths {
		write(filepath.Join(v.Path(), name))
	}
	if err := v.Refresh(t.Context(), day); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(v.Path(), "INDEX.md")
	body, err := os.ReadFile(index)
	if err != nil || strings.Contains(string(body), "report.md") || !strings.Contains(string(body), "note.md") {
		t.Fatal("unexpected navigation", err)
	}
	m := Maintenance{Idle: func() bool { return true }, Messages: func(context.Context) ([]api.Item, error) { return nil, nil }}
	m.Sweep(t.Context(), v.Path(), day.AddDate(0, 4, 0))
	for _, name := range paths {
		if data, err := os.ReadFile(filepath.Join(v.Path(), name)); err != nil || string(data) != "private" {
			t.Fatal("changed", name, err)
		}
	}
	if data, err := os.ReadFile(index); err != nil || string(data) != string(body) {
		t.Fatal("index changed")
	}
	if data, err := os.ReadFile(staged); err != nil || string(data) != "private" {
		t.Fatal("undelivered copy lost")
	}
}

func TestNotebookRefusesRedirectedDelivery(t *testing.T) {
	for _, part := range []string{"Notebook/artifacts", "Notebook/cards", "notebook-deliveries"} {
		t.Run(part, func(t *testing.T) {
			root := t.TempDir()
			v, err := OpenVault(filepath.Join(root, DirectoryName))
			if err != nil {
				t.Fatal(err)
			}
			defer v.Close()
			outside := t.TempDir()
			if err := os.Symlink(outside, filepath.Join(root, part)); err != nil {
				t.Skip(err)
			}
			src := filepath.Join(root, "source")
			if err := os.WriteFile(src, []byte("data"), 0600); err != nil {
				t.Fatal(err)
			}
			file := api.TaskFileCopy{ID: "worker", Name: "file.txt", SHA256: contentDigest([]byte("data")), Path: src, Bytes: 4}
			if strings.HasSuffix(part, "cards") {
				file.Name = "file.a2ui"
			}
			if _, err := v.StageWorkerFile("stage", file, time.Now()); err == nil {
				t.Fatal("accepted redirected output")
			}
			if files, err := os.ReadDir(outside); err != nil || len(files) != 0 {
				t.Fatal("wrote outside")
			}
		})
	}
}

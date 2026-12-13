package codex

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/chatfile"
)

func TestChatA2uiSourceFitsRetainedInlineImage(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "media-*.a2ui")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	source := "root = Image(\"data:image/png;base64," + strings.Repeat("A", 20<<10) + "\")"
	if _, err := f.WriteString(source); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	data, err := chatfile.ReadA2UI(f)
	if err != nil || string(data) != source {
		t.Fatalf("source bytes = %d, err = %v", len(data), err)
	}
}

func TestChatA2uiRetainsTheCheckedVersion(t *testing.T) {
	root := t.TempDir()
	notebook := filepath.Join(root, "Notebook")
	if err := os.Mkdir(notebook, 0700); err != nil {
		t.Fatal(err)
	}
	draft := filepath.Join(notebook, "Calculator.a2ui")
	checked, revised := []byte("root = Text(\"first\")\n"), []byte("root = Text(\"second\")\n")
	write := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(draft, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(checked)
	opts := SessionOptions{Directory: notebook, StateFile: filepath.Join(root, "codex", "binding.json")}
	session := NewSession(opts)
	project := func(s *Session, id, destination string) api.ChatLink {
		t.Helper()
		item := api.Item{ID: id, Text: "Before\n\n[Calculator](" + destination + ")\n\nAfter"}
		s.projectChatLinks(&item, false)
		if len(item.Links) != 1 || !item.Links[0].File.A2UI || item.ChatText != "Before\n\n[Calculator]("+destination+")\n\nAfter" {
			t.Fatalf("missing inline projection: %+v", item)
		}
		return item.Links[0]
	}
	destination := "Calculator.a2ui#sha256=" + chatfile.Digest(checked)
	original := project(session, "reply-one", destination)
	if original.File.ID == "" || original.File.Name != "Calculator.a2ui" {
		t.Fatalf("missing verified file handle: %+v", original)
	}
	write(revised)
	reopened := NewSession(opts)
	duplicate := project(reopened, "reply-one", destination)
	if duplicate != original {
		t.Fatalf("replay changed the handle: %+v", duplicate)
	}
	if mismatch := project(reopened, "reply-two", destination); mismatch.File.ID != "" {
		t.Fatalf("a modified draft acquired the old version: %+v", mismatch)
	}
	updated := project(reopened, "reply-two", "Calculator.a2ui#sha256="+chatfile.Digest(revised))
	if updated.File.ID == "" || updated.File.ID == original.File.ID {
		t.Fatalf("second delivery did not get its own handle: %+v", updated)
	}
	if err := os.Remove(draft); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string][]byte{original.File.ID: checked, updated.File.ID: revised} {
		path, err := reopened.Artifact(id)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != string(want) || !strings.HasSuffix(path, "Calculator.a2ui") {
			t.Fatalf("retained copy = %q, %v", got, err)
		}
	}
	if _, err := reopened.Artifact(chatfile.A2UIPrefix + "forged"); err == nil {
		t.Fatal("unissued reference resolved")
	}
}

func TestChatA2uiRecoveryDoesNotBindCurrentDraft(t *testing.T) {
	root := t.TempDir()
	s := NewSession(SessionOptions{Directory: root, StateFile: filepath.Join(root, "state", "binding.json")})
	t.Cleanup(s.cancelLife)
	if err := os.WriteFile(filepath.Join(root, "draft.a2ui"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	s.applyTurn("thread", nativeTurn{ID: "old", Status: "completed", Items: []nativeItem{{ID: "reply", Type: "agentMessage", Text: "[form](draft.a2ui)"}}}, true)
	links := s.Snapshot().Items[0].Links
	if len(links) != 1 || links[0].File.ID != "" {
		t.Fatal("old reply adopted a newer unpinned draft")
	}
}

func TestChatA2uiRejectsRelaxedSnapshotPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix modes")
	}
	root := t.TempDir()
	s := NewSession(SessionOptions{Directory: root, StateFile: filepath.Join(root, "state", "binding.json")})
	t.Cleanup(s.cancelLife)
	if err := os.WriteFile(filepath.Join(root, "draft.a2ui"), []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	item := api.Item{ID: "live", Text: "[form](draft.a2ui)"}
	s.projectChatLinks(&item, false)
	id := item.Links[0].File.ID
	path, err := s.Artifact(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{path, filepath.Dir(path), filepath.Dir(filepath.Dir(path))} {
		info, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(target, info.Mode().Perm()|0044); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Artifact(id); err == nil {
			t.Error("non-private snapshot remained accessible", filepath.Base(target))
		}
		if err := os.Chmod(target, info.Mode().Perm()); err != nil {
			t.Fatal(err)
		}
	}
}

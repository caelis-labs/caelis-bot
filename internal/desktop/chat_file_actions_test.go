package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestLocalChatActionsUseCitedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "高清 成片.mp4")
	data := []byte{0, 1, 2, 255}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	s := &Service{}
	s.localChat.files = make(map[string]localChatFile)
	item := api.Item{Kind: "assistant", Status: "completed", Text: markdownFile("高清成片", path)}
	projectLocalChatFiles(&item, s.localChat.files)
	if len(item.Links) != 1 {
		t.Fatal("missing file link")
	}
	id := item.Links[0].File.ID
	original := s.localChat.files[id].path
	var copied, revealed string
	s.copyText = func(value string) bool { copied = value; return true }
	s.revealMediaFile = func(value string) error { revealed = value; return nil }
	if err := s.CopyLocalChatFilePath(id); err != nil || copied != original || copied == "" {
		t.Fatal(copied, err)
	}
	if err := s.RevealLocalChatFile(id); err != nil || revealed != original {
		t.Fatal(revealed, err)
	}
	target := filepath.Join(dir, "copy.mp4")
	replaceSource := func() {
		if err := os.Rename(path, path+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s.saveArtifactPath = func(name string) (string, error) {
		if name != filepath.Base(path) {
			t.Fatal(name)
		}
		// Windows locks the source against renames while the picker is open.
		if runtime.GOOS != "windows" {
			replaceSource()
		}
		return target, nil
	}
	if err := s.SaveLocalChatFileAs(id); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); err != nil || !bytes.Equal(data, got) {
		t.Fatal(got, err)
	}
	if runtime.GOOS == "windows" {
		replaceSource()
	}
	for _, invalid := range []string{path, id} {
		if s.RevealLocalChatFile(invalid) == nil || s.CopyLocalChatFilePath(invalid) == nil || s.SaveLocalChatFileAs(invalid) == nil {
			t.Fatal("accepted raw path or replaced file")
		}
	}
}

func TestSaveChatImageUsesOriginalBytesAndName(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "out.png")
	path := filepath.Join(dir, "0")
	writeLocalChatTestPNG(t, path, 360)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var copied string
	s := &Service{
		originalMediaImage: func(id string) (api.InputFile, []byte, error) {
			if id != "second" {
				t.Fatal(id)
			}
			return api.InputFile{Name: "相片.png", Path: path}, data, nil
		},
		copyText: func(p string) bool { copied = p; return true },
		saveArtifactPath: func(name string) (string, error) {
			if name != "相片.png" {
				t.Fatal(name)
			}
			return target, nil
		},
	}
	if err := s.CopyChatImagePath("second"); err != nil || copied != path {
		t.Fatal(copied, err)
	}
	if err := s.SaveChatImageAs("second"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); err != nil || !bytes.Equal(data, got) {
		t.Fatal("saved image differs from original", err)
	}
}

func TestSaveScreenImageUsesCaptureAndAllowsCancel(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "saved.jpg")
	data := []byte{0xff, 0xd8, 0xff, 0xe0}
	s := &Service{
		originalScreenImage: func(id string) (api.InputFile, []byte, error) {
			if id != "capture-1" {
				return api.InputFile{}, nil, os.ErrNotExist
			}
			return api.InputFile{Name: "screenshot.jpg", Path: filepath.Join(dir, "1")}, data, nil
		},
	}
	var selection string
	s.saveArtifactPath = func(name string) (string, error) {
		if name != "screenshot.jpg" {
			t.Fatal(name)
		}
		return selection, nil
	}
	if err := s.SaveScreenImageAs("capture-1"); err != nil {
		t.Fatal(err)
	}
	selection = target
	if s.SaveScreenImageAs("missing") == nil {
		t.Fatal("saved missing capture")
	}
	if err := s.SaveScreenImageAs("capture-1"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); err != nil || !bytes.Equal(data, got) {
		t.Fatal(got, err)
	}
}

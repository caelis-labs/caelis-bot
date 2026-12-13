package caelis

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/testutil"
)

const historicalDownloadID = "resource:past:r"

type historicalDownloadTransport struct{}

func (historicalDownloadTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodGet || r.URL.Path != "/api/control/v1/sessions/past/resources/r/content" {
		return nil, errors.New("unexpected resource request")
	}
	w := httptest.NewRecorder()
	writeFixture(w, wire.SessionResourceContent{Data: "eA==", Resource: wire.SessionResource{
		SessionId: "past", Id: "r", Name: "result.txt", Size: 1, Sha256: digest([]byte("x")),
	}})
	return w.Result(), nil
}

func historicalDownloadFixture(t *testing.T) (*Session, string, string) {
	t.Helper()
	base := t.TempDir()
	if err := localstate.ProtectDirectory(base); err != nil {
		t.Fatal(err)
	}
	s := &Session{path: filepath.Join(base, "application.json"), client: &client{
		origin: "http://127.0.0.1", http: &http.Client{Transport: historicalDownloadTransport{}},
	}}
	s.state.Session.SessionId = "current"
	s.state.PastSessions = []string{"past"}
	item := api.Item{Artifacts: []api.Artifact{{ID: historicalDownloadID}}}
	s.state.Views = map[string]*view{"past": {Items: []api.Item{item}}}
	dir := filepath.Join(base, "downloads")
	return s, dir, filepath.Join(dir, digest([]byte(historicalDownloadID))[:16]+"-result.txt")
}

func TestWindowsHistoricalArtifactDownload(t *testing.T) {
	for _, name := range []string{"fresh", "legacy"} {
		t.Run(name, func(t *testing.T) {
			s, dir, target := historicalDownloadFixture(t)
			if name == "legacy" {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(target, []byte("stale"), 0600); err != nil {
					t.Fatal(err)
				}
				if localstate.IsPrivateDirectory(dir) || localstate.IsPrivate(target) {
					t.Fatal("expected unprotected inherited ACLs")
				}
			}
			path, err := s.Artifact(historicalDownloadID)
			if err != nil || path != target {
				t.Fatal("download failed or changed path", path, err)
			}
			if !localstate.IsPrivateDirectory(dir) || !localstate.IsPrivate(path) {
				t.Fatal("download directory or file lacks a protected private ACL")
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "x" {
				t.Fatal("downloaded bytes differ from the verified resource", err)
			}
		})
	}
}

func TestWindowsHistoricalArtifactDownloadFailures(t *testing.T) {
	t.Run("junction", func(t *testing.T) {
		s, dir, _ := historicalDownloadFixture(t)
		other := t.TempDir()
		if err := testutil.Redirect(other, dir); err != nil {
			t.Fatal(err)
		}
		if path, err := s.Artifact(historicalDownloadID); err == nil || path != "" {
			t.Fatal("accepted redirected downloads directory")
		}
		if entries, err := os.ReadDir(other); err != nil || len(entries) != 0 || localstate.IsPrivateDirectory(other) {
			t.Fatal("changed junction target", err)
		}
	})
	t.Run("non-directory", func(t *testing.T) {
		s, dir, _ := historicalDownloadFixture(t)
		if err := os.WriteFile(dir, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
		if path, err := s.Artifact(historicalDownloadID); err == nil || path != "" {
			t.Fatal("accepted a file as downloads directory")
		}
		if data, err := os.ReadFile(dir); err != nil || string(data) != "keep" {
			t.Fatal("changed conflicting file", err)
		}
	})
	t.Run("failed replacement", func(t *testing.T) {
		s, dir, target := historicalDownloadFixture(t)
		if err := os.MkdirAll(target, 0700); err != nil {
			t.Fatal(err)
		}
		if path, err := s.Artifact(historicalDownloadID); err == nil || path != "" {
			t.Fatal("returned a path after failed replacement")
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(target) || !entries[0].IsDir() {
			t.Fatal("changed conflicting directory or left a temporary file", err)
		}
	})
}

func TestWindowsCardReuseRequiresProtectedFile(t *testing.T) {
	s, _, _ := historicalDownloadFixture(t)
	root := t.TempDir()
	s.tools = &api.ToolConnection{NotebookDirectory: root}
	data := []byte(`root = Text("original")`)
	if err := os.WriteFile(filepath.Join(root, "card.a2ui"), data, 0600); err != nil {
		t.Fatal(err)
	}
	items := []api.Item{{ID: "original", Kind: "assistant", Status: "completed", Text: "[form](card.a2ui)"}}
	s.projectResidentFiles("current", items, false)
	id := items[0].Links[0].File.ID
	path, err := s.Artifact(id)
	if err != nil || !localstate.IsPrivate(path) {
		t.Fatal("missing private card", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if localstate.IsPrivate(path) {
		t.Fatal("expected inherited, unprotected ACL")
	}
	if _, err := s.Artifact(id); err == nil {
		t.Fatal("reused card with unprotected ACL")
	}
}

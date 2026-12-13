package websurface

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/desktop"
)

type webArtifactFixture struct {
	testEngine
	path string
}

func (f *webArtifactFixture) Artifact(id string) (string, error) {
	if id != "owned-file" {
		return "", errors.New("unowned")
	}
	return f.path, nil
}

// Exercise the actual route table on Windows too. The authenticated HTTP
// fixture below uses the Unix-only headless service.
func TestWebCardRoutesExcludeDesktopFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "card.a2ui")
	data := []byte(`root = Text("owned")`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	b := backend.NewService(&webArtifactFixture{path: path}, nil, nil, nil, nil)
	s := &Server{services: Services{Backend: b, Surface: &desktop.Service{}}, mux: http.NewServeMux()}
	s.registerActions()
	for _, route := range []string{"/api/v1/files/preview-local-chat-a2ui", "/api/v1/conversation/local-chat-snapshot", "/api/v1/files/preview-artifact"} {
		_, pattern := s.mux.Handler(httptest.NewRequest("POST", route, nil))
		if (pattern != "") != (route == "/api/v1/files/preview-artifact") {
			t.Fatal("unexpected Web preview route", route)
		}
	}
	for _, id := range []string{"owned-file", "local-chat-file:synthetic", path, "chat-a2ui-forged"} {
		r := httptest.NewRequest("GET", "/", nil)
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		s.artifact(w, r)
		if id == "owned-file" {
			if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), data) {
				t.Fatal("owned card unavailable", w.Code)
			}
		} else if w.Code != 404 || bytes.Contains(w.Body.Bytes(), data) {
			t.Fatal("Web exposed unowned content", w.Code)
		}
	}
}

func TestWebFilePreviewIsAuthenticatedAndNeverInlinesActiveContent(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		data       []byte
		inline     bool
	}{
		{"card.a2ui", "application/octet-stream", []byte(`root = Text("owned")`), false},
		{"image.png", "image/png", []byte("\x89PNG\r\n\x1a\nfixture"), true},
		{"report.pdf", "application/pdf", []byte("%PDF-1.4\nfixture"), true},
		{"page.html", "application/octet-stream", []byte("<!doctype html><script>alert('fixture')</script>"), false},
		{"image.svg", "application/octet-stream", []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"><script/></svg>"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tc.name)
			if err := os.WriteFile(path, tc.data, 0600); err != nil {
				t.Fatal(err)
			}
			s := testServer(t, &webArtifactFixture{path: path})
			c := pairClient(t, s)
			get := func(paired bool) *httptest.ResponseRecorder {
				r := httptest.NewRequest("GET", testOrigin+"/api/v1/artifacts/owned-file?preview=1", nil)
				if paired {
					r.AddCookie(c.cookie)
				}
				w := httptest.NewRecorder()
				s.ServeHTTP(w, r)
				return w
			}
			if w := get(false); w.Code == 200 {
				t.Fatal("unauthenticated file preview")
			}
			w := get(true)
			if w.Code != 200 || w.Header().Get("Content-Type") != tc.kind || !bytes.Equal(w.Body.Bytes(), tc.data) {
				t.Fatal("preview lost checked bytes or type", w.Code, w.Header())
			}
			if strings.HasPrefix(w.Header().Get("Content-Disposition"), "inline") != tc.inline || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
				t.Fatal("active content was inlined", w.Header())
			}
		})
	}
}

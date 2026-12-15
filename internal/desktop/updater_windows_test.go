package desktop

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/updates"
	"github.com/caelis-labs/caelis-bot/internal/windowsupdate"
)

type updateTransport func(*http.Request) (*http.Response, error)

func (f updateTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWindowsUpdateLargeStableFeed(t *testing.T) {
	original := updates.Version
	updates.Version = "0.35.0"
	t.Cleanup(func() { updates.Version = original })
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	const payload = "inert fixture bytes"
	m := windowsupdate.Manifest{Schema: 1, Version: "0.35.1", Tag: "v0.35.1", Channel: "stable",
		Platform: "windows-amd64", Source: strings.Repeat("a", 40), Qualified: true}
	for format, suffix := range map[string]string{"nsis": "-Setup.exe", "zip": ".zip"} {
		m.Artifacts = append(m.Artifacts, windowsupdate.Artifact{Format: format, File: "Caelis-Bot-0.35.1-windows-amd64-stable" + suffix,
			SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(payload))), Length: int64(len(payload))})
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	base := windowsupdate.DownloadURL(m, "")
	files := map[string]string{
		"windows-update.json":                              string(data),
		"windows-update.json.sig":                          base64.StdEncoding.EncodeToString(ed25519.Sign(key, data)),
		"Caelis-Bot-0.35.1-windows-amd64-stable-Setup.exe": payload,
	}
	var assets []map[string]string
	for name := range files {
		assets = append(assets, map[string]string{"name": name, "browser_download_url": base + name})
	}
	release, err := json.Marshal(map[string]any{"tag_name": m.Tag, "assets": assets})
	if err != nil {
		t.Fatal(err)
	}
	old := `{"tag_name":"v0.1.0","body":"` + strings.Repeat("x", 48<<10) + `"}`
	first := "[" + strings.Repeat(old+",", 24) + old + "]"
	second := "[" + strings.Repeat(old+",", 24) + string(release) + "]"
	for _, manual := range []bool{false, true} {
		t.Run(fmt.Sprintf("manual=%t", manual), func(t *testing.T) {
			var starts, reads, downloads atomic.Int32
			next := windowsupdate.Releases + "&page=2"
			transport := updateTransport(func(r *http.Request) (*http.Response, error) {
				res := &http.Response{StatusCode: 200, Header: make(http.Header)}
				var body string
				switch url := r.URL.String(); url {
				case windowsupdate.Releases:
					starts.Add(1)
					body = first
					res.Header.Set("Link", "<"+next+`>; rel="next"`)
				case next:
					n := reads.Add(1)
					if n == 1 || (manual && n == 2) {
						res.StatusCode = 503
					} else {
						body = second
					}
				default:
					var ok bool
					body, ok = files[strings.TrimPrefix(url, base)]
					if !ok || !strings.HasPrefix(url, base) {
						return nil, errors.New("unexpected request")
					}
					if body == payload {
						downloads.Add(1)
					}
				}
				res.Body = io.NopCloser(strings.NewReader(body))
				return res, nil
			})
			s := &Service{}
			ready := make(chan struct{}, 1)
			u := &windowsUpdater{service: s, root: t.TempDir(), context: t.Context(), channel: "stable", format: "nsis",
				state:  UpdatePreferences{Available: true, Automatic: true, Format: "nsis"},
				client: &windowsupdate.Client{HTTP: &http.Client{Transport: transport}, Feed: windowsupdate.Releases, PublicKey: pub},
				notify: func() { ready <- struct{}{} }}
			u.bind()
			u.check(false)
			if manual {
				p := s.UpdatePreferences()
				if p.State != "failed" || p.Waiting || p.Message != s.text("native.windowsUpdateCheckFailed", nil) || reads.Load() != 2 || downloads.Load() != 0 {
					t.Fatal("expected retryable failure", p)
				}
				if s.CheckUpdates(t.Context()).State != "native" {
					t.Fatal("manual check bypassed native updater")
				}
			}
			select {
			case <-ready:
			case <-time.After(5 * time.Second):
				t.Fatal("update never ready", s.UpdatePreferences())
			}
			p := s.UpdatePreferences()
			if p.State != "ready" || p.Waiting || p.Latest != m.Version || downloads.Load() != 1 || reads.Load() != starts.Load()+1 {
				t.Fatal("unexpected staging", p, starts.Load(), reads.Load(), downloads.Load())
			}
			if err := windowsupdate.VerifyArchive(u.archive, u.offer.Artifact); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(u.root, "windows-update-pending.json")); !os.IsNotExist(err) {
				t.Fatal("installation started without confirmation")
			}
		})
	}
}

func TestWindowsUpdateRetryRequiresTerminalFailureReceipt(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Updates", "original")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(root, "windows-update-pending.json")
	if err := localstate.Write(pending, map[string]string{"directory": dir}); err != nil {
		t.Fatal(err)
	}
	if retireFailedWindowsUpdate(root) == nil {
		t.Fatal("missing outcome was replayable")
	}
	for _, state := range []string{"waiting", "installing", "installed", "failed"} {
		receipt := filepath.Join(dir, "result.json")
		if err := localstate.Write(receipt, windowsupdate.ApplyResult{State: state, Version: "0.14.0-windows.preview.2"}); err != nil {
			t.Fatal(err)
		}
		err := retireFailedWindowsUpdate(root)
		if (err == nil) != (state == "failed") {
			t.Fatal(state, err)
		}
		if _, err := os.Stat(receipt); err != nil {
			t.Fatal("original receipt was removed", err)
		}
	}
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Fatal("terminal failure did not release pending pointer", err)
	}
}

type updatePreflightFixture struct {
	entered, release chan struct{}
	cancels          atomic.Int32
}

func (f *updatePreflightFixture) PrepareUpdate() error { close(f.entered); <-f.release; return nil }
func (f *updatePreflightFixture) CancelUpdate()        { f.cancels.Add(1) }
func (f *updatePreflightFixture) Close() error {
	panic("failed terminal closure must not stop the application")
}

func TestWindowsUpdateClaimsOnceAndResumesAdmissionAfterTerminalFailure(t *testing.T) {
	core := &updatePreflightFixture{entered: make(chan struct{}), release: make(chan struct{})}
	resumed := make(chan struct{})
	var pauses atomic.Int32
	u := &windowsUpdater{service: &Service{}, core: core, context: context.Background(), state: UpdatePreferences{State: "ready"}, offer: &windowsupdate.Offer{}, pauseTerminals: func() func() { pauses.Add(1); return func() { close(resumed) } }, closeTerminals: func(context.Context) error { return errors.New("original observer not confirmed") }}
	if err := u.install(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-core.entered:
	case <-time.After(time.Second):
		t.Fatal("preflight did not start")
	}
	if u.install() == nil {
		t.Fatal("duplicate update admitted")
	}
	close(core.release)
	select {
	case <-resumed:
	case <-time.After(time.Second):
		t.Fatal("terminal admission stayed paused")
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.state.Waiting || u.state.State != "ready" || core.cancels.Load() != 1 || pauses.Load() != 1 {
		t.Fatal("failed handoff did not restore product admission", u.state)
	}
}

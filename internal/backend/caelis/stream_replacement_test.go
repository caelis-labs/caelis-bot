package caelis

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func TestReconnectRestartsResidentStreamImmediately(t *testing.T) {
	var instance atomic.Value
	instance.Store("setup-instance")
	oldReconnects := make(chan struct{}, 4)
	newReconnects := make(chan struct{}, 4)
	releaseOld := make(chan struct{})
	defer close(releaseOld)
	binding := wire.SessionBinding{
		PrincipalId: "local-owner",
		SessionId:   "original-session",
		Profile:     wire.SessionProfile{Execution: "workspace-write"},
	}
	settings := setupFixture(t, func(w http.ResponseWriter, r *http.Request) {
		cur := instance.Load().(string)
		switch strings.TrimPrefix(r.URL.Path, "/api/control/v1") {
		case "/initialize":
			writeFixture(w, wire.ServerInfo{
				ProtocolVersion: 1, ApiVersion: "v1", EnvelopeVersion: "caelis.control.envelope/v1",
				StoreId: pointer("original-store"), InstanceId: pointer(cur), Capabilities: required,
			})
		case "/sessions/original-session/profile":
			writeFixture(w, binding)
		case "/sessions/original-session/configuration":
			writeFixture(w, wire.SessionConfiguration{
				SessionId: "original-session",
				Revision:  "1",
				Profile:   &wire.SessionProfile{Execution: "workspace-write", Model: "synthetic/model"},
			})
		case "/sessions/original-session/reviewer-state":
			writeFixture(w, wire.SessionReviewerState{
				SessionId:    "original-session",
				ApprovalMode: "manual",
				Status:       "manual",
			})
		case "/sessions/original-session/state":
			writeFixture(w, wire.SessionState{
				ProtocolVersion: 1, ApiVersion: "v1", EnvelopeVersion: "caelis.control.envelope/v1",
				SessionId: "original-session",
			})
		case "/sessions/original-session/reconnect":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, ok := w.(http.Flusher)
			if !ok {
				http.Error(w, "no flusher", 500)
				return
			}
			state := wire.SessionState{
				ProtocolVersion: 1, ApiVersion: "v1", EnvelopeVersion: "caelis.control.envelope/v1",
				SessionId: "original-session",
			}
			raw, _ := json.Marshal(state)
			_, _ = w.Write([]byte("event: caelis.control.bootstrap\ndata: " + string(raw) + "\n\n"))
			flusher.Flush()
			if cur == "setup-instance" {
				select {
				case oldReconnects <- struct{}{}:
				default:
				}
				select {
				case <-releaseOld:
				case <-r.Context().Done():
				}
			} else {
				select {
				case newReconnects <- struct{}{}:
				default:
				}
				<-r.Context().Done()
			}
		default:
			t.Logf("unexpected route: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	dir := filepath.Join(t.TempDir(), "bot")
	s := New(Options{Directory: dir, Settings: settings, RequireApproval: true})
	defer s.Close(context.Background())
	if err := s.ConfigureBotTools(&api.ToolConnection{}); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.state.StoreID = "original-store"
	s.state.PrincipalID = "local-owner"
	s.state.StoreDirectory = settings.CaelisStore
	s.state.InstanceID = "setup-instance"
	s.state.Session = binding
	if err := s.saveLocked(); err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	s.mu.Unlock()

	if err := s.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-oldReconnects:
	case <-time.After(time.Second):
		t.Fatal("initial Connect did not open resident stream promptly")
	}

	// Simulate a Host replacement without restarting pollLoop. Reconnect must
	// immediately open the replacement Host's stream without waiting for the
	// 2-second poll timer.
	instance.Store("new-instance")
	d, _, err := Discover(settings)
	if err != nil {
		t.Fatal(err)
	}
	d.InstanceID = "new-instance"
	updated, _ := json.Marshal(d)
	if err := os.WriteFile(filepath.Join(settings.CaelisStore, "runtime/service/discovery.json"), updated, 0600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := s.Reconnect(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-newReconnects:
		if elapsed := time.Since(start); elapsed >= time.Second {
			t.Fatalf("Reconnect waited %s for resident stream", elapsed)
		}
	case <-time.After(time.Second):
		t.Fatal("Reconnect did not restart resident stream promptly")
	}
}

func TestIdleStreamFailureWakesOriginalOwnerForReplacement(t *testing.T) {
	settings := setupFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("observer replayed a mutation")
		}
		http.Error(w, "old listener draining", http.StatusServiceUnavailable)
	})
	d, token, err := Discover(settings)
	if err != nil {
		t.Fatal(err)
	}
	c, err := newClient(d.Endpoint, token)
	if err != nil {
		t.Fatal(err)
	}
	s := New(Options{Directory: t.TempDir(), Settings: settings})
	s.ctx, s.cancel = context.WithCancel(t.Context())
	defer s.Close(context.Background())
	s.connected = true
	s.client = c
	s.state.InstanceID = "old-instance"
	s.state.Session = wire.SessionBinding{SessionId: "original-session"}
	s.mu.Lock()
	s.ensureStreamLocked("original-session")
	s.mu.Unlock()
	select {
	case <-s.wake:
	case <-time.After(3 * time.Second):
		t.Fatal("idle observer did not wake recovery")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.connected || !s.needsRefreshLocked() || s.state.InstanceID != "old-instance" || s.state.Session.SessionId != "original-session" {
		t.Fatal("observer accepted new authority instead of handing off authenticated recovery")
	}
}

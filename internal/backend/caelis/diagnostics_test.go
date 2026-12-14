package caelis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

func TestNonblockingRuntimeErrorsAreLoggedWithoutChatNotices(t *testing.T) {
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(event string, v any) {
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		}
		send("caelis.control.bootstrap", wire.SessionState{SessionId: "main", ProtocolVersion: 1, ApiVersion: "v1", EnvelopeVersion: "caelis.control.envelope/v1"})
		send("caelis.control.delivery", wire.SessionFeedDelivery{Kind: "append_page", Source: "exact", NextCursor: pointer("next"), Events: []wire.Envelope{
			{Kind: "caelis/error", Scope: pointer("tool"), SessionId: pointer("main"), TurnId: pointer("turn"), EventId: pointer("error-id"), Error: pointer("No such file or directory PRIVATE_SENTINEL")},
			{Kind: "caelis/lifecycle", Lifecycle: &wire.LifecycleEvent{State: "completed"}},
		}})
	})
	dir := t.TempDir()
	s.diagnostics = diagnosticlog.New(dir)
	if err := s.watch(t.Context(), s.client, "main", "instance"); err != io.EOF {
		t.Fatalf("watch error = %v, want EOF", err)
	}
	v := s.Snapshot()
	if v.Message != "" || v.Phase != "completed" || !v.CanSend {
		t.Fatalf("component error became a user failure: %+v", v)
	}
	b, err := os.ReadFile(filepath.Join(dir, "error.jsonl"))
	if err != nil || strings.Contains(string(b), "PRIVATE_SENTINEL") || !strings.Contains(string(b), "error-id") || !strings.Contains(string(b), "executable or file not found") {
		t.Fatal("missing or unsafe runtime diagnostics")
	}
}

func TestObservationCheckpointDiagnostics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		opts := Options{Directory: filepath.Join(dir, "PRIVATE_BINDING"), Diagnostics: diagnosticlog.New(dir)}
		s := New(opts)
		s.state.Session.SessionId = "PRIVATE_SESSION"
		if err := s.saveLocked(); err != nil {
			t.Fatal(err)
		}
		entered, release := make(chan struct{}), make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- localstate.Write(s.path, localstate.PrepareWrite(func() (any, error) {
				close(entered)
				<-release
				return nil, context.Canceled
			}))
		}()
		<-entered
		err := s.publishProjectionLocked(wire.SessionFeedDelivery{Kind: "sync"}, time.Now())
		reopened := New(opts)
		close(release)
		if !errors.Is(<-done, context.Canceled) || !errors.Is(err, context.DeadlineExceeded) ||
			!errors.Is(reopened.loadErr, context.DeadlineExceeded) || !s.projectionPublishedAt.IsZero() {
			t.Fatal("expected independent publication and readback waits", err, reopened.loadErr)
		}
		s.componentError("session_observation", s.state.Session.SessionId, err)
		reopened.fail(reopened.loadErr)
		if err := reopened.reloadOriginal(); err != nil || reopened.state.Session.SessionId != s.state.Session.SessionId {
			t.Fatal("original binding lost", err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "error.jsonl"))
		if err != nil || strings.Contains(string(raw), "PRIVATE_") || strings.Contains(string(raw), dir) {
			t.Error("missing or unsafe storage diagnostic")
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		for _, want := range []struct{ code, phase string }{{"component_recovering", "queue"}, {"connection_unconfirmed", "readback_queue"}} {
			var rec diagnosticlog.Record
			if dec.Decode(&rec) != nil || rec.Code != want.code || rec.Phase != want.phase || rec.ProcessingMS != 2000 || !strings.Contains(rec.Reason, "kind=deadline") {
				t.Errorf("%s lost storage stage: phase=%q processing_ms=%d", want.code, rec.Phase, rec.ProcessingMS)
			}
		}
	})
}

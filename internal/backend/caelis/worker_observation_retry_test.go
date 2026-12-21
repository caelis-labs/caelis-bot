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
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

func TestWorkerObservationRetriesOnlySameOwnerProjection(t *testing.T) {
	for _, change := range []string{"once", "continuous", "binding", "receipt", "generation", "cancelled", "cancelled_response"} {
		t.Run(change, func(t *testing.T) {
			var gets atomic.Int32
			var s *Session
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s = fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/api/control/v1/sessions/work/state" {
					t.Errorf("unexpected effect or owner: %s %s", r.Method, r.URL.Path)
					return
				}
				n := gets.Add(1)
				s.mu.Lock()
				current := s.state.Workers["task"]
				switch change {
				case "once":
					if n == 1 {
						s.state.Views["work"].Observed++
					}
				case "continuous":
					s.state.Views["work"].Observed++
				case "binding":
					current.Binding.PrincipalId = "replacement"
				case "receipt":
					current.PromptID = "replacement"
				case "generation":
					s.generation++
				case "cancelled":
					cancel()
				}
				s.state.Workers["task"] = current
				s.mu.Unlock()
				writeFixture(w, wire.SessionState{SessionId: "work", Run: wire.RunState{Status: pointer("completed"), Active: pointer(false), TurnId: pointer("turn")}})
			})
			if change == "cancelled_response" {
				s.client.http.Transport = workerCancelledResponseTransport{next: s.client.http.Transport, cancel: cancel}
			}
			s.state.Workers["task"] = worker{Binding: wire.SessionBinding{SessionId: "work", PrincipalId: "owner"}, Task: api.Task{ID: "task", Status: "completed", Outcome: "accepted"}, PromptID: "original", Activity: "idle"}
			s.state.Views["work"] = &view{State: wire.SessionState{SessionId: "work", Run: wire.RunState{Status: pointer("completed"), Active: pointer(false), TurnId: pointer("turn")}}}
			got, err := s.ObserveWork(ctx, "task")
			wantReads := int32(1)
			if change == "once" || change == "continuous" {
				wantReads = 2
			}
			if gets.Load() != wantReads {
				t.Fatalf("unbounded retry or changed owner read: %d", gets.Load())
			}
			if change == "once" {
				if err != nil || got.State.Activity != "idle" || api.TaskFinishToken(got.State) == "" {
					t.Fatal("same-owner read did not recover", got, err)
				}
			} else {
				if err == nil || api.TaskFinishToken(got.State) != "" || s.state.Workers["task"].Activity != "" {
					t.Fatal("failed observation issued finish proof", got, err)
				}
				if errors.Is(err, api.ErrWorkObservationChanged) != (change == "continuous") {
					t.Fatal("projection movement confused with owner failure", err)
				}
			}
		})
	}
}

// A completed response can race cancellation and still decode successfully.
// Make that ordering deterministic instead of depending on net/http scheduling.
type workerCancelledResponseTransport struct {
	next   http.RoundTripper
	cancel context.CancelFunc
}

func (tr workerCancelledResponseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	response, err := tr.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		return nil, err
	}
	tr.cancel()
	response.Body = io.NopCloser(bytes.NewReader(body))
	return response, nil
}

// Cancellation after a fully decoded response must still precede publication
// of an idle/finish proof. Closing the successful body fixes that ordering.
type cancelReadBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelReadBody) Close() error { b.cancel(); return b.ReadCloser.Close() }

type cancelReadTransport struct {
	http.RoundTripper
	cancel context.CancelFunc
}

func (tr cancelReadTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	response, err := tr.RoundTripper.RoundTrip(r)
	if err == nil {
		response.Body = cancelReadBody{ReadCloser: response.Body, cancel: tr.cancel}
	}
	return response, err
}
func TestCancelledSuccessfulWorkerReadCannotPublishFinishProof(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var gets atomic.Int32
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/control/v1/sessions/work/state" {
			t.Errorf("unexpected owner/effect: %s %s", r.Method, r.URL.Path)
			return
		}
		gets.Add(1)
		writeFixture(w, wire.SessionState{SessionId: "work", Run: wire.RunState{Status: pointer("completed"), Active: pointer(false), TurnId: pointer("turn")}})
	})
	s.client.http.Transport = cancelReadTransport{RoundTripper: s.client.http.Transport, cancel: cancel}
	s.state.Workers["task"] = worker{Binding: wire.SessionBinding{SessionId: "work", PrincipalId: "owner"}, Task: api.Task{ID: "task", Status: "completed", Outcome: "accepted"}, PromptID: "original", Activity: "idle"}
	s.state.Views["work"] = &view{State: wire.SessionState{SessionId: "work", Run: wire.RunState{Status: pointer("completed"), Active: pointer(false), TurnId: pointer("turn")}}}
	got, err := s.ObserveWork(ctx, "task")
	if !errors.Is(err, context.Canceled) || api.TaskFinishToken(got.State) != "" || s.state.Workers["task"].Activity != "" || gets.Load() != 1 {
		t.Fatal("cancelled successful read published idle/finish proof", got, err, gets.Load())
	}
}

func TestEmptyWorkerRefreshRechecksOriginalIdleProof(t *testing.T) {
	for _, tc := range []struct {
		name    string
		session string
		active  bool
		idle    bool
	}{
		{name: "same idle owner", session: "work", idle: true},
		{name: "active owner", session: "work", active: true},
		{name: "different owner", session: "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var checks atomic.Int32
			const path = "/api/control/v1/sessions/work"
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == path+"/state":
					writeFixture(w, wire.SessionState{SessionId: "work"})
				case r.Method == http.MethodPost && r.URL.Path == path+"/agents/status":
					checks.Add(1)
					status := wire.AgentStatusSnapshot{SessionId: &tc.session, ControllerKind: pointer("native")}
					if tc.active {
						status.HasActiveTurn = pointer(true)
					}
					writeFixture(w, status)
				default:
					t.Errorf("unexpected owner or request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			})
			s.state.Workers["task"] = worker{
				Binding: wire.SessionBinding{SessionId: "work"}, Native: true, Activity: "idle",
				Task: api.Task{ID: "task", Status: "completed", Outcome: "accepted"}, PromptID: "prompt",
			}
			s.state.Operations["prompt"] = journal{Outcome: "committed", TurnID: "turn"}
			s.state.Views["work"] = &view{ApprovalDirty: true, Turns: map[string]string{"turn": "completed"},
				State: wire.SessionState{Run: wire.RunState{TurnId: pointer("turn"), Status: pointer("completed"), Active: pointer(false)}},
				Items: []api.Item{{Kind: "assistant", TurnKey: "turn", Text: "result", Status: "completed"}}}
			original := api.TaskFinishToken(s.WorkStates()[0])
			if err := s.refreshSelectedWorkers(t.Context(), s.client, observationPlan{"worker:task": true}); err != nil {
				t.Fatal(err)
			}
			state := s.WorkStates()[0]
			got := api.TaskFinishToken(state)
			if original == "" || checks.Load() != 1 || tc.idle && got != original || !tc.idle && got != "" {
				t.Fatalf("original controller checks=%d, activity=%q, same finish proof=%t", checks.Load(), state.Activity, got == original)
			}
		})
	}
}

func TestUnchangedWorkerReadSkipsBindingWriter(t *testing.T) {
	var gets atomic.Int32
	head := nativeWorkHead("turn")
	head.Run.Active, head.Run.Status = pointer(false), pointer("failed")
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/control/v1/sessions/work/state" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		gets.Add(1)
		writeFixture(w, head)
	})
	addServiceWorker(s, "task", "work", head)
	if _, err := s.ReadWork(t.Context(), "task"); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	stop := errors.New("stop synthetic write")
	go func() {
		done <- localstate.Write(s.path, localstate.PrepareWrite(func() (any, error) {
			close(entered)
			<-release
			return nil, stop
		}))
	}()
	<-entered
	got, err := s.ObserveWork(t.Context(), "task")
	close(release)
	if writerErr := <-done; !errors.Is(writerErr, stop) {
		t.Fatal(writerErr)
	}
	if err != nil || gets.Load() != 2 || got.State.Activity != "idle" || got.State.Task.Status != "failed" || got.State.ExecutionKey != "turn" {
		t.Fatalf("unchanged read: GETs=%d status=%s err=%v", gets.Load(), got.State.Task.Status, err)
	}
	// A failed checkpoint must disable the shortcut, including after
	// the owner rolls its projected state back to the previous bytes.
	if err := os.Rename(s.path, s.path+".previous"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.saveLocked(); err == nil {
		t.Fatal("expected failed replacement")
	}
	if _, err := s.ReadWork(t.Context(), "task"); err == nil || s.WorkStates()[0].Activity != "" {
		t.Fatal("failed replacement incorrectly trusted")
	}
	if err := os.Remove(s.path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadWork(t.Context(), "task"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.path); err != nil {
		t.Fatal("binding was not re-published", err)
	}

}

func TestWorkerReadFailureRespectsLiveObservation(t *testing.T) {
	for _, mode := range []string{"failed", "cancelled", "cancelled_response", "wrong_session", "unconfirmed", "poll", "no_new_evidence"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reading, release := make(chan struct{}), make(chan struct{})
			var reads atomic.Int32
			head := nativeWorkHead("turn")
			head.ProtocolVersion, head.ApiVersion, head.EnvelopeVersion = 1, "v1", "caelis.control.envelope/v1"
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /api/control/v1/sessions/work/reconnect":
					w.Header().Set("Content-Type", "text/event-stream")
					data, _ := json.Marshal(head)
					fmt.Fprintf(w, "event: caelis.control.bootstrap\ndata: %s\n\n", data)
				case "GET /api/control/v1/sessions/work/state":
					if reads.Add(1) == 1 {
						close(reading)
					}
					<-release
					switch mode {
					case "cancelled_response":
						writeFixture(w, head)
					case "wrong_session":
						writeFixture(w, wire.SessionState{SessionId: "other"})
					case "unconfirmed":
						writeFixture(w, wire.SessionState{SessionId: "work", Run: wire.RunState{Status: pointer("unknown")}})
					default:
						w.WriteHeader(http.StatusBadRequest)
					}
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			})
			// The same run observed again is still newer evidence.
			addServiceWorker(s, "task", "work", head)
			stream, closeStream := s.client.observationClient()
			defer closeStream()
			if mode == "cancelled_response" {
				s.client.http.Transport = cancelReadTransport{RoundTripper: s.client.http.Transport, cancel: cancel}
			}
			done := make(chan error, 1)
			go func() {
				if mode == "poll" {
					done <- s.refreshWorker(ctx, s.client, "task")
					return
				}
				_, err := s.ReadWork(ctx, "task")
				done <- err
			}()
			select {
			case <-reading:
			case err := <-done:
				t.Fatal("read ended before dispatch", err)
			}
			if mode != "no_new_evidence" {
				if err := s.watch(t.Context(), stream, "work", "instance"); !errors.Is(err, io.EOF) || s.WorkStates()[0].Activity != "active" {
					t.Error("live observation missing", err)
				}
			}
			if mode == "cancelled" {
				cancel()
			}
			close(release)
			if err := <-done; err == nil || reads.Load() != 1 {
				t.Fatal("failed read lost or retried", err, reads.Load())
			}
			got := s.WorkStates()[0]
			if mode == "no_new_evidence" {
				if got.Activity != "" || got.Task.Status != "unknown" {
					t.Fatal("read failed without evidence", got)
				}
			} else if got.Activity != "active" || got.Task.Status != "working" {
				t.Fatal("old read revoked live activity", got.Activity, got.Task.Status)
			}
		})
	}
}

package caelis

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

type badgeRoundTripper func(*http.Request) (*http.Response, error)

func (fn badgeRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestRunningWorkerBadgeDoesNotFlashDuringStateReadAndShowsRealFailures(t *testing.T) {
	root := t.TempDir()
	s := New(Options{Directory: filepath.Join(root, "private")})
	c, err := newClient("http://127.0.0.1:1", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	s.client = c
	s.connected = true
	s.state.PrincipalID = "owner"
	s.state.InstanceID = "instance"
	s.state.Session = wire.SessionBinding{PrincipalId: "owner", SessionId: "main"}
	head := nativeWorkHead("one")
	addServiceWorker(s, "task", "work", head)
	w := s.state.Workers["task"]
	w.Activity = "active"
	w.PromptID = "p"
	s.state.Workers["task"] = w
	j := journal{Path: "/sessions/work/prompt", Outcome: "committed", TurnID: "one"}
	s.state.Operations["p"] = j
	m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "caelis", s, s, s.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	sample := func(label, want string) uint64 {
		t.Helper()
		m.ObserveChatWorkers(nil, nil)
		mp, rev := m.WorkerChatStatuses()
		v := s.WorkStates()[0]
		t.Logf("%s rev=%d status=%s outcome=%s activity=%q badge=%q", label, rev, v.Task.Status, v.Task.Outcome, v.Activity, mp["task"])
		if mp["task"] != want {
			t.Errorf("%s badge=%q want %q", label, mp["task"], want)
		}
		return rev
	}
	data, _ := json.Marshal(head)
	rev0 := sample("before", "working")
	for i := range 3 {
		entered, release := make(chan struct{}), make(chan struct{})
		c.http.Transport = badgeRoundTripper(func(r *http.Request) (*http.Response, error) {
			if r.Method != "GET" || r.URL.Path != "/api/control/v1/sessions/work/state" {
				return nil, fmt.Errorf("unexpected call %s %s", r.Method, r.URL.Path)
			}
			close(entered)
			<-release
			code := 200
			if i == 2 {
				code = 503
			}
			return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(data))}, nil
		})
		done := make(chan error, 1)
		go func() {
			_, err := m.ObserveTask(t.Context(), "task")
			done <- err
		}()
		select {
		case <-entered:
		case err := <-done:
			t.Fatal("early return", err)
		}
		if i < 2 {
			if rev := sample("in-flight", "working"); rev != rev0 {
				t.Errorf("in-flight read bumped badge revision from %d to %d", rev0, rev)
			}
		}
		close(release)
		err := <-done
		if (i == 2) != (err != nil) {
			t.Fatalf("attempt %d unexpected err=%v", i, err)
		}
		if i == 2 {
			sample("503", "")
		} else if rev := sample("200", "working"); rev != rev0 {
			t.Errorf("steady 200 bumped badge revision from %d to %d", rev0, rev)
		}
	}
	s.mu.Lock()
	s.observeWorkerActivityLocked("work", head)
	s.mu.Unlock()
	sample("restored", "working")
	s.mu.Lock()
	s.observeWorkerActivityLocked("work", wire.SessionState{})
	s.mu.Unlock()
	sample("stream-loss", "")
	s.mu.Lock()
	s.observeWorkerActivityLocked("work", head)
	s.mu.Unlock()
	sample("restored-again", "working")
	s.mu.Lock()
	j.Outcome = "unknown"
	s.state.Operations["p"] = j
	s.mu.Unlock()
	sample("unknown-receipt", "")
}

func TestWorkerReadGuardsIdleProofOutOfOrderAndSaveFailure(t *testing.T) {
	for _, mode := range []string{"idle-cancel", "newer-active", "newer-cancelled", "active-cancel", "unknown-receipt-200", "retry-active-to-idle", "save-failure"} {
		t.Run(mode, func(t *testing.T) {
			s := New(Options{Directory: filepath.Join(t.TempDir(), "private")})
			c, err := newClient("http://127.0.0.1:1", "fixture")
			if err != nil {
				t.Fatal(err)
			}
			s.client = c
			s.connected = true
			s.state.PrincipalID = "owner"
			s.state.InstanceID = "instance"
			s.state.Session = wire.SessionBinding{PrincipalId: "owner", SessionId: "main"}
			head := nativeWorkHead("one")
			activity := "active"
			if mode == "idle-cancel" {
				head.Run.Active = pointer(false)
				head.Run.Status = pointer("completed")
				activity = "idle"
			}
			addServiceWorker(s, "task", "work", head)
			w := s.state.Workers["task"]
			w.Activity = activity
			w.PromptID = "p"
			s.state.Workers["task"] = w
			j := journal{Path: "/sessions/work/prompt", Outcome: "committed", TurnID: "one"}
			if mode == "unknown-receipt-200" {
				j.Outcome = "unknown"
			}
			s.state.Operations["p"] = j
			if mode == "idle-cancel" && api.TaskFinishToken(s.WorkStates()[0]) == "" {
				t.Fatal("missing initial idle finish proof")
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			c.http.Transport = badgeRoundTripper(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != "GET" || r.URL.Path != "/api/control/v1/sessions/work/state" {
					t.Fatalf("unexpected call %s %s", r.Method, r.URL.Path)
				}
				v := s.WorkStates()[0]
				if api.TaskFinishToken(v) != "" {
					t.Errorf("call %d exposed in-flight finish token", calls)
				}
				respHead := head
				code := 200
				switch mode {
				case "idle-cancel", "active-cancel":
					cancel()
				case "newer-active", "newer-cancelled":
					s.mu.Lock()
					if mode == "newer-cancelled" {
						respHead.Run.Active = pointer(false)
						respHead.Run.Status = pointer("cancelled")
					}
					s.state.Views["work"].Observed++
					s.state.Views["work"].State = respHead
					s.observeWorkerActivityLocked("work", respHead)
					s.mu.Unlock()
					code = 503
				case "retry-active-to-idle":
					if calls == 1 {
						// Stream moves active -> completed/idle during attempt 1.
						// Attempt 2 must invalidate the new idle proof before its GET.
						doneHead := head
						doneHead.Run.Active = pointer(false)
						doneHead.Run.Status = pointer("completed")
						s.mu.Lock()
						s.state.Views["work"].Observed++
						s.state.Views["work"].State = doneHead
						s.observeWorkerActivityLocked("work", doneHead)
						s.mu.Unlock()
					} else {
						cancel()
					}
				case "save-failure":
					respHead.Run.Active = pointer(false)
					respHead.Run.Status = pointer("completed")
					if err := os.MkdirAll(s.path, 0700); err != nil {
						t.Fatal(err)
					}
				}
				data, _ := json.Marshal(respHead)
				return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(data))}, nil
			})
			_, err = s.ObserveWork(ctx, "task")
			v := s.WorkStates()[0]
			wantCalls := 1
			if mode == "retry-active-to-idle" {
				wantCalls = 2
			}
			if calls != wantCalls || (err == nil) != (mode == "unknown-receipt-200") {
				t.Fatalf("calls=%d want %d err=%v", calls, wantCalls, err)
			}
			switch mode {
			case "idle-cancel", "active-cancel", "retry-active-to-idle", "save-failure":
				if v.Activity != "" || api.TaskFinishToken(v) != "" {
					t.Fatalf("%s left activity=%q finishToken=%q", mode, v.Activity, api.TaskFinishToken(v))
				}
			case "newer-active":
				if v.Activity != "active" || v.Task.Status != "working" {
					t.Fatalf("late 503 erased live observation: %+v", v)
				}
			case "newer-cancelled":
				if v.Activity != "idle" || v.Task.Status != "interrupted" {
					t.Fatalf("late 503 erased terminal observation: %+v", v)
				}
			case "unknown-receipt-200":
				if v.Task.Outcome != "unknown" || v.Task.Status != "unknown" {
					t.Fatalf("unknown receipt masked: %+v", v)
				}
			}
		})
	}
}

func inMemorySession(t *testing.T, h http.HandlerFunc) *Session {
	t.Helper()
	s := New(Options{Directory: filepath.Join(t.TempDir(), "private")})
	c, err := newClient("http://127.0.0.1:1", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport = &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			l, r := net.Pipe()
			go func() {
				defer r.Close()
				req, err := http.ReadRequest(bufio.NewReader(r))
				if err != nil {
					return
				}
				rec := httptest.NewRecorder()
				h(rec, req)
				_ = rec.Result().Write(r)
			}()
			return l, nil
		},
	}
	s.client = c
	s.connected = true
	s.state.PrincipalID = "owner"
	s.state.InstanceID = "instance"
	s.state.Session = wire.SessionBinding{PrincipalId: "owner", SessionId: "main"}
	s.state.Views["main"] = &view{State: wire.SessionState{SessionId: "main"}}
	return s
}

func TestWorkerSteerSurvivesInflightObserveReadAndRejectsEndedTurn(t *testing.T) {
	for _, ended := range []bool{false, true} {
		name := "running"
		if ended {
			name = "ended-during-read"
		}
		t.Run(name, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			var stateReads, steerPosts atomic.Int32
			s := inMemorySession(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /api/control/v1/sessions/work/state":
					n := stateReads.Add(1)
					if n == 1 {
						close(entered)
						<-release
					}
					st := runningWorkerState()
					if ended {
						st.Run.Active = new(false)
						st.Run.Status = new("completed")
					}
					writeFixture(w, st)
				case "POST /api/control/v1/sessions/work/steer":
					steerPosts.Add(1)
					var req wire.SteerRequest
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Error(err)
					}
					writeFixture(w, wire.CommandResult{OperationId: value(req.OperationId), Outcome: "committed", Target: &wire.CommandTarget{TurnId: new("turn")}})
				default:
					t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				}
			})
			s.state.Workers["task"] = worker{Native: true, Binding: wire.SessionBinding{SessionId: "work", PrincipalId: "owner"},
				Task: api.Task{ID: "task", Workspace: canonicalWorkspace(t), Status: "working", Outcome: "accepted"}, PromptID: "start", Activity: "active"}
			s.state.Operations["start"] = journal{Path: "/sessions/work/prompt", Outcome: "committed", TurnID: "turn"}
			s.state.Views["work"] = &view{State: runningWorkerState()}
			service, _ := workerWorkbench(t, s)
			token := s.WorkStates()[0].SteerToken
			if token == "" {
				t.Fatal("missing initial steer token")
			}
			obsDone := make(chan error, 1)
			go func() {
				_, err := service.WorkerTaskObservation(t.Context(), "task")
				obsDone <- err
			}()
			select {
			case <-entered:
			case err := <-obsDone:
				t.Fatalf("observe returned before /state GET: %v", err)
			}
			// While ObserveTask /state GET is in flight, live steer admission must still see the active token.
			if liveToken := s.WorkStates()[0].SteerToken; liveToken != token {
				t.Errorf("in-flight ReadWork cleared SteerToken: got %q want %q", liveToken, token)
			}
			steerDone := make(chan api.Receipt, 1)
			go func() {
				steerDone <- service.SteerWorkerTask(t.Context(), "task", "steer-during-read", "follow up", token)
			}()
			select {
			case receipt := <-steerDone:
				t.Fatalf("steer rejected prematurely during in-flight observe: %+v", receipt)
			case <-time.After(30 * time.Millisecond):
			}
			close(release)
			if err := <-obsDone; err != nil {
				t.Fatalf("observe err=%v", err)
			}
			receipt := <-steerDone
			if ended {
				if receipt.Outcome != "rejected" || steerPosts.Load() != 0 {
					t.Fatalf("ended turn admitted steer: receipt=%+v posts=%d", receipt, steerPosts.Load())
				}
			} else {
				if receipt.Outcome != "accepted" || steerPosts.Load() != 1 {
					t.Fatalf("valid steer failed during in-flight observe: receipt=%+v posts=%d", receipt, steerPosts.Load())
				}
			}
		})
	}
}

func TestSwitchingObservedWorkersKeepsBothRunningBadgesSteadyAndIsolatesFailure(t *testing.T) {
	enteredA, releaseA := make(chan struct{}), make(chan struct{})
	enteredB, releaseB := make(chan struct{}), make(chan struct{})
	var failA atomic.Bool
	s := inMemorySession(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/work-a/state"):
			select {
			case <-enteredA:
			default:
				close(enteredA)
			}
			<-releaseA
			if failA.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			st := nativeWorkHead("turn-a")
			st.SessionId = "work-a"
			writeFixture(w, st)
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/work-b/state"):
			select {
			case <-enteredB:
			default:
				close(enteredB)
			}
			<-releaseB
			st := nativeWorkHead("turn-b")
			st.SessionId = "work-b"
			writeFixture(w, st)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	for _, pair := range [][3]string{{"task-a", "work-a", "turn-a"}, {"task-b", "work-b", "turn-b"}} {
		head := nativeWorkHead(pair[2])
		head.SessionId = pair[1]
		addServiceWorker(s, pair[0], pair[1], head)
		w := s.state.Workers[pair[0]]
		w.Activity = "active"
		w.PromptID = "prompt-" + pair[0]
		s.state.Workers[pair[0]] = w
		s.state.Operations[w.PromptID] = journal{Path: "/sessions/" + pair[1] + "/prompt", Outcome: "committed", TurnID: pair[2]}
	}
	service, m := workerWorkbench(t, s)
	_ = service
	m.ObserveChatWorkers(nil, nil)
	statuses, rev0 := m.WorkerChatStatuses()
	if statuses["task-a"] != "working" || statuses["task-b"] != "working" {
		t.Fatalf("initial badges = %v", statuses)
	}
	doneA, doneB := make(chan error, 1), make(chan error, 1)
	go func() { _, err := m.ObserveTask(t.Context(), "task-a"); doneA <- err }()
	go func() { _, err := m.ObserveTask(t.Context(), "task-b"); doneB <- err }()
	select {
	case <-enteredA:
	case err := <-doneA:
		t.Fatalf("task-a observe returned early: %v", err)
	}
	select {
	case <-enteredB:
	case err := <-doneB:
		t.Fatalf("task-b observe returned early: %v", err)
	}
	m.ObserveChatWorkers(nil, nil)
	if during, rev := m.WorkerChatStatuses(); during["task-a"] != "working" || during["task-b"] != "working" || rev != rev0 {
		t.Fatalf("task switch overlap flashed badges: %v rev=%d want rev=%d", during, rev, rev0)
	}
	failA.Store(true)
	close(releaseA)
	close(releaseB)
	if errA, errB := <-doneA, <-doneB; errA == nil || errB != nil {
		t.Fatalf("errA=%v errB=%v", errA, errB)
	}
	m.ObserveChatWorkers(nil, nil)
	if after, _ := m.WorkerChatStatuses(); after["task-a"] != "" || after["task-b"] != "working" {
		t.Fatalf("failure not isolated to task-a: %v", after)
	}
}

var _ = backend.NewService

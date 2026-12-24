package caelis

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

// Match the local router: only the host-admitted human submission uses the
// execution owner. An ordinary caller still needs its own admission source.
type workbenchRuntime struct{ *reportLoopRuntime }

func (r workbenchRuntime) SendWork(ctx context.Context, in api.TaskMessage) (api.Task, error) {
	if api.IsWorkerUserMessage(ctx, in) {
		return r.WorkerExecutionOwner().SendWork(ctx, in)
	}
	return r.Session.SendWork(ctx, in)
}

func workerWorkbench(t *testing.T, s *Session) (*backend.Service, *tasks.Manager) {
	t.Helper()
	root := t.TempDir()
	m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "caelis",
		workbenchRuntime{&reportLoopRuntime{s}}, s, s.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	service := backend.NewService(s, nil, nil, nil, nil)
	service.ConfigureWorkerTaskView(m)
	return service, m
}

func runningWorkerState() wire.SessionState {
	return wire.SessionState{SessionId: "work", Run: wire.RunState{
		Active: new(true), Status: new("running"), RunId: new("run"), TurnId: new("turn"), HandleId: new("handle"),
	}}
}

func runningWorker(t *testing.T, h http.HandlerFunc) (*Session, *backend.Service, *tasks.Manager) {
	t.Helper()
	s := fixtureSession(t, h)
	s.state.Workers["task"] = worker{Native: true, Binding: wire.SessionBinding{SessionId: "work", PrincipalId: "owner"},
		Task: api.Task{ID: "task", Workspace: canonicalWorkspace(t), Status: "working", Outcome: "accepted"}, PromptID: "start", Activity: "active"}
	s.state.Operations["start"] = journal{Path: "/sessions/work/prompt", Outcome: "committed", TurnID: "turn"}
	s.state.Views["work"] = &view{State: runningWorkerState()}
	service, m := workerWorkbench(t, s)
	return s, service, m
}

func TestWorkerSteerAdmission(t *testing.T) {
	s, service, m := runningWorker(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || !strings.HasSuffix(r.URL.Path, "/work/state") {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			return
		}
		writeFixture(w, runningWorkerState())
	})
	v, err := service.WorkerTaskObservation(t.Context(), "task")
	if err != nil || !v.CanContinue || v.SteerToken == "" || v.SteerToken != s.WorkStates()[0].SteerToken || v.Task.CanPromptWhileActive {
		t.Fatal("inconsistent live steer capability", err)
	}
	in := api.TaskMessage{ID: "task", Prompt: "synthetic input", RequestID: "no-authority", SteerToken: v.SteerToken}
	if got, err := m.SendTask(t.Context(), in); err == nil || got.Outcome != "rejected" {
		t.Fatal("a target granted admission")
	}
	if got := service.ContinueWorkerTask(t.Context(), "task", "unbound-user", "message"); got.Outcome != "rejected" {
		t.Fatal("generic busy prompt admitted")
	}
	path := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(path, []byte("note"), 0600); err != nil {
		t.Fatal(err)
	}
	backend.ConfigureWorkerDrafts(service, func(string, []string) ([]api.InputFile, error) {
		return []api.InputFile{{Name: "note.txt", Path: path}}, nil
	})
	if got := service.SendWorkerAttachments(t.Context(), "task", "with-file", "caption", v.SteerToken, []string{"note"}); got.Outcome != "rejected" || got.Rejection != "worker_attachments_unavailable" {
		t.Fatal("text-only steer dropped the file", got)
	}
	service.ConfigureWorkerQuestions(func(string) []api.QuestionCard { return []api.QuestionCard{{ShortID: "Q1", Binding: "original"}} }, nil)
	blocked, err := service.WorkerTaskObservation(t.Context(), "task")
	if err != nil || blocked.CanContinue || blocked.SteerToken != "" || len(blocked.Questions) != 1 {
		t.Fatal("lost live question", err)
	}
	if got := service.SteerWorkerTask(t.Context(), "task", "with-question", "message", v.SteerToken); got.Outcome != "rejected" {
		t.Fatal("bypassed question")
	}
	service.ConfigureWorkerQuestions(nil, nil)
	service.ConfigureWorkerTaskApprovals(func() []api.Approval {
		return []api.Approval{{TaskID: "task", ID: "review", Status: "sending"}}
	})
	if got := service.SteerWorkerTask(t.Context(), "task", "with-approval", "message", v.SteerToken); got.Outcome != "rejected" {
		t.Fatal("bypassed approval")
	}
	service.ConfigureWorkerTaskApprovals(nil)
	if got := service.SteerWorkerTask(t.Context(), "task", "missing-target", "message", ""); got.Outcome != "rejected" {
		t.Fatal("missing target accepted")
	}
	for _, name := range []string{"missing-handle", "approval", "waiting", "stopping", "stop-unknown", "unsettled", "inactive", "offline", "ended", "other-turn"} {
		t.Run(name, func(t *testing.T) {
			w := s.state.Workers["task"]
			state := runningWorkerState()
			switch name {
			case "missing-handle":
				state.Run.HandleId = nil
			case "approval":
				state.Approval.Active = testApproval()
			case "waiting":
				state.Run.WaitingApproval = new(true)
			case "stopping":
				w.Stopped = true
			case "stop-unknown":
				s.state.Operations["cancel"] = journal{Outcome: "unknown", StopTarget: new(workerTurnTarget(state)), Work: &workIntent{TaskID: "task", Kind: "stop"}}
			case "unsettled":
				s.state.Operations["start"] = journal{Outcome: "unknown"}
			case "inactive":
				w.Activity = ""
			case "offline":
				s.connected = false
			case "ended":
				state.Run.Active = new(false)
				state.Run.Status = new("completed")
				w.Activity = "idle"
			case "other-turn":
				state.Run.TurnId = new("next")
			}
			s.state.Workers["task"] = w
			s.state.Views["work"].State = state
			if token := s.WorkStates()[0].SteerToken; token == v.SteerToken || token != "" && name != "other-turn" {
				t.Fatal("stale or inadmissible steer")
			}
			got := service.SteerWorkerTask(t.Context(), "task", "blocked-"+name, "message", v.SteerToken)
			if got.Outcome != "rejected" || m.WorkerPendingFollowup("task") != "" {
				t.Fatal("stale steer was admitted", got)
			}
			w.Stopped, w.Activity, s.connected = false, "active", true
			s.state.Workers["task"] = w
			s.state.Operations["start"] = journal{Path: "/sessions/work/prompt", Outcome: "committed", TurnID: "turn"}
			delete(s.state.Operations, "cancel")
		})
	}
}

func TestWorkerSteerChecksOriginalOwnerAtDispatch(t *testing.T) {
	for _, name := range []string{"turn", "run", "handle", "ended", "approval", "disconnected", "feed-changed", "owner-changed"} {
		t.Run(name, func(t *testing.T) {
			var s *Session
			var reads atomic.Int32
			var service *backend.Service
			s, service, _ = runningWorker(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || !strings.HasSuffix(r.URL.Path, "/work/state") {
					t.Errorf("steer escaped: %s %s", r.Method, r.URL.Path)
					return
				}
				reads.Add(1)
				state := runningWorkerState()
				switch name {
				case "turn":
					state.Run.TurnId = new("next")
				case "run":
					state.Run.RunId = new("next")
				case "handle":
					state.Run.HandleId = new("next")
				case "ended":
					state.Run.Active = new(false)
				case "approval":
					state.Approval.Active = testApproval()
				case "disconnected":
					http.Error(w, "synthetic", 503)
					return
				case "feed-changed", "owner-changed":
					s.mu.Lock()
					if name == "feed-changed" {
						s.state.Views["work"].State.Run.TurnId = new("next")
					} else {
						s.generation++
					}
					s.mu.Unlock()
				}
				writeFixture(w, state)
			})
			token := s.WorkStates()[0].SteerToken
			out := service.SteerWorkerTask(t.Context(), "task", "targeted-input", "message", token)
			if out.Outcome != "rejected" || out.Rejection == "" || reads.Load() != 1 || service.WorkerTaskReceipt(t.Context(), "task", out.ID).Outcome != "rejected" {
				t.Fatal("missing refusal", out)
			}
			if s.state.Workers["task"].PromptID != "start" {
				t.Fatal("replaced original operation")
			}
		})
	}
}

func TestWorkerSteerReconcilesOnlyOriginalReceipt(t *testing.T) {
	const req = "uncertain-input"
	var posts atomic.Int32
	var resolved atomic.Bool
	op := (worker{}).operationID("send", req)
	s, service, m := runningWorker(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/control/v1/sessions/work/state":
			writeFixture(w, runningWorkerState())
		case "POST /api/control/v1/sessions/work/steer":
			posts.Add(1)
			var in wire.SteerRequest
			if json.NewDecoder(r.Body).Decode(&in) != nil || value(in.Input) != "note" || value(in.OperationId) != op || in.Target != workerTurnTarget(runningWorkerState()) {
				t.Error("wrong native input or target")
			}
			drop(w)
		case "GET /api/control/v1/operations/" + op:
			turn := "other"
			if resolved.Load() {
				turn = "turn"
			}
			writeFixture(w, wire.CommandResult{OperationId: op, Outcome: "committed", Target: &wire.CommandTarget{TurnId: &turn}})
		default:
			t.Errorf("unexpected operation %s %s", r.Method, r.URL.Path)
		}
	})
	token := s.WorkStates()[0].SteerToken
	send := func(id, text string) api.Receipt {
		return service.SteerWorkerTask(t.Context(), "task", id, text, token)
	}
	if out := send(req, "note"); out.Outcome != "unknown" || out.ID != req || m.WorkerPendingFollowup("task") != req {
		t.Fatal("lost uncertainty", out)
	}
	v, err := service.WorkerTaskObservation(t.Context(), "task")
	if err != nil || v.CanContinue || v.SteerToken != "" || v.FollowupReceipt == nil || v.FollowupReceipt.Outcome != "unknown" {
		t.Fatal("unresolved steer enabled another input", err)
	}
	if send(req, "note").Outcome != "unknown" || send("next-input", "more").Outcome != "rejected" {
		t.Fatal("unresolved request was replayed or bypassed")
	}
	resolved.Store(true)
	got := service.WorkerTaskReceipt(t.Context(), "task", req)
	if got.Outcome != "accepted" || got.ID != req || m.WorkerPendingFollowup("task") != "" {
		t.Fatal("original receipt did not reconcile", got)
	}
	if send(req, "note").Outcome != "accepted" || send(req, "changed").Outcome != "rejected" || posts.Load() != 1 {
		t.Fatal("duplicate or conflicting input reached Worker", posts.Load())
	}
}

// A connection can disappear after Manager checks the live token, while
// SendWork is waiting for the native owner. Only a fresh refusal is final.
func TestWorkerSteerDisconnectedBeforeAdmission(t *testing.T) {
	s, _, _ := runningWorker(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected native dispatch") })
	in := api.TaskMessage{ID: "task", RequestID: "before-dispatch", Prompt: "note", SteerToken: s.WorkStates()[0].SteerToken}
	ctx := api.WithWorkerUserMessage(t.Context(), in)
	s.connected = false
	owner := s.WorkerExecutionOwner()
	_, err := owner.SendWork(ctx, in)
	if _, ok := errors.AsType[*api.WorkMessageRejection](err); !ok {
		t.Error("lost definitive pre-dispatch refusal")
	}
	op := s.state.Workers[in.ID].operationID("send", in.RequestID)
	s.state.Operations[op] = journal{Path: "/sessions/work/steer", Outcome: "unknown"}
	_, err = owner.SendWork(ctx, in)
	if _, rejected := errors.AsType[*api.WorkMessageRejection](err); rejected || err == nil {
		t.Fatal("offline lookup settled an existing write")
	}
}

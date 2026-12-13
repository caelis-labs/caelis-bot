package caelis

import (
	"net/http"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/bot"
)

func seedIdleResident(s *Session, call api.ToolInvocation) {
	s.state.StoreID = "store"
	s.state.Views[call.Session].Items = []api.Item{{
		ID: "input", RequestID: "prior", TurnKey: call.Turn, Kind: "user",
		Text: "hello", Status: "completed", SeenAt: time.Now().Add(-96 * time.Hour).UnixMicro(),
	}}
	s.state.Operations["prior"] = journal{Path: "/sessions/main/prompt", Outcome: "accepted", TurnID: call.Turn}
	s.state.LastReceipt = api.Receipt{ID: "prior", Outcome: "accepted"}
}

func idleWorkerRuntime(t *testing.T, s *Session, before api.Snapshot) *bot.Runtime {
	t.Helper()
	root := t.TempDir()
	service := backend.NewService(s, nil, nil, nil, nil)
	service.ConfigureChat(filepath.Join(root, "chat.sqlite"))
	t.Cleanup(func() { service.Shutdown() })
	service.ObserveChat(before)
	if a, err := service.BotConversationActivity(t.Context(), "", before.ChatOwner, time.Time{}); err != nil || a.First.IsZero() {
		t.Fatal("missing original conversation activity", err)
	}
	r, err := bot.NewForRuntime(filepath.Join(root, "bot.json"), "caelis", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.ConfigureIdleConversation(service.BotConversationActivity)
	r.BindEngine(s)
	return r
}

func TestIdleRenewalTickPreservesIndependentWorker(t *testing.T) {
	approval := testApproval()
	target := *approval.Target
	state := wire.SessionState{
		SessionId: "worker",
		Run:       wire.RunState{Active: pointer(true), HandleId: &target.HandleId, RunId: &target.RunId, TurnId: &target.TurnId},
		Approval:  wire.ApprovalState{Active: approval},
	}
	var stops atomic.Int32
	s, creates, call := continuityFixture(t, nil, func(w http.ResponseWriter, req *http.Request) {
		switch req.Method + " " + req.URL.Path {
		case "GET /api/control/v1/sessions/main/state":
			writeFixture(w, wire.SessionState{SessionId: "main", Run: wire.RunState{TurnId: pointer("turn"), Status: pointer("completed")}})
		case "GET /api/control/v1/sessions/worker/state":
			writeFixture(w, state)
		case "POST /api/control/v1/sessions/worker/cancel":
			stops.Add(1)
			drop(w)
		default:
			t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
			http.NotFound(w, req)
		}
	})
	seedIdleResident(s, call)
	addServiceWorker(s, "task", state.SessionId, state)
	task := s.state.Workers["task"]
	stop := api.WorkStop{ID: task.Task.ID, RequestID: "stop", ExecutionKey: workStopExecutionKey(state)}
	if result, err := s.StopWorkRequest(t.Context(), stop); err == nil || result.Outcome != "unknown" {
		t.Fatal("lost stop did not stay uncertain", result.Outcome, err)
	}
	op := task.operationID("stop", stop.RequestID)
	original := clone(s.state.Operations[op])
	if original.Outcome != "unknown" || original.Path != "/sessions/worker/cancel" || original.StopTarget == nil || *original.StopTarget != target {
		t.Fatal("missing original Worker stop target")
	}
	before := s.Snapshot()
	if !before.CanSend || before.CanInterrupt || before.Phase != "completed" || before.LastReceipt.ChatOwner != before.ChatOwner || before.LastReceipt.Outcome != "accepted" {
		t.Fatal("Worker approval or stop obscured the idle resident or its original receipt")
	}
	if len(before.Approvals) != 1 || before.Approvals[0].Owner != "task" || before.Approvals[0].TaskID != task.Task.ID ||
		before.Approvals[0].NativeID != approval.RequestId || before.Approvals[0].Status != "pending" || len(before.Approvals[0].Choices) != 2 {
		t.Fatal("missing pending Worker approval or choices")
	}

	r := idleWorkerRuntime(t, s, before)
	if err := r.Tick(t.Context()); err != nil || creates.Load() != 1 || s.ConversationState().Session != "next" {
		t.Fatal("independent Worker blocked resident renewal", err, creates.Load())
	}
	after := s.Snapshot()
	if !after.CanSend || after.ChatOwner == before.ChatOwner || after.LastReceipt != before.LastReceipt ||
		!reflect.DeepEqual(after.Approvals, before.Approvals) || stops.Load() != 1 {
		t.Fatal("renewal changed a receipt, answered the Worker approval or replayed the stop")
	}
	restored := New(Options{Directory: filepath.Dir(s.path)})
	if restored.loadErr != nil || restored.state.Session.SessionId != "next" || !reflect.DeepEqual(restored.state.Operations[op], original) {
		t.Fatal("renewal did not retain the original uncertain operation on disk", restored.loadErr)
	}
	work := restored.WorkStates()
	if len(work) != 1 || work[0].Task.ID != task.Task.ID || work[0].Task.Status != "waiting_approval" ||
		work[0].StopExecutionKey != stop.ExecutionKey || work[0].StopAcknowledged || !reflect.DeepEqual(restored.state.Workers[task.Task.ID], task) {
		t.Fatal("renewal changed the original Worker binding, approval or stop target")
	}
}

func TestIdleRenewalRequiresProvenWorkerOwnership(t *testing.T) {
	for _, test := range []struct {
		name, bound, approval, path string
	}{
		{name: "resident approval", bound: "main", approval: "main"},
		{name: "unbound approval", bound: "worker", approval: "other"},
		{name: "resident awaiting approval", bound: "worker"},
		{name: "resident operation", bound: "main", path: "/sessions/main/prompt"},
		{name: "similar session", bound: "worker", path: "/sessions/worker-other/prompt"},
		{name: "unattributed creation", bound: "worker", path: "/sessions"},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, _, _ := continuityFixture(t, nil)
			s.state.Workers["task"] = worker{Binding: wire.SessionBinding{SessionId: test.bound}, Task: api.Task{ID: "task"}}
			if sid := test.approval; sid != "" {
				if s.state.Views[sid] == nil {
					s.state.Views[sid] = &view{State: wire.SessionState{SessionId: sid}}
				}
				s.state.Views[sid].State.Approval.Active = testApproval()
			} else if test.path != "" {
				s.state.Operations["work-prompt-unknown"] = journal{Path: test.path, Outcome: "unknown"}
			} else {
				s.state.Views["main"].State.Run.WaitingApproval = pointer(true)
			}
			if head := s.ConversationState(); !head.Observed || head.Idle {
				t.Fatal("unproven Worker ownership allowed resident renewal")
			}
		})
	}
}

func TestIdleRenewalRechecksUnboundApprovalBeforeAdoption(t *testing.T) {
	var s *Session
	s, creates, call := continuityFixture(t, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.state.Views["other"] = &view{State: wire.SessionState{SessionId: "other", Approval: wire.ApprovalState{Active: testApproval()}}}
	}, func(w http.ResponseWriter, req *http.Request) {
		if req.Method != "GET" || req.URL.Path != "/api/control/v1/sessions/main/state" {
			t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
			http.NotFound(w, req)
			return
		}
		writeFixture(w, wire.SessionState{SessionId: "main", Run: wire.RunState{TurnId: pointer("turn"), Status: pointer("completed")}})
	})
	if err := s.RenewIdleConversation(t.Context(), "idle", s.ConversationState()); err == nil || creates.Load() != 1 || s.ConversationState().Session != call.Session {
		t.Fatal("renewal switched despite a late unbound approval", err)
	}
	if receipt := s.state.Operations["idle-renew-"+digest([]byte("idle"))]; receipt.Outcome != "committed" || receipt.Resource != "next" {
		t.Fatal("lost creation receipt for the unused replacement")
	}
}

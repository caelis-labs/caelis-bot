package caelis

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

type renewalInteractions struct {
	api.WorkerInteractionPort
	*textchannel.Store
}

type renewalWorker struct {
	outcome           wire.Outcome
	direct            bool
	posts, lookups    atomic.Int32
	settled, advanced atomic.Bool
	native            atomic.Value
}

func (f *renewalWorker) session(t *testing.T, id string) (*Session, *atomic.Int32) {
	t.Helper()
	head := func() wire.SessionState {
		turn := "old-turn"
		if f.advanced.Load() {
			turn = "new-turn"
		}
		return wire.SessionState{SessionId: "work", Run: wire.RunState{Active: pointer(false), Status: pointer("completed"), TurnId: &turn}}
	}
	s, creates, call := continuityFixture(t, nil, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/control/v1/sessions/main/state":
			writeFixture(w, wire.SessionState{SessionId: "main", Run: wire.RunState{TurnId: pointer("turn"), Status: pointer("completed")}})
		case "GET /api/control/v1/sessions/work/state":
			writeFixture(w, head())
		case "GET /api/control/v1/sessions/work/reconnect":
			events := []wire.Envelope{
				workerHistoryMessage("u1", "old-turn", "user_message_chunk", "original", true),
				workerHistoryMessage("a1", "old-turn", "agent_message_chunk", "old result", true),
			}
			if f.advanced.Load() {
				events = append(events,
					workerHistoryMessage("u2", "new-turn", "user_message_chunk", "continue", true),
					workerHistoryMessage("a2", "new-turn", "agent_message_chunk", "new result", true))
			}
			workerHistoryFrames(w, events, "")
		case "POST /api/control/v1/sessions/work/prompt":
			if f.posts.Add(1) != 1 {
				t.Error("replayed continuation")
			}
			f.native.Store(r.Header.Get("Idempotency-Key"))
			if !f.direct {
				drop(w)
				return
			}
			writeFixture(w, wire.CommandResult{OperationId: f.native.Load().(string), Outcome: "accepted", Target: &wire.CommandTarget{TurnId: pointer("new-turn")}})
		default:
			op, _ := f.native.Load().(string)
			if op == "" || r.Method != "GET" || r.URL.Path != "/api/control/v1/operations/"+op {
				t.Errorf("unexpected target %s %s", r.Method, r.URL.Path)
				http.NotFound(w, r)
				return
			}
			f.lookups.Add(1)
			result := wire.CommandResult{OperationId: op, Outcome: "unknown"}
			if f.settled.Load() {
				result.Outcome = f.outcome
				if f.outcome == "accepted" {
					result.Target = &wire.CommandTarget{TurnId: pointer("new-turn")}
				}
			}
			writeFixture(w, result)
		}
	})
	seedIdleResident(s, call)
	s.state.Workers[id] = worker{
		Native: true, Binding: wire.SessionBinding{SessionId: "work", PrincipalId: "owner"},
		Task:     api.Task{ID: id, Workspace: canonicalWorkspace(t), Status: "completed", Outcome: "accepted", Result: "old result"},
		PromptID: "original-start",
	}
	s.state.Views["work"] = &view{State: head(), Items: []api.Item{{Kind: "assistant", TurnKey: "old-turn", Text: "old result"}}, Seen: map[string]bool{}}
	return s, creates
}

func (f *renewalWorker) complete(s *Session, op string) {
	f.advanced.Store(true)
	scope := inputScope{InstanceID: s.state.InstanceID, SessionID: "work"}
	life := func(status string) wire.Envelope {
		return wire.Envelope{Kind: "caelis/lifecycle", SessionId: pointer("work"), TurnId: pointer("new-turn"), RunId: pointer("r-new"), HandleId: pointer("h-new"), Lifecycle: &wire.LifecycleEvent{State: status}}
	}
	user := workerHistoryMessage("u2", "new-turn", "user_message_chunk", "continue", true)
	user.InputOperationId = &op
	for _, ev := range []wire.Envelope{life("running"), user, workerHistoryMessage("a2", "new-turn", "agent_message_chunk", "new result", true), life("completed")} {
		s.applyScheduledEnvelope(s.state.Views["work"], ev, scope)
	}
}

func TestIdleRenewalRestoresDelegatedWorkerReceipt(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		outcome                       wire.Outcome
		direct, finishedBeforeReceipt bool
	}{
		{name: "lost-rejected", outcome: "rejected"},
		{name: "lost-accepted", outcome: "accepted"},
		{name: "completed-before-receipt", outcome: "accepted", finishedBeforeReceipt: true},
		{name: "direct-accepted", outcome: "accepted", direct: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const id = "task-fixture"
			f := &renewalWorker{direct: tc.direct, outcome: tc.outcome}
			s, creates := f.session(t, id)
			ctx, root := t.Context(), t.TempDir()
			before := s.Snapshot()
			runtime := idleWorkerRuntime(t, s, before)
			owner := &reportLoopRuntime{Session: s}
			m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "caelis", owner, runtime, s.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			if err := runtime.ConfigureTasks(m, nil); err != nil {
				t.Fatal(err)
			}
			store, err := textchannel.Open(t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			runtime.ConfigureWorkerInteractions(&renewalInteractions{Store: store})
			m.SetFinishGuard(store.ReserveWorkerFinish)
			invoke := func(q map[string]any) api.ToolResult {
				t.Helper()
				q["task"] = id
				args, _ := json.Marshal(map[string]any{"request": q})
				out := runtime.CallTool(ctx, "bot_tasks", args)
				if out.IsError && q["type"] != "finish" {
					t.Fatalf("%s failed: %v", q["type"], out.Content)
				}
				return out
			}
			tokens := func() (string, string) {
				t.Helper()
				read := invoke(map[string]any{"type": "read", "view": "full"})
				fp, _ := read.StructuredContent["resultFingerprint"].(string)
				q := map[string]any{"type": "observe", "view": "summary"}
				if fp != "" {
					q["resultFingerprint"] = fp
				}
				summary := invoke(q)
				full := invoke(map[string]any{"type": "observe", "view": "full"})
				token := summary.StructuredContent["data"].(map[string]any)["finishToken"].(string)
				if full.StructuredContent["data"].(map[string]any)["finishToken"] != token {
					t.Fatal("observation token mismatch")
				}
				return fp, token
			}
			finish := func(token string) bool {
				t.Helper()
				out := invoke(map[string]any{"type": "finish", "token": token})
				success := !out.IsError
				if m.InteractionStates(owner.WorkStates())[0].TaskEnded != success {
					t.Fatal("finish and persisted state disagree")
				}
				return success
			}
			oldFP, oldToken := tokens()
			if oldFP == "" || oldToken == "" {
				t.Fatal("missing prior result")
			}
			args, _ := json.Marshal(map[string]string{"task": id, "prompt": "continue"})
			out := runtime.CallTool(api.WithToolInvocation(ctx, api.ToolInvocation{Provider: "caelis", CaelisMCP: true, CallID: "continue-worker"}), "bot_delegate", args)
			lost := out.IsError && out.StructuredContent["outcome"] == "unknown"
			if f.posts.Load() != 1 || f.direct && out.IsError || !f.direct && !lost {
				t.Fatal("missing original dispatch", out.Content)
			}
			request := out.StructuredContent["data"].(map[string]any)["requestId"].(string)
			op := s.state.Workers[id].operationID("send", request)
			intent := s.state.Operations[op].Work
			if f.native.Load() != op || intent == nil || intent.RequestID != request || intent.TaskID != id || intent.Kind != "send" || intent.Fingerprint == "" {
				t.Fatal("wrong native operation")
			}
			wantQuery := api.WorkOperationQuery(*intent)
			if err := runtime.Tick(ctx); err != nil || creates.Load() != 1 || s.ConversationState().Session != "next" ||
				s.Snapshot().LastReceipt != before.LastReceipt || s.state.Workers[id].Binding.SessionId != "work" {
				t.Fatal("renewal lost original binding or receipt", err)
			}
			if finish(oldToken) {
				t.Fatal("prior token closed unresolved task")
			}

			if tc.finishedBeforeReceipt {
				f.complete(s, op)
				if fp, token := tokens(); fp != "" || token != "" || finish(oldToken) {
					t.Fatal("new execution alone confirmed a lost receipt")
				}
			}
			// Until finish the renewed resident uses only the task. At most
			// one original receipt read is needed once its outcome is known.
			wantReads := f.lookups.Load()
			if !f.direct {
				wantReads++
			}
			f.settled.Store(true)
			if f.outcome == "rejected" {
				// An observation alone must settle the refusal, even before
				// a full read can import it through the aggregate work states.
				observed := invoke(map[string]any{"type": "observe"}).StructuredContent["data"].(map[string]any)
				if observed["finishToken"] == "" || !observed["task"].(api.Task).StatusCurrent {
					t.Fatal("observation did not recover the original completed task")
				}
			} else if !tc.finishedBeforeReceipt {
				if fp, token := tokens(); fp != "" || token != "" || finish(oldToken) {
					t.Fatal("accepted continuation borrowed the previous result")
				}
				f.complete(s, op)
			}
			fp, token := tokens()
			if fp == "" || token == "" {
				t.Fatal("settled task required the old request ID")
			}
			if f.outcome == "accepted" && (fp == oldFP || token == oldToken || finish(oldToken)) {
				t.Fatal("old result crossed execution boundary")
			}
			if !finish(token) {
				t.Fatal("confirmed result could not finish")
			}
			state := owner.WorkStates()[0]
			wantResult := "old result"
			if f.outcome == "accepted" {
				wantResult = "new result"
			}
			if state.Task.Outcome != string(f.outcome) || state.Task.Result != wantResult || state.Task.Status != "completed" || state.Activity != "idle" {
				t.Fatal("recovered the wrong result", state.Task.Status, state.Task.Outcome, state.ExecutionKey)
			}
			// Only the assertion reads the original request, after task-only recovery.
			receipt := invoke(map[string]any{"type": "reconcile", "requestId": request}).StructuredContent["data"].(api.WorkOperation)
			t.Logf("task-only finish=true outcome=%s turn=%s WorkerPOST=%d operationGET=%d", receipt.Outcome, state.ExecutionKey, f.posts.Load(), f.lookups.Load())
			if receipt.WorkOperationQuery != wantQuery || receipt.Outcome != string(f.outcome) || f.posts.Load() != 1 || f.lookups.Load() != wantReads {
				t.Fatalf("receipt=%s POST=%d lookups=%d want=%d", receipt.Outcome, f.posts.Load(), f.lookups.Load(), wantReads)
			}
		})
	}
}

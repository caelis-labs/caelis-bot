package acp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

func TestV1WorkerSentLifecycleAndTasksRead(t *testing.T) {
	e, m, service, _, callTool := agyV1SteerHarness(t, "BOT_TEST_AGY_SERVER_NAME=Generic v1 Server", "BOT_TEST_AGY_VERSION=0.9.0", "BOT_TEST_AGY_NO_META=1")
	workspace := t.TempDir()

	// 1. Start (first dispatch): must return outcome=sent while RPC stays open before first output.
	startDone := make(chan api.ToolResult, 1)
	go func() {
		startDone <- callTool(t.Context(), "delegate", "sent-start", map[string]string{
			"prompt": "agy-steer:p1:wait-before-activity", "workspace": workspace,
		})
	}()
	waitReceiptMarker(t, filepath.Join(workspace, "p1.entered"))
	startRes := waitReceiptResult(t, startDone)
	if startRes.IsError || startRes.StructuredContent["outcome"] != "sent" {
		t.Fatalf("start delegate = %v, want ok with outcome=sent", startRes.StructuredContent)
	}
	startData := startRes.StructuredContent["data"].(map[string]any)
	taskID, _ := startData["id"].(string)
	p1Req, _ := startData["requestId"].(string)
	if taskID == "" || p1Req == "" || startData["outcome"] != "sent" || startData["status"] != "running" {
		t.Fatalf("start data = %v, want running/sent with task and requestId", startData)
	}

	// tasks read (requestId) while RPC is open -> outcome=sent, pending=false.
	rec1 := callTool(t.Context(), "tasks", "read-p1-rec", map[string]string{"type": "read", "task": taskID, "requestId": p1Req})
	if rec1.IsError || rec1.StructuredContent["outcome"] != "sent" {
		t.Fatalf("tasks read receipt P1 = %v, want outcome=sent", rec1.StructuredContent)
	}
	op1 := rec1.StructuredContent["data"].(api.WorkOperation)
	if op1.Outcome != "sent" || op1.Pending {
		t.Fatalf("P1 WorkOperation = %+v, want sent and non-pending", op1)
	}

	// tasks read (view=status) while RPC is open -> running/sent/statusCurrent/canPromptWhileActive.
	stRes := callTool(t.Context(), "tasks", "read-p1-status", map[string]string{"type": "read", "task": taskID, "view": "status"})
	if stRes.IsError {
		t.Fatalf("tasks read status = %v", stRes.StructuredContent)
	}
	stData := stRes.StructuredContent["data"].(map[string]any)
	stTask := stData["task"].(map[string]any)
	if stTask["status"] != "running" || stTask["outcome"] != "sent" || stTask["statusCurrent"] != true || stData["activity"] != "active" || stData["canPromptWhileActive"] != true {
		t.Fatalf("status view = %v, want running/sent/statusCurrent/active/canPromptWhileActive", stData)
	}

	// tasks read (default result view) while RPC is open -> data.verified=false.
	resMid := callTool(t.Context(), "tasks", "read-p1-result", map[string]string{"type": "read", "task": taskID})
	if resMid.IsError || resMid.StructuredContent["data"].(map[string]any)["verified"] != false {
		t.Fatalf("in-flight default result read = %v, want data.verified=false", resMid.StructuredContent)
	}

	// 2. Pre-first-output mid-turn steer via delegate -> immediate sent on same session.
	waitReceiptMarker(t, filepath.Join(workspace, "p1.active"))
	steerRes := callTool(t.Context(), "delegate", "sent-steer-p2", map[string]string{
		"task": taskID, "prompt": "agy-steer:p2:hold",
	})
	if steerRes.IsError || steerRes.StructuredContent["outcome"] != "sent" {
		t.Fatalf("pre-output delegate steer = %v, want ok with outcome=sent", steerRes.StructuredContent)
	}
	p2Req := steerRes.StructuredContent["data"].(map[string]any)["requestId"].(string)
	waitReceiptMarker(t, filepath.Join(workspace, "p2.entered"))
	if string(readSessionMarker(t, workspace, "p1.entered")) != string(readSessionMarker(t, workspace, "p2.entered")) {
		t.Fatal("pre-first-output steer changed session")
	}

	rec2 := callTool(t.Context(), "tasks", "read-p2-rec", map[string]string{"type": "read", "task": taskID, "requestId": p2Req})
	if rec2.IsError || rec2.StructuredContent["outcome"] != "sent" {
		t.Fatalf("tasks read receipt P2 = %v, want outcome=sent", rec2.StructuredContent)
	}

	// Complete P2 and P1 activity -> both settle accepted and result becomes verified.
	releaseReceipt(t, workspace, "p1.activity", "go")
	releaseReceipt(t, workspace, "p2", "pre-output steer ok")
	waitFor(t, e, func(api.Snapshot) bool { return e.WorkStates()[0].Task.Status == "completed" })
	for _, reqID := range []string{p1Req, p2Req} {
		op, err := m.ReconcileTaskRequest(t.Context(), taskID, reqID)
		if err != nil || op.Outcome != "accepted" || op.Pending {
			t.Fatalf("final receipt %s = %+v %v, want accepted", reqID, op, err)
		}
	}
	resDone := callTool(t.Context(), "tasks", "read-final-result", map[string]string{"type": "read", "task": taskID})
	if resDone.IsError || resDone.StructuredContent["data"].(map[string]any)["verified"] != true {
		t.Fatalf("completed default result read = %v, want data.verified=true", resDone.StructuredContent)
	}

	// 3. Idle continuation via workbench and tasks read while open -> sent, then accepted.
	obs, err := service.WorkerTaskObservation(t.Context(), taskID)
	if err != nil || !obs.CanContinue {
		t.Fatalf("idle task not continuable: %+v %v", obs, err)
	}
	cont := service.ContinueWorkerTask(t.Context(), taskID, "idle-cont-1", "agy-steer:c1:tool-activity")
	if cont.Outcome != "sent" || cont.Pending {
		t.Fatalf("idle continuation = %+v, want sent non-pending", cont)
	}
	obsLive, err := service.WorkerTaskObservation(t.Context(), taskID)
	if err != nil || obsLive.FollowupReceipt == nil || obsLive.FollowupReceipt.ID != cont.ID || obsLive.FollowupReceipt.Outcome != "sent" || obsLive.FollowupReceipt.Pending {
		t.Fatalf("workbench live observation lost sent receipt: %+v %v", obsLive.FollowupReceipt, err)
	}
	if wbRec := service.WorkerTaskReceipt(t.Context(), taskID, cont.ID); wbRec.Outcome != "sent" || wbRec.Pending {
		t.Fatalf("workbench receipt read = %+v, want sent", wbRec)
	}
	releaseReceipt(t, workspace, "c1", "idle done")
	waitFor(t, e, func(api.Snapshot) bool { return e.WorkStates()[0].Task.Status == "completed" })
	assertNativeReceipt(t, e, taskID, cont.ID, "accepted")
}

func TestV1WorkerSentDemotionAndRollback(t *testing.T) {
	newSession := func(t *testing.T, id, reqID string) (*Engine, *session, *turn, *v1TurnPrompt) {
		t.Helper()
		opts := fixtureOptions(t, "")
		e := fixtureEngine(t, opts, true)
		p := &v1TurnPrompt{request: reqID, initial: true, sent: true, inflight: true}
		tr := &turn{id: "sess/" + reqID, request: reqID, done: make(chan struct{}), cancelWritten: make(chan struct{}), v1Prompts: []*v1TurnPrompt{p}}
		s := &session{
			path:   filepath.Join(opts.Directory, "acp-workers", id+".json"),
			active: tr,
			savedSession: savedSession{
				Version: 1, Session: "sess", Workspace: opts.Directory, Turn: tr.id, Phase: "working",
				Task:        api.Task{ID: id, Status: "running", Outcome: "sent"},
				LastReceipt: api.Receipt{ID: reqID, Outcome: "sent"},
				Operations:  map[string]operation{reqID: {Kind: "start", Outcome: "sent", Turn: tr.id}},
				Items:       []api.Item{{ID: reqID, RequestID: reqID, TurnKey: tr.id, Kind: "user", Status: "sent", Text: "work"}},
			},
		}
		if err := s.save(); err != nil {
			t.Fatal(err)
		}
		e.workers[id] = s
		return e, s, tr, p
	}

	t.Run("prewrite-error-transitions-sent-to-rejected", func(t *testing.T) {
		e, s, tr, p := newSession(t, "prewrite-task", "req-prewrite")
		e.settleV1Prompt(s, tr, p, "", context.Canceled, true)
		if s.Operations["req-prewrite"].Outcome != "rejected" || s.LastReceipt.Outcome != "rejected" {
			t.Fatalf("prewrite error: op=%+v last=%+v", s.Operations["req-prewrite"], s.LastReceipt)
		}
	})

	for _, tc := range []struct {
		name   string
		reason wire.StopReason
		err    error
		want   string
	}{
		{"transport-error", "", wire.ErrConnectionClosed, "unknown"},
		{"ambiguous-32603", "", wire.NewInternalError(errors.New("opaque")), "unknown"},
		{"cancelled", wire.StopReasonCancelled, nil, "unknown"},
		{"invalid-params", "", wire.NewInvalidParams(nil), "rejected"},
		{"method-not-found", "", wire.NewMethodNotFound("session/prompt"), "rejected"},
		{"auth-required", "", wire.NewAuthRequired(nil), "rejected"},
	} {
		t.Run("single-"+tc.name, func(t *testing.T) {
			e, s, tr, p := newSession(t, "single-"+tc.name, "req-single")
			e.settleV1Prompt(s, tr, p, tc.reason, tc.err, false)
			if s.Operations["req-single"].Outcome != tc.want || s.LastReceipt.Outcome != tc.want || s.Task.Outcome != tc.want {
				t.Fatalf("%s: op=%+v last=%+v task=%+v want=%s", tc.name, s.Operations["req-single"], s.LastReceipt, s.Task, tc.want)
			}
			if s.Items[0].Status != tc.want {
				t.Fatalf("%s: user row status=%q, want %q", tc.name, s.Items[0].Status, tc.want)
			}
		})
	}

	t.Run("single-save-failure-demotes-sent-to-unknown", func(t *testing.T) {
		e, s, tr, p := newSession(t, "save-fail-single", "req-save-1")
		blocker := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(blocker, nil, 0600); err != nil {
			t.Fatal(err)
		}
		s.path = filepath.Join(blocker, "worker.json")
		e.settleV1Prompt(s, tr, p, wire.StopReasonEndTurn, nil, false)
		if s.Operations["req-save-1"].Outcome != "unknown" || s.LastReceipt.Outcome != "unknown" || s.Task.Outcome != "unknown" {
			t.Fatalf("save failure left sent: op=%+v last=%+v task=%+v", s.Operations["req-save-1"], s.LastReceipt, s.Task)
		}
	})

	t.Run("multi-prompt-save-failure-demotes-sent-to-unknown", func(t *testing.T) {
		e, s, tr, _ := newSession(t, "save-fail-multi", "req-p1")
		p2 := &v1TurnPrompt{request: "req-p2", sent: true, inflight: true}
		tr.v1Prompts = append(tr.v1Prompts, p2)
		s.Operations["req-p2"] = operation{Kind: "send", Outcome: "sent", Turn: tr.id, V1Steer: true}
		s.LastReceipt = api.Receipt{ID: "req-p2", Outcome: "sent"}
		s.Items = append(s.Items, api.Item{ID: "req-p2", RequestID: "req-p2", TurnKey: tr.id, Kind: "user", Status: "sent", Text: "steer"})
		blocker := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(blocker, nil, 0600); err != nil {
			t.Fatal(err)
		}
		s.path = filepath.Join(blocker, "worker.json")
		e.settleV1Prompt(s, tr, p2, "", wire.NewInvalidParams(nil), false)
		if s.Operations["req-p2"].Outcome != "unknown" || s.LastReceipt.Outcome != "unknown" || s.Items[1].Status != "unknown" {
			t.Fatalf("multi-prompt save failure restored sent: op=%+v last=%+v item=%+v", s.Operations["req-p2"], s.LastReceipt, s.Items[1])
		}
	})

	t.Run("readSession-resets-persisted-sent-to-unknown", func(t *testing.T) {
		_, s, _, _ := newSession(t, "reopen-sent", "req-reopen")
		if err := localstate.WriteConfirmed(s.path, s.savedSession); err != nil {
			t.Fatal(err)
		}
		reopened, err := readSession(s.path)
		if err != nil {
			t.Fatal(err)
		}
		if reopened.Operations["req-reopen"].Outcome != "unknown" || reopened.LastReceipt.Outcome != "unknown" ||
			reopened.Task.Outcome != "unknown" || reopened.Items[0].Status != "unknown" {
			t.Fatalf("reopen kept sent: op=%+v last=%+v task=%+v item=%+v", reopened.Operations["req-reopen"], reopened.LastReceipt, reopened.Task, reopened.Items[0])
		}
	})

	t.Run("markRecoveringV1Inputs-demotes-sent-to-unknown", func(t *testing.T) {
		_, s, _, _ := newSession(t, "recover-sent", "req-rec")
		s.markRecoveringV1Inputs()
		if s.Operations["req-rec"].Outcome != "unknown" || s.LastReceipt.Outcome != "unknown" ||
			s.Task.Outcome != "unknown" || s.Items[0].Status != "unknown" || !s.recoveryInputs["req-rec"] {
			t.Fatalf("recovery left sent: op=%+v last=%+v task=%+v item=%+v rec=%v", s.Operations["req-rec"], s.LastReceipt, s.Task, s.Items[0], s.recoveryInputs)
		}
	})
}

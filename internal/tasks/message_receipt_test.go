package tasks

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type messageReceiptRuntime struct {
	*fixtureRuntime
	result    api.Task
	err       error
	calls     int
	requestID string
	recorded  bool
}

func (f *messageReceiptRuntime) open(t *testing.T, root string) *Manager {
	t.Helper()
	m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func (f *messageReceiptRuntime) SendWork(_ context.Context, in api.TaskMessage) (api.Task, error) {
	f.calls++
	f.requestID = in.RequestID
	return f.result, f.err
}
func (f *messageReceiptRuntime) WorkMessageRecorded(api.TaskMessage) bool { return f.recorded }

func TestMessageOutcomeNeverInheritsPreviousTaskAcceptance(t *testing.T) {
	for _, kind := range []string{"predispatch", "lost-receipt", "old-accepted-error", "wrong-target", "accepted", "native-rejected", "native-conflicted", "typed-conflicted"} {
		t.Run(kind, func(t *testing.T) {
			root, base := t.TempDir(), newRuntime()
			f := &messageReceiptRuntime{fixtureRuntime: base}
			open := func() *Manager {
				m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
				if err != nil {
					t.Fatal(err)
				}
				return m
			}
			m := open()
			work := start(t, m, "initial-request")
			want := "unknown"
			switch kind {
			case "predispatch":
				f.err = &api.WorkMessageRejection{Cause: errors.New("fixture did not dispatch")}
				want = "rejected"
			case "lost-receipt":
				f.err = errors.New("fixture lost reply")
			case "old-accepted-error":
				f.result, f.err = work, errors.New("fixture transport error")
			case "wrong-target":
				f.result = api.Task{ID: "another-task", Outcome: "accepted"}
				f.err = &api.WorkMessageRejection{Cause: errors.New("unrelated rejection")}
			case "accepted", "native-rejected", "native-conflicted", "typed-conflicted":
				want = "accepted"
				if kind == "native-rejected" {
					want = "rejected"
				}
				if kind == "native-conflicted" || kind == "typed-conflicted" {
					want = "conflicted"
				}
				if kind == "typed-conflicted" {
					f.err = &api.WorkMessageRejection{Code: "native_conflict", Cause: errors.New("native intent conflict")}
				}
				f.result = api.Task{ID: work.ID, Status: "working", Outcome: want}
			}
			in := api.TaskMessage{ID: work.ID, RequestID: "original-answer-request", Prompt: "Synthetic answer"}
			got, _ := m.SendTask(t.Context(), in)
			if got.Outcome != want || f.requestID != in.RequestID || f.calls != 1 {
				t.Fatal("message outcome used old task state or changed identity")
			}
			// Restart plus the original request must never dispatch again when
			// its owner has no recorded receipt, including the unknown case.
			m = open()
			got, _ = m.SendTask(t.Context(), in)
			if got.Outcome != want || f.calls != 1 {
				t.Fatal("original request was replayed after restart")
			}
		})
	}
}

type conflictReceiptRuntime struct{ *messageReceiptRuntime }

func (f *conflictReceiptRuntime) ReadWorkOperation(_ context.Context, q api.WorkOperationQuery) (api.WorkOperation, error) {
	return api.WorkOperation{WorkOperationQuery: q, Outcome: "conflicted"}, nil
}

func TestConflictedReconciliationSettlesWithoutReplay(t *testing.T) {
	for _, explicitRead := range []bool{false, true} {
		t.Run(map[bool]string{false: "send", true: "read"}[explicitRead], func(t *testing.T) {
			root := t.TempDir()
			f := &conflictReceiptRuntime{&messageReceiptRuntime{fixtureRuntime: newRuntime(), err: errors.New("lost receipt")}}
			open := func() *Manager {
				m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
				if err != nil {
					t.Fatal(err)
				}
				return m
			}
			m := open()
			work := start(t, m, "original-start")
			in := api.TaskMessage{ID: work.ID, RequestID: "original-send", Prompt: "Synthetic answer"}
			if got, _ := m.SendTask(t.Context(), in); got.Outcome != "unknown" {
				t.Fatal(got)
			}
			if explicitRead {
				observed := ""
				m.SetOperationObserver(func(v api.WorkOperation) error { observed = v.Outcome; return nil })
				got, err := m.ReconcileTaskRequest(t.Context(), in.ID, in.RequestID)
				if err != nil || got.Outcome != "conflicted" || observed != "conflicted" {
					t.Fatal(got, err, observed)
				}
			} else {
				got, err := m.SendTask(t.Context(), in)
				if err != nil || got.Outcome != "conflicted" {
					t.Fatal(got, err)
				}
			}
			m = open()
			if got, err := m.SendTask(t.Context(), in); err != nil || got.Outcome != "conflicted" || f.calls != 1 {
				t.Fatal("conflict was collapsed or replayed", got, err, f.calls)
			}
		})
	}
}

func TestRefusedReconciliationCannotRejectEarlierUnknownDispatch(t *testing.T) {
	base := newRuntime()
	f := &messageReceiptRuntime{fixtureRuntime: base, err: errors.New("fixture lost reply")}
	root := t.TempDir()
	m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	work := start(t, m, "initial-request")
	in := api.TaskMessage{ID: work.ID, RequestID: "original-unknown", Prompt: "Synthetic answer"}
	_, _ = m.SendTask(t.Context(), in)
	f.recorded = true
	f.err = &api.WorkMessageRejection{Cause: errors.New("reconciliation unavailable before owner lookup")}
	got, _ := m.SendTask(t.Context(), in)
	if got.Outcome != "unknown" {
		t.Fatal("failed lookup replaced original unknown with rejected")
	}
	m.paused = true
	got, _ = m.SendTask(t.Context(), in)
	if got.Outcome != "unknown" || f.calls != 2 {
		t.Fatal("paused lookup erased earlier dispatch evidence")
	}
}

func TestWorkerFollowupReopensOriginalReceiptWithoutSendingAgain(t *testing.T) {
	root := t.TempDir()
	base := newRuntime()
	f := &conflictReceiptRuntime{&messageReceiptRuntime{fixtureRuntime: base, err: errors.New("lost reply")}}
	open := func() *Manager {
		m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := open()
	task := start(t, m, "original-initial")
	base.complete(task.ID)
	in := api.TaskMessage{ID: task.ID, RequestID: "original-followup", Prompt: "Synthetic follow-up"}
	if got, _ := m.SendTask(api.WithWorkerUserMessage(t.Context(), in), in); got.Outcome != "unknown" || f.calls != 1 {
		t.Fatalf("did not dispatch original follow-up: %+v, calls %d", got, f.calls)
	}
	m = open()
	if got := m.WorkerPendingFollowup(task.ID); got != in.RequestID {
		t.Fatalf("reopened pending receipt = %q, want %q", got, in.RequestID)
	}
	if list := m.ListTasks(); len(list) != 1 || !list[0].AwaitingInput || f.calls != 1 {
		t.Fatal("reopened receipt must stay visible without a replay")
	}
	inAgain := api.TaskMessage{ID: task.ID, RequestID: "other-followup", Prompt: in.Prompt}
	if got, _ := m.SendTask(api.WithWorkerUserMessage(t.Context(), inAgain), inAgain); got.Outcome != "rejected" || f.calls != 1 {
		t.Fatalf("another submission was allowed during receipt uncertainty: %+v, calls %d", got, f.calls)
	}
	out, err := m.ReconcileTaskRequest(t.Context(), task.ID, in.RequestID)
	if err != nil || out.Outcome != "conflicted" || m.WorkerPendingFollowup(task.ID) != "" || f.calls != 1 {
		t.Fatalf("receipt did not settle without another send: %+v, %v, calls %d", out, err, f.calls)
	}
	if list := m.ListTasks(); len(list) != 1 || list[0].AwaitingInput || f.calls != 1 {
		t.Fatal("settled receipt still needs attention")
	}
}

type polledReceiptRuntime struct {
	*fixtureRuntime
	read  func(api.WorkOperationQuery, int) (api.WorkOperation, error)
	reads int
}

func (f *polledReceiptRuntime) ReadWorkOperation(_ context.Context, q api.WorkOperationQuery) (api.WorkOperation, error) {
	f.reads++
	return f.read(q, f.reads)
}

func TestOriginalReceiptDistinguishesIdentityFromReadFailures(t *testing.T) {
	for _, mode := range []string{"missing digest", "wrong identity", "unsupported", "temporary read", "temporary observer", "read error at cancellation"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			f := &polledReceiptRuntime{fixtureRuntime: newRuntime()}
			m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "antigravity", f, f, f.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			task := start(t, m, "fixture-original-start")
			task.Outcome = "unknown"
			q := api.WorkOperationQuery{TaskID: task.ID, RequestID: "fixture-original-send", Kind: "send", Fingerprint: "fixture-digest"}
			if mode != "missing digest" {
				m.state.Records[task.ID].Operations[q.RequestID] = q
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			observed := 0
			if mode == "temporary observer" {
				m.SetOperationObserver(func(api.WorkOperation) error {
					observed++
					if observed == 1 {
						return errors.New("fixture observer temporarily unavailable")
					}
					return nil
				})
			}
			f.read = func(got api.WorkOperationQuery, attempt int) (api.WorkOperation, error) {
				if got != q {
					t.Fatalf("poll used a different original request: %+v", got)
				}
				if attempt == 1 {
					switch mode {
					case "wrong identity":
						got.RequestID = "another-request"
					case "unsupported":
						return api.WorkOperation{}, api.ErrWorkOperationUnsupported
					case "temporary read":
						// Text alone must not turn a read error into a capability verdict.
						return api.WorkOperation{}, errors.New(api.ErrWorkOperationUnsupported.Error())
					case "read error at cancellation":
						cancel()
						return api.WorkOperation{}, &api.WorkMessageRejection{Cause: errors.New("fixture owner temporarily unreachable")}
					}
				}
				return api.WorkOperation{WorkOperationQuery: got, Outcome: "accepted"}, nil
			}
			got, err := m.ReconcileTaskRequest(ctx, task.ID, q.RequestID)
			if mode == "temporary read" || mode == "temporary observer" {
				if err == nil || mode == "temporary read" && settledRequestOutcome(got.Outcome) {
					t.Fatalf("failed read settled original submission: %+v %v", got, err)
				}
				got, err = m.ReconcileTaskRequest(ctx, task.ID, q.RequestID)
			}
			var rejection *api.WorkMessageRejection
			switch mode {
			case "missing digest", "wrong identity":
				var identityErr originalOperationReadError
				if settledRequestOutcome(got.Outcome) || !errors.As(err, &identityErr) || f.reads > 1 {
					t.Fatalf("identity error retried or changed the receipt: %+v reads=%d err=%v", got, f.reads, err)
				}
			case "unsupported":
				if settledRequestOutcome(got.Outcome) || !errors.Is(err, api.ErrWorkOperationUnsupported) || f.reads != 1 {
					t.Fatalf("known unsupported read was retried: %+v reads=%d err=%v", got, f.reads, err)
				}
			case "temporary read":
				if got.Outcome != "accepted" || err != nil || f.reads != 2 {
					t.Fatalf("temporary read did not recover: %+v reads=%d err=%v", got, f.reads, err)
				}
			case "temporary observer":
				if got.Outcome != "accepted" || err != nil || f.reads != 1 || observed != 2 {
					t.Fatalf("observer did not recover from the durable receipt: %+v reads=%d calls=%d err=%v", got, f.reads, observed, err)
				}
			case "read error at cancellation":
				if settledRequestOutcome(got.Outcome) || err == nil || !strings.Contains(err.Error(), "temporarily unreachable") || errors.As(err, &rejection) {
					t.Fatalf("last read error was lost or presented as submission rejection: %+v err=%v", got, err)
				}
			}
		})
	}
}

func TestWorkerFinishRestoresContinuationAcrossRestartAndExecutionAlias(t *testing.T) {
	root := t.TempDir()
	f := &messageReceiptRuntime{fixtureRuntime: newRuntime()}
	open := func() *Manager {
		m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := open()
	id := start(t, m, "original-start").ID
	state := f.states[id]
	state.Task.Status, state.Activity = "completed", "idle"
	f.states[id] = state
	in := api.TaskMessage{ID: id, RequestID: "original-delegation", Prompt: "continue"}
	f.result = api.Task{ID: id, Outcome: "unknown"}
	if got, err := m.SendTask(t.Context(), in); err != nil || got.Outcome != "unknown" {
		t.Fatal(got, err)
	}
	m = open()
	blocked := func() {
		t.Helper()
		if _, err := m.FinishTask(t.Context(), id, api.TaskFinishToken(state)); err == nil {
			t.Fatal("unconfirmed execution finished")
		}
	}
	blocked()
	state.InputReceipt = &api.WorkOperation{WorkOperationQuery: api.WorkOperationQuery{TaskID: id, RequestID: in.RequestID, Kind: "send", Fingerprint: api.WorkFingerprint(in)}, Outcome: "accepted"}
	state.ExecutionKey, state.LegacyExecutionKey = "renamed-turn", state.ExecutionKey
	f.states[id] = state
	m = open()
	blocked()
	state.InputReceipt = nil
	state.LegacyExecutionKey = ""
	f.states[id] = state
	m = open()
	blocked()
	if receipt, err := m.ReconcileTaskRequest(t.Context(), id, in.RequestID); err != nil || receipt.Outcome != "accepted" || f.calls != 1 {
		t.Fatal(receipt, err, f.calls)
	}
	state.ExecutionKey = "next-turn"
	f.states[id] = state
	if _, err := m.FinishTask(t.Context(), id, api.TaskFinishToken(state)); err != nil {
		t.Fatal(err)
	}
}

func TestOriginalReceiptReleasesOnlyRefusedInputFiles(t *testing.T) {
	q := api.WorkOperationQuery{TaskID: "task", RequestID: "original", Kind: "send", Fingerprint: "digest"}
	r := record{
		Operations:      map[string]api.WorkOperationQuery{"original": q},
		InputPaths:      map[string][]string{"original": {"file"}, "other": {"other-file"}},
		InputReferences: map[string][]api.TaskFileReference{"original": {{ID: "file-id"}}},
	}
	refusal := api.WorkOperation{WorkOperationQuery: q, Outcome: "rejected"}
	refusal.Fingerprint = "different"
	if r.applyInputReceipt(refusal) != nil || len(r.InputPaths["original"]) != 1 || len(r.InputReferences["original"]) != 1 {
		t.Fatal("mismatched receipt released the original files")
	}
	refusal.Fingerprint = q.Fingerprint
	rollback := r.applyInputReceipt(refusal)
	if rollback == nil || len(r.InputPaths["other"]) != 1 || len(r.InputPaths["original"]) != 0 || len(r.InputReferences["original"]) != 0 {
		t.Fatal("late refusal did not release exactly its own files")
	}
	rollback()
	if r.InputPaths["original"][0] != "file" || r.InputReferences["original"][0].ID != "file-id" || r.RequestOutcomes["original"] != "" {
		t.Fatal("failed checkpoint did not restore the input")
	}
}

package tasks

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type stoppedOwner struct {
	*terminalFixture
	sends    int
	reads    []api.WorkOperationQuery
	mismatch bool
}

func (f *stoppedOwner) SendWork(_ context.Context, in api.TaskMessage) (api.Task, error) {
	f.sends++
	return api.Task{ID: in.ID, Outcome: "unknown"}, errors.New("lost response")
}

func (f *stoppedOwner) ReadWorkOperation(_ context.Context, q api.WorkOperationQuery) (api.WorkOperation, error) {
	f.reads = append(f.reads, q)
	if f.mismatch {
		q.Fingerprint = "unrelated"
		return api.WorkOperation{WorkOperationQuery: q, Outcome: "accepted"}, nil
	}
	return api.WorkOperation{WorkOperationQuery: q, Outcome: "unknown"}, nil
}

func TestStoppedDockRetentionAndOriginalReceipt(t *testing.T) {
	for _, source := range []string{"none", "resident", "workbench"} {
		t.Run(source, func(t *testing.T) {
			root := t.TempDir()
			f := &stoppedOwner{terminalFixture: &terminalFixture{fixtureRuntime: newRuntime()}}
			open := func() *Manager {
				m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
				if err != nil {
					t.Fatal(err)
				}
				return m
			}
			m := open()
			now := time.Now()
			m.now = func() time.Time { return now }
			task := start(t, m, "initial-request")
			f.complete(task.ID)
			in := api.TaskMessage{ID: task.ID, RequestID: "original-followup", Prompt: "Synthetic continuation"}
			if source != "none" {
				ctx := t.Context()
				if source == "workbench" {
					ctx = api.WithWorkerUserMessage(ctx, in)
				}
				if got, _ := m.SendTask(ctx, in); got.Outcome != "unknown" || f.sends != 1 {
					t.Fatal(got, f.sends)
				}
			}
			s := f.states[task.ID]
			s.Activity, s.Task.Status, s.Task.Outcome, s.ExecutionKey = "idle", "interrupted", "unknown", "turn-2"
			s.LastActivityAt = now.UnixMilli()
			if source != "none" {
				s.InputReceipt = &api.WorkOperation{WorkOperationQuery: m.state.Records[task.ID].Operations[in.RequestID], Outcome: "unknown"}
			}
			f.states[task.ID] = s
			check := func(want int) {
				t.Helper()
				if err := m.RefreshWatchlist(); err != nil {
					t.Fatal(err)
				}
				if got := m.TaskPreviews(); len(got) != want {
					t.Fatalf("dock count %d want %d, completedAt=%d", len(got), want, m.state.Records[task.ID].CompletedAt)
				}
			}
			check(1)
			now = now.Add(CompletedRetention - time.Millisecond)
			check(1)
			m = open()
			m.now = func() time.Time { return now }
			now = now.Add(time.Millisecond)
			check(0)
			m = open()
			m.now = func() time.Time { return now }
			check(0)
			page, err := m.QueryTasks(api.TaskQuery{Status: "interrupted"})
			list := m.ListTasks()
			if err != nil || page.Total != 1 || page.Tasks[0].Pinned || len(list) != 1 || list[0].StatusCurrent || list[0].Outcome != "unknown" || list[0].AwaitingInput {
				t.Fatal(page, list, err)
			}
			if len(f.reads) != 0 {
				t.Fatal("visibility read a receipt")
			}
			if source != "none" {
				op, err := m.ReconcileTaskRequest(t.Context(), task.ID, in.RequestID)
				if err != nil || op.Outcome != "unknown" || op.Pending || len(f.reads) != 1 || f.reads[0] != s.InputReceipt.WorkOperationQuery || f.sends != 1 || f.starts != 1 {
					t.Fatal(op, err, f.reads, f.sends, f.starts)
				}
				if source == "workbench" && m.WorkerPendingFollowup(task.ID) != in.RequestID {
					t.Fatal("lost unresolved follow-up")
				}
			}
			s.Task.Status, s.Activity, s.ExecutionKey = "running", "active", "turn-3"
			f.states[task.ID] = s
			check(1)
		})
	}
}

func TestStoppedDockKeepsLiveWork(t *testing.T) {
	for _, kind := range []string{"active", "unobserved", "stop", "sending", "start", "inflight", "approval", "question", "host-approval", "host-question", "locked", "continuing", "unknown-status"} {
		t.Run(kind, func(t *testing.T) {
			m, f := dockManager(t)
			task := start(t, m, "active-request")
			now := time.Now()
			m.now = func() time.Time { return now }
			s := f.states[task.ID]
			s.Activity, s.Task.Status, s.Task.Outcome = "idle", "interrupted", "unknown"
			s.LastActivityAt = now.Add(-2 * CompletedRetention).UnixMilli()
			switch kind {
			case "active":
				s.Activity = "active"
			case "unobserved":
				s.Activity = ""
			case "stop":
				s.StopPending = true
			case "sending":
				s.InputReceipt = &api.WorkOperation{Outcome: "unknown", Pending: true}
			case "start":
				s.StartReceipt = &api.WorkOperation{Outcome: "unknown", Pending: true}
			case "inflight":
				m.markInflight(task.ID, true)
			case "approval":
				s.PendingUserApprovals = 1
			case "question":
				s.AsyncQuestions = []api.Item{{ID: "open-question"}}
			case "host-approval":
				m.ObserveChatWorkers([]api.Approval{{TaskID: task.ID, Status: "pending"}}, nil)
			case "host-question":
				m.ObserveChatWorkers(nil, map[string]bool{task.ID: true})
			case "locked":
				if _, err := m.LockTask(task.ID, true); err != nil {
					t.Fatal(err)
				}
			case "continuing":
				m.state.Records[task.ID].ContinuationBases = map[string]string{"active-request": s.ExecutionKey}
			case "unknown-status":
				s.Task.Status = "unknown"
			}
			f.states[task.ID] = s
			for range 2 {
				if err := m.RefreshWatchlist(); err != nil || len(m.TaskPreviews()) != 1 {
					t.Fatal("lost live task", err)
				}
				switch kind {
				case "active", "stop", "sending", "start", "inflight", "approval", "question", "host-approval", "host-question", "continuing":
					if list := m.ListTasks(); len(list) != 1 || !list[0].AwaitingInput {
						t.Fatal("lost from workbench", list)
					}
				}
				now = now.Add(2 * CompletedRetention)
			}
		})
	}
}

func TestStoppedDockRestoresLateDecisionButHonorsDismissal(t *testing.T) {
	m, f := dockManager(t)
	task := start(t, m, "old-stopped-request")
	s := f.states[task.ID]
	s.Activity, s.Task.Status, s.Task.Outcome = "idle", "interrupted", "unknown"
	s.LastActivityAt = time.Now().Add(-2 * CompletedRetention).UnixMilli()
	f.states[task.ID] = s
	m, err := Open(m.path, m.root, "codex", f, f, f.Snapshot)
	if err != nil || len(m.TaskPreviews()) != 0 {
		t.Fatal("legacy stopped task returned", err)
	}
	pending := map[string]bool{task.ID: true}
	m.ObserveChatWorkers(nil, pending)
	if len(m.TaskPreviews()) != 1 {
		t.Fatal("lost late question")
	}
	if err = m.ClearTasks(); err != nil {
		t.Fatal(err)
	}
	m.ObserveChatWorkers(nil, pending)
	if len(m.TaskPreviews()) != 0 {
		t.Fatal("overrode manual dismissal")
	}
}

func TestStoppedDockAgesAfterQuestionClosesAndHonorsRepin(t *testing.T) {
	m, f := dockManager(t)
	now := time.Now()
	m.now = func() time.Time { return now }
	task := start(t, m, "old-with-question")
	s := f.states[task.ID]
	s.Activity, s.Task.Status, s.Task.Outcome = "idle", "interrupted", "unknown"
	s.LastActivityAt = now.Add(-2 * CompletedRetention).UnixMilli()
	s.AsyncQuestions = []api.Item{{ID: "retained-card"}}
	f.states[task.ID] = s
	m.ObserveChatWorkers(nil, map[string]bool{task.ID: true})
	if len(m.TaskPreviews()) != 1 {
		t.Fatal("lost pending question")
	}
	m.ObserveChatWorkers([]api.Approval{{TaskID: task.ID, Status: "pending", HistoryOnly: true}}, nil)
	if len(m.TaskPreviews()) != 0 || m.ListTasks()[0].AwaitingInput {
		t.Fatal("historical interaction kept stopped task active")
	}
	if _, err := m.PinTask(task.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := m.RefreshWatchlist(); err != nil || len(m.TaskPreviews()) != 1 {
		t.Fatal("repin lost", err)
	}
	now = now.Add(CompletedRetention)
	if err := m.RefreshWatchlist(); err != nil || len(m.TaskPreviews()) != 0 {
		t.Fatal("repin did not age", err)
	}
}

func TestCheckDeliveryRequiresOriginalDigest(t *testing.T) {
	f := &stoppedOwner{terminalFixture: &terminalFixture{fixtureRuntime: newRuntime()}, mismatch: true}
	root := t.TempDir()
	m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	task := start(t, m, "first-turn")
	f.complete(task.ID)
	in := api.TaskMessage{ID: task.ID, RequestID: "follow-up", Prompt: "Synthetic continuation"}
	if got, _ := m.SendTask(api.WithWorkerUserMessage(t.Context(), in), in); got.Outcome != "unknown" {
		t.Fatal(got)
	}
	check := func(reads int) {
		t.Helper()
		_, err := m.ReconcileTaskRequest(t.Context(), task.ID, in.RequestID)
		if !errors.Is(err, api.ErrWorkOperationIdentity) || len(f.reads) != reads || f.sends != 1 || m.WorkerPendingFollowup(task.ID) != in.RequestID {
			t.Fatal(err, f.reads, f.sends)
		}
	}
	check(1)
	r := m.state.Records[task.ID]
	q := r.Operations[in.RequestID]
	q.Fingerprint = ""
	r.Operations[in.RequestID] = q
	check(1)
}

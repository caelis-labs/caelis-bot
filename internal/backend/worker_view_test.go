package backend

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type workerViewFixture struct {
	observation api.WorkObservation
	tasks       []api.Task
}

type workerChatStatusFixture struct {
	workerViewFixture
	statuses map[string]string
	revision uint64
}

func (f *workerChatStatusFixture) WorkerChatStatuses() (map[string]string, uint64) {
	return f.statuses, f.revision
}

func TestChatWorkerSnapshotAdvancesWithoutResidentOrWorkbenchRead(t *testing.T) {
	engine := &revisionEngine{revision: 7, snapshotEngine: snapshotEngine{value: api.Snapshot{Revision: 7}}}
	s := NewService(engine, nil, nil, nil, nil)
	worker := &workerChatStatusFixture{statuses: map[string]string{"a": "running", "b": "running", "c": "running"}, revision: 1}
	s.ConfigureWorkerTaskView(worker)
	chat := s.ChatSnapshot(0, "", "").Snapshot
	pet := s.PetSnapshot()
	if len(chat.WorkerStatuses) != 3 || len(pet.WorkerStatuses) != 0 {
		t.Fatalf("Worker statuses escaped the main chat view: chat=%v pet=%v", chat.WorkerStatuses, pet.WorkerStatuses)
	}
	worker.statuses = map[string]string{"a": "completed", "b": "running", "c": "failed"}
	worker.revision++
	changed := s.ChatSnapshot(chat.Revision, chat.BotStatus, chat.ProcessEpoch)
	if !changed.Changed || changed.Snapshot.Revision <= chat.Revision || changed.Snapshot.WorkerStatuses["c"] != "failed" ||
		chat.WorkerStatuses["a"] != "running" {
		t.Fatalf("independent Worker transition did not produce a fresh chat snapshot: %+v", changed)
	}
	chat = changed.Snapshot
	if s.ChatSnapshot(chat.Revision, chat.BotStatus, chat.ProcessEpoch).Changed ||
		s.PetSnapshotUpdate(pet.Revision, pet.BotStatus, pet.ProcessEpoch).Changed {
		t.Fatal("unchanged views were republished")
	}
	worker.statuses = map[string]string{}
	worker.revision++
	changed = s.ChatSnapshot(chat.Revision, chat.BotStatus, chat.ProcessEpoch)
	encoded, err := json.Marshal(changed.Snapshot)
	if err != nil || !changed.Changed || !strings.Contains(string(encoded), `"workerStatuses":{}`) {
		t.Fatalf("withdrawal must reach the renderer as an explicit empty map: %s, %v", encoded, err)
	}
	if encoded, err := json.Marshal(s.PetSnapshot()); err != nil || strings.Contains(string(encoded), `"workerStatuses"`) {
		t.Fatalf("pet snapshot published chat Worker status: %s, %v", encoded, err)
	}
}

func TestChatSnapshotWhileWorkerViewIsConfigured(t *testing.T) {
	engine := &revisionEngine{revision: 7, snapshotEngine: snapshotEngine{value: api.Snapshot{Revision: 7}}}
	s := NewService(engine, nil, nil, nil, nil)
	worker := &workerChatStatusFixture{statuses: map[string]string{"original-worker": "running"}, revision: 1}
	start := make(chan struct{})
	result := make(chan api.ChatUpdate, 1)
	go func() {
		<-start
		result <- s.ChatSnapshot(0, "", "")
	}()
	// Match startup with an already-running observer. The first snapshot can
	// precede or follow registration, but it cannot read a partial binding.
	close(start)
	s.ConfigureWorkerTaskView(worker)
	first := <-result
	if status := first.Snapshot.WorkerStatuses["original-worker"]; status != "" && status != "running" {
		t.Fatalf("concurrent snapshot reported an invalid Worker status: %q", status)
	}
	next := s.ChatSnapshot(0, "", "")
	if !next.Changed || next.Snapshot.WorkerStatuses["original-worker"] != "running" {
		t.Fatalf("registered Worker view was not visible: %+v", next.Snapshot.WorkerStatuses)
	}
}

type workerReceiptView struct {
	workerViewFixture
	workerWorkbenchControls
	onSend func()
}

func (v workerReceiptView) SendTask(context.Context, api.TaskMessage) (api.Task, error) {
	v.onSend()
	return api.Task{}, nil
}

func (workerReceiptView) ReconcileTaskRequest(_ context.Context, id, request string) (api.WorkOperation, error) {
	return api.WorkOperation{
		WorkOperationQuery: api.WorkOperationQuery{TaskID: id, RequestID: request, Kind: "send"},
		Outcome:            "accepted",
	}, nil
}

func TestWorkerContinuationReconcilesThroughOriginalView(t *testing.T) {
	s := NewService(nil, nil, nil, nil, nil)
	s.ConfigureWorkerTaskView(workerReceiptView{onSend: func() {
		s.ConfigureWorkerTaskView(workerViewFixture{})
	}})
	receipt := s.ContinueWorkerTask(t.Context(), "original-worker", "original-request", "continue")
	if receipt.ID != "original-request" || receipt.Outcome != "accepted" {
		t.Fatalf("original Worker receipt was lost on view replacement: %+v", receipt)
	}
}

func (f workerViewFixture) ListTasks() []api.Task { return f.tasks }
func (f workerViewFixture) ReadTaskConversation(context.Context, string) (api.TaskConversation, error) {
	return api.TaskConversation{}, nil
}
func (f workerViewFixture) ObserveTask(context.Context, string) (api.WorkObservation, error) {
	return f.observation, nil
}

func TestWorkerTaskObservationProjectsEmptyItemsAsArray(t *testing.T) {
	s := NewService(nil, nil, nil, nil, nil)
	s.ConfigureWorkerTaskView(workerViewFixture{observation: api.WorkObservation{
		State: api.WorkState{Runtime: "caelis", Task: api.Task{ID: "original-task", Status: "running", MachineName: "Original peer", ModelSelector: "openai@office/fixture"}},
		Owner: api.WorkCapabilities{Runtime: "codex"},
	}})
	v, err := s.WorkerTaskObservation(t.Context(), "original-task")
	if err != nil || v.Items == nil || len(v.Items) != 0 {
		t.Fatalf("empty output projection: %+v %v", v, err)
	}
	if v.Task.Runtime != "caelis" || v.Task.MachineName != "Original peer" || v.Task.ModelSelector != "openai@office/fixture" {
		t.Fatalf("original task metadata lost: %+v", v.Task)
	}
	data, err := json.Marshal(v)
	if err != nil || !strings.Contains(string(data), `"items":[]`) {
		t.Fatalf("renderer items must be an array: %s %v", data, err)
	}
}

func TestWorkerWebsiteProjectsOnlyCurrentOriginalHandle(t *testing.T) {
	const task = "original-worker"
	card := api.Approval{ID: "current", Status: "pending", TaskID: task, Owner: "task", URL: "https://example.test/private-url",
		Choices: []api.Choice{{ID: "private-choice"}}, Details: "private-request", Questions: []api.Question{{ID: "private-field"}}}
	observation := api.WorkObservation{State: api.WorkState{Task: api.Task{ID: task}}, Approvals: []api.Approval{card}}
	for name, change := range map[string]func(*api.Approval){
		"unrelated":     func(a *api.Approval) { a.TaskID = "other" },
		"unknown-owner": func(a *api.Approval) { a.Owner = "" },
		"historical":    func(a *api.Approval) { a.HistoryOnly = true },
		"resolved":      func(a *api.Approval) { a.Status = "resolved" },
		"unavailable":   func(a *api.Approval) { a.Available = new(false) },
		"ordinary":      func(a *api.Approval) { a.URL = "" },
	} {
		copy := card
		copy.ID = name
		change(&copy)
		observation.Approvals = append(observation.Approvals, copy)
	}
	s := NewService(nil, nil, nil, nil, nil)
	s.ConfigureWorkerTaskView(workerViewFixture{observation: observation})
	result, err := s.WorkerTaskUpdates(t.Context(), task, nil)
	if err != nil || len(result.Observation.Approvals) != len(observation.Approvals) {
		t.Fatal("lost approval statuses", err)
	}
	for _, entry := range result.Observation.Approvals {
		if entry.URLChallenge != (entry.ID == card.ID) {
			t.Error("incorrect website availability", entry.ID)
		}
	}
	data, err := json.Marshal(result)
	if err != nil || strings.Contains(string(data), "private-") || observation.Approvals[0].URL != card.URL {
		t.Fatal("projection exposed or changed the original request")
	}
}

type workerMachineNames struct {
	api.MachineController
	values []api.Machine
}

func (f workerMachineNames) Machines() []api.Machine { return f.values }
func TestWorkerTaskCatalogProjectsCurrentEnvironmentWithoutRewritingLedger(t *testing.T) {
	s := NewService(nil, nil, nil, nil, nil)
	original := []api.Task{{ID: "original", Machine: "peer-id", MachineName: "http://old-address", Status: "completed"}, {ID: "local", Status: "running"}}
	s.ConfigureWorkerTaskView(workerViewFixture{tasks: original})
	s.machines = workerMachineNames{values: []api.Machine{{ID: "peer-id", Name: "fedora", Archived: true}}}
	got := s.WorkerTasks()
	if got[0].MachineName != "fedora" || got[0].Machine != "peer-id" || got[0].Status != "completed" || got[1] != original[1] || original[0].MachineName != "http://old-address" {
		t.Fatal("view changed ownership or rewrote ledger", got, original)
	}
}

func TestWorkerTasksProjectsPendingInputWithoutRewritingTerminalState(t *testing.T) {
	s := NewService(nil, nil, nil, nil, nil)
	tasks := []api.Task{
		{ID: "yielded", Status: "completed"},
		{ID: "done", Status: "completed"},
		{ID: "failed", Status: "failed"},
		{ID: "approval", Status: "awaiting_approval"},
	}
	s.ConfigureWorkerTaskView(workerViewFixture{tasks: tasks})
	s.ConfigureWorkerQuestions(nil, func() map[string]bool {
		return map[string]bool{"yielded": true, "failed": true}
	})
	got := s.WorkerTasks()
	if !got[0].AwaitingInput || got[0].Status != "completed" || tasks[0].AwaitingInput {
		t.Fatalf("unexpected pending task projection: %+v", got[0])
	}
	for i, want := range tasks[1:] {
		want.AwaitingInput = want.ID == "failed"
		if got[i+1] != want {
			t.Fatalf("other task changed: got %+v, want %+v", got[i+1], want)
		}
	}
}

func TestWorkerTasksProjectsBlockingApprovalsOnRunningWorkers(t *testing.T) {
	s := NewService(nil, nil, nil, nil, nil)
	tasks := []api.Task{
		{ID: "local-acp", Status: "running"},
		{ID: "remote-acp", Status: "running", Machine: "fedora"},
		{ID: "history-only", Status: "working"},
		{ID: "async-input", Status: "working"},
	}
	s.ConfigureWorkerTaskView(workerViewFixture{tasks: tasks})
	s.ConfigureWorkerQuestions(nil, func() map[string]bool {
		return map[string]bool{"async-input": true}
	})
	approvals := []api.Approval{
		{ID: "approval", TaskID: "local-acp", Status: "pending"},
		{ID: "question", TaskID: "remote-acp", Status: "sending", Action: "question"},
		{ID: "history", TaskID: "history-only", Status: "pending", HistoryOnly: true},
	}
	s.ConfigureWorkerTaskApprovals(func() []api.Approval { return approvals })

	got := s.WorkerTasks()
	for i, original := range tasks {
		want := original
		want.AwaitingInput = i < 2
		if got[i] != want || original.AwaitingInput {
			t.Errorf("task %d: got %+v, want %+v, ledger %+v", i, got[i], want, original)
		}
	}
	approvals[0].Status = "accepted"
	if got := s.WorkerTasks()[0]; got != tasks[0] {
		t.Errorf("resolved approval still hides running worker: %+v", got)
	}
}

func TestWorkerContinuationUsesActiveLifecycleWhenHistoryIsUnknown(t *testing.T) {
	s := NewService(nil, nil, nil, nil, nil)
	const worker = "original-worker"
	observation := api.WorkObservation{
		State:     api.WorkState{Activity: "idle", Task: api.Task{ID: worker, Status: "completed"}},
		Owner:     api.WorkCapabilities{Observe: true},
		Approvals: []api.Approval{{ID: "retired-acp-request", Status: "unknown", HistoryOnly: true}},
	}
	s.ConfigureWorkerQuestions(func(string) []api.QuestionCard {
		return []api.QuestionCard{{ShortID: "Q1", Binding: "original-generation", State: "unknown", ExpiresAt: 1}}
	}, nil)
	s.ConfigureWorkerTaskView(workerViewFixture{observation: observation})
	got, err := s.WorkerTaskObservation(t.Context(), worker)
	if err != nil || !got.CanContinue || len(got.Approvals) != 1 || len(got.Questions) != 1 || got.Questions[0].State != "unknown" {
		t.Fatalf("history incorrectly blocked continuation or was discarded: %+v (%v)", got, err)
	}
	observation.Approvals = append(observation.Approvals, api.Approval{ID: "current-request", Status: "pending"})
	s.ConfigureWorkerTaskView(workerViewFixture{observation: observation})
	got, err = s.WorkerTaskObservation(t.Context(), worker)
	if err != nil || got.CanContinue {
		t.Fatalf("active approval did not block continuation: %+v (%v)", got, err)
	}
}

func TestWorkerTaskUpdatesTransmitsChangedRowsInOriginalWindow(t *testing.T) {
	s := NewService(nil, nil, nil, nil, nil)
	observe := &workerViewFixture{observation: api.WorkObservation{
		State: api.WorkState{Task: api.Task{ID: "task", Status: "running", Result: "full transcript must be paged"}},
		Items: []api.Item{
			{ID: "evicted", Kind: "user", Text: "earlier"},
			{ID: "read", Kind: "user", Text: strings.Repeat("retained text ", 12000)},
			{ID: "answer", Kind: "assistant", Text: "original part"},
		},
	}}
	s.ConfigureWorkerTaskView(observe)
	full, err := s.WorkerTaskUpdates(t.Context(), "task", nil)
	if err != nil || len(full.Observation.Items) != 3 || len(full.Rows) != 3 || full.Observation.Task.Result != "" {
		t.Fatal("initial observation did not establish the entire hot window", err)
	}
	known := map[string]string{}
	for _, row := range full.Rows {
		known[row.ID] = row.Revision
	}
	observe.observation.Items = observe.observation.Items[1:]
	observe.observation.Items[1].Text += " plus one delta"
	observe.observation.Approvals = []api.Approval{{ID: "original-approval", Status: "pending"}}
	diff, err := s.WorkerTaskUpdates(t.Context(), "task", known)
	if err != nil || len(diff.Observation.Items) != 1 || diff.Observation.Items[0].Text != "original part plus one delta" ||
		len(diff.Rows) != 2 || diff.Rows[0].ID != "read" || diff.Rows[1].ID != "answer" ||
		len(diff.Observation.Approvals) != 1 || diff.Observation.Approvals[0].ID != "original-approval" {
		t.Fatal("incremental read changed unrelated rows, order or original controls", err)
	}
	for _, row := range diff.Rows {
		known[row.ID] = row.Revision
	}
	steady, err := s.WorkerTaskUpdates(t.Context(), "task", known)
	if err != nil || len(steady.Observation.Items) != 0 || len(steady.Rows) != 2 {
		t.Fatal("steady poll retransmitted rows", err)
	}
}

type workerReadFixture struct {
	workerReceiptView
	op  api.WorkOperation
	err error
}

func (v workerReadFixture) ReconcileTaskRequest(context.Context, string, string) (api.WorkOperation, error) {
	return v.op, v.err
}

func TestWorkerReceiptReadIssuesPreserveUnknownDelivery(t *testing.T) {
	s := NewService(nil, nil, nil, nil, nil)
	q := api.WorkOperationQuery{TaskID: "original-task", RequestID: "original-message", Kind: "send", Fingerprint: "original"}
	check := func(issue string) {
		t.Helper()
		got := s.WorkerTaskReceipt(t.Context(), q.TaskID, q.RequestID)
		if got != (api.Receipt{ID: q.RequestID, Outcome: "unknown", CheckIssue: issue}) {
			t.Fatal(got)
		}
	}
	check("unavailable")
	for _, tc := range []struct {
		err   error
		issue string
	}{
		{api.ErrWorkOperationUnsupported, "unavailable"}, {api.ErrWorkOperationIdentity, "unavailable"},
		{errors.New("private transport detail"), "failed"}, {context.DeadlineExceeded, "failed"},
	} {
		s.ConfigureWorkerTaskView(workerReadFixture{op: api.WorkOperation{WorkOperationQuery: q, Outcome: "accepted"}, err: tc.err})
		check(tc.issue)
	}
	s.ConfigureWorkerTaskView(workerReadFixture{op: api.WorkOperation{WorkOperationQuery: q, Outcome: "unknown"}})
	check("")
	start := q
	start.Kind = "start"
	owner := workerReadFixture{op: api.WorkOperation{WorkOperationQuery: start, Outcome: "accepted"}}
	s.ConfigureWorkerTaskView(owner)
	if got := s.WorkerTaskReceipt(t.Context(), q.TaskID, q.RequestID); got.Outcome != "accepted" {
		t.Fatal(got)
	}
	if got := workerTaskReceipt(t.Context(), owner, q.TaskID, q.RequestID, true); got.CheckIssue != "unavailable" {
		t.Fatal("start confirmed a follow-up", got)
	}
	for _, field := range []string{"task", "request", "kind"} {
		wrong := q
		switch field {
		case "task":
			wrong.TaskID = "other"
		case "request":
			wrong.RequestID = "other"
		case "kind":
			wrong.Kind = "stop"
		}
		s.ConfigureWorkerTaskView(workerReadFixture{op: api.WorkOperation{WorkOperationQuery: wrong, Outcome: "accepted"}})
		check("unavailable")
	}
}

type readFixture struct{ workerViewFixture }

func (f readFixture) LocalWorkerWorkspace(id string) string {
	if id == "local" {
		return "/workspace"
	}
	return ""
}
func (f readFixture) ReadTaskConversation(context.Context, string) (api.TaskConversation, error) {
	return api.TaskConversation{History: &api.WorkerHistory{Items: f.observation.Items}}, nil
}
func TestWorkerReadNativeHistoryAndObservation(t *testing.T) {
	s := NewService(nil, nil, nil, nil, nil)
	tool := &api.WorkerTool{Kind: "read", Title: "example.ts", ReadFile: &api.WorkerReadFile{ID: "forged"}}
	row := api.Item{TurnKey: "turn", ID: "read", Status: "completed", Kind: "tool", WorkerTool: tool, WorkerReadLocation: "data/example.ts"}
	f := readFixture{workerViewFixture{observation: api.WorkObservation{Items: []api.Item{row}}}}
	s.ConfigureWorkerTaskView(f)
	ConfigureWorkerReads(s, func(task api.Task, item api.Item) *api.WorkerReadFile {
		if task.ID != "local" || task.Workspace != "/workspace" || item.WorkerReadLocation != "data/example.ts" {
			t.Fatal("wrong owner or path")
		}
		return &api.WorkerReadFile{ID: "verified"}
	})
	check := func(ctx context.Context, id string, allowed bool) {
		t.Helper()
		h, e := s.WorkerTaskHistory(ctx, id, "")
		v, err := s.WorkerTaskObservation(ctx, id)
		if err != nil || e != nil {
			t.Fatal(err, e)
		}
		for _, item := range []api.Item{v.Items[0], h.History.Items[0]} {
			ref := item.WorkerTool.ReadFile
			if (ref != nil) != allowed || ref != nil && ref.ID != "verified" {
				t.Fatal("invalid reference", ref)
			}
			if b, _ := json.Marshal(item); strings.Contains(string(b), "data/example.ts") {
				t.Fatal("private hint in JSON")
			}
		}
	}
	check(t.Context(), "local", true)
	check(t.Context(), "remote", false)
	check(api.WithSetupAccess(t.Context(), "web:owner"), "local", false)
	tool.Kind = "execute"
	check(t.Context(), "local", false)
	tool.Kind = "read"
	f.observation.Items[0].WorkerReadLocation = ""
	check(t.Context(), "local", false)
}

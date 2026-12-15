package tasks

import (
	"context"
	"errors"
	"fmt"
	"github.com/caelis-labs/caelis-bot/internal/testutil"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/botpolicy"
)

type fixtureRuntime struct {
	states                      map[string]api.WorkState
	starts, reports             int
	admit                       error
	unknownStart, unknownReport bool
	snapshot                    api.Snapshot
	lastStart                   api.WorkStart
	lastReport                  api.Submission
}

func newRuntime() *fixtureRuntime {
	return &fixtureRuntime{states: map[string]api.WorkState{}, snapshot: api.Snapshot{CanSend: true}}
}
func (f *fixtureRuntime) WorkAdmission(context.Context) error { return f.admit }
func (f *fixtureRuntime) WorkStates() []api.WorkState {
	out := []api.WorkState{}
	for _, s := range f.states {
		out = append(out, s)
	}
	return out
}
func (f *fixtureRuntime) StartWork(_ context.Context, in api.WorkStart) (api.Task, error) {
	f.starts++
	f.lastStart = in
	v := api.Task{ID: in.ID, Title: in.Title, Workspace: in.Workspace, Status: "working", Outcome: "accepted"}
	if f.unknownStart {
		v.Status = "unknown"
		v.Outcome = "unknown"
	}
	f.states[v.ID] = api.WorkState{Task: v, ExecutionKey: "native-turn-1"}
	if f.unknownStart {
		return v, errors.New("lost native receipt")
	}
	return v, nil
}
func (f *fixtureRuntime) ReadWork(_ context.Context, id string) (api.Task, error) {
	return f.states[id].Task, nil
}
func (f *fixtureRuntime) SendWork(_ context.Context, in api.TaskMessage) (api.Task, error) {
	s := f.states[in.ID]
	s.Task.Status = "working"
	s.Task.Outcome = "accepted"
	s.ExecutionKey = "native-turn-2"
	f.states[in.ID] = s
	return s.Task, nil
}
func (f *fixtureRuntime) StopWork(_ context.Context, id string) (api.Task, error) {
	s := f.states[id]
	s.StopRequested = true
	s.StopAcknowledged = true
	f.states[id] = s
	return s.Task, nil
}
func (f *fixtureRuntime) SubmitSystem(_ context.Context, in api.SystemMessage) (api.Receipt, error) {
	f.reports++
	f.lastReport = in.NativeInput()
	out := api.Receipt{ID: in.ID, Outcome: "accepted"}
	if f.unknownReport {
		out.Outcome = "unknown"
	}
	f.snapshot.LastReceipt = out
	return out, nil
}
func (f *fixtureRuntime) complete(id string) {
	s := f.states[id]
	s.Task.Status = "completed"
	s.Task.Result = "Synthetic result"
	f.states[id] = s
}
func (f *fixtureRuntime) Snapshot() api.Snapshot { return f.snapshot }
func openFixture(t *testing.T, root, provider string, f *fixtureRuntime) *Manager {
	t.Helper()
	m, e := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), provider, f, f, f.Snapshot)
	if e != nil {
		t.Fatal(e)
	}
	return m
}
func input(id string) api.TaskStart {
	return api.TaskStart{RequestID: id, Title: "Synthetic", Prompt: "Produce an artifact in the assigned workspace."}
}
func start(t *testing.T, m *Manager, id string) api.Task {
	t.Helper()
	v, e := m.StartTask(t.Context(), input(id))
	if e != nil {
		t.Fatal(e)
	}
	return v
}

func TestWorkerListStatusRequiresCurrentExecutionEvidence(t *testing.T) {
	f := &sharedOutputFixture{fixtureRuntime: newRuntime()}
	root := t.TempDir()
	m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	task := start(t, m, "original-request")
	first := f.states[task.ID]
	first.Task.Status, first.Activity = "completed", "idle"
	assertList := func(status string, current bool) {
		t.Helper()
		listed := m.ListTasks()
		if len(listed) != 1 || listed[0].Status != status || listed[0].StatusCurrent != current {
			t.Fatalf("want %s, current=%t, got %+v", status, current, listed)
		}
	}
	assertObservation := func(status string, current bool) {
		t.Helper()
		observed, err := m.ObserveTask(t.Context(), task.ID)
		if err != nil || observed.State.Task.Status != status || observed.State.Task.StatusCurrent != current {
			t.Fatalf("want observation %s, current=%t, got %+v (%v)", status, current, observed.State.Task, err)
		}
	}
	f.states[task.ID] = first
	assertList("completed", true)
	assertObservation("completed", true)
	m.markInflight(task.ID, true)
	assertList("completed", false)
	assertObservation("completed", false)
	m.markInflight(task.ID, false)
	next := first
	next.ExecutionKey, next.Activity = "native-turn-2", "active"
	next.Task.Status, next.Task.Outcome = "running", "unknown"
	f.states[task.ID] = next
	assertList("running", true)
	assertObservation("running", true)
	f.states[task.ID] = first
	assertList("running", false)
	assertObservation("completed", false)
	next.Activity, next.Task.Outcome, next.Task.Status = "idle", "accepted", "failed"
	f.states[task.ID] = next
	assertList("failed", true)
	next.Activity = ""
	f.states[task.ID] = next
	assertList("failed", false)
	assertObservation("failed", false)
	delete(f.states, task.ID)
	assertList("failed", false)
}

func TestSameProductPolicyForDifferentRuntimeAdapters(t *testing.T) {
	for _, provider := range []string{"codex", "generic-fixture"} {
		t.Run(provider, func(t *testing.T) {
			f := newRuntime()
			root := t.TempDir()
			m := openFixture(t, root, provider, f)
			f.admit = errors.New("no native user activation")
			if _, e := m.StartTask(t.Context(), input("unauthorized")); e == nil {
				t.Fatal("admission bypassed")
			}
			if _, e := os.Stat(filepath.Join(root, "Tasks")); !os.IsNotExist(e) {
				t.Fatal("allocated before admission")
			}
			f.admit = nil
			v := start(t, m, "first-request")
			if f.lastStart.Instructions != botpolicy.WorkerInstructions || f.lastStart.Workspace != v.Workspace {
				t.Fatal("host did not own role/workspace")
			}
			info, e := os.Stat(v.Workspace)
			if e != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0700) {
				t.Fatal("workspace not private", e)
			}
			if again := start(t, m, "first-request"); again.ID != v.ID || f.starts != 1 {
				t.Fatal("duplicate start")
			}
			different := input("first-request")
			different.Prompt = "Different assignment"
			if _, e = m.StartTask(t.Context(), different); e == nil {
				t.Fatal("conflicting request admitted")
			}
			for i := 1; i < 10; i++ {
				start(t, m, fmt.Sprintf("independent-%d", i))
			}
			page, e := m.QueryTasks(api.TaskQuery{})
			if e != nil || page.Running != 10 || f.starts != 10 {
				t.Fatal(page, e)
			}
			if _, e = m.ReadTask(t.Context(), "native-foreign-id"); e == nil {
				t.Fatal("foreign task admitted")
			}
		})
	}
}
func TestUnknownCreationPersistsWithoutRedispatch(t *testing.T) {
	root := t.TempDir()
	f := newRuntime()
	f.unknownStart = true
	m := openFixture(t, root, "fixture", f)
	var started []api.Task
	m.ObserveStarts(func(task api.Task) { started = append(started, task) })
	v, e := m.StartTask(t.Context(), input("uncertain-request"))
	if e == nil || v.Outcome != "unknown" || len(started) != 1 || started[0].Status != "unknown" {
		t.Fatal(v, e)
	}
	m = openFixture(t, root, "fixture", f)
	original, err := m.ReadTaskRequest(t.Context(), "uncertain-request")
	if original.ID != v.ID || original.Outcome != "unknown" || f.starts != 1 {
		t.Fatal("original receipt changed or was redispatched", original, err, f.starts)
	}
	if same, err := m.StartTask(t.Context(), input("uncertain-request")); err != nil || same.ID != v.ID || f.starts != 1 {
		t.Fatal("uncertain create replayed", same, err)
	}
}

func TestStartPresentationOnceWithTitleFallback(t *testing.T) {
	m := openFixture(t, t.TempDir(), "fixture", newRuntime())
	var started []api.Task
	m.ObserveStarts(func(task api.Task) { started = append(started, task) })
	in := api.TaskStart{RequestID: "visible-start", Prompt: "检查中文😀任务\n后续说明"}
	first, err := m.StartTask(t.Context(), in)
	if err != nil || first.Title != "检查中文😀任务" || len(started) != 1 || started[0].ID != first.ID || started[0].Status != "working" {
		t.Fatal(first, started, err)
	}
	if _, err := m.StartTask(t.Context(), in); err != nil || len(started) != 1 {
		t.Fatal("stable request emitted duplicate start", started, err)
	}
	long := "😀" + strings.Repeat("中", 80)
	if title := taskDisplayTitle("", long); len(title) > 160 || !strings.HasSuffix(title, "…") {
		t.Fatal(title)
	}
}

func TestStartPresentationKeepsOriginalInvocationContext(t *testing.T) {
	m := openFixture(t, t.TempDir(), "fixture", newRuntime())
	want := api.ToolInvocation{Provider: "codex", CallID: "native-call", Session: "resident", Turn: "native-turn", TurnKey: "projected-turn"}
	var got api.ToolInvocation
	m.ObserveStartsWithContext(func(ctx context.Context, _ api.Task) {
		got, _ = api.ToolInvocationFromContext(ctx)
	})
	if _, err := m.StartTask(api.WithToolInvocation(t.Context(), want), input("context-start")); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("source invocation lost: got=%#v want=%#v", got, want)
	}
}
func TestReportPersistsAndUnknownDeliveryNeverReplays(t *testing.T) {
	root := t.TempDir()
	f := newRuntime()
	m := openFixture(t, root, "fixture", f)
	v := start(t, m, "report-request")
	f.complete(v.ID)
	f.unknownReport = true
	if e := m.DeliverTaskReport(t.Context()); e != nil {
		t.Fatal(e)
	}
	id := f.snapshot.LastReceipt.ID
	if f.lastReport.ID != id || f.lastReport.Text != (api.SystemMessage{Source: api.SystemWorkerResult, Text: fmt.Sprintf("Task %s is completed.", v.ID)}).NativeInput().Text {
		t.Fatal("completion notice lost exact handle or state", f.lastReport)
	}
	m = openFixture(t, root, "fixture", f)
	for range 3 {
		if e := m.DeliverTaskReport(t.Context()); e != nil {
			t.Fatal(e)
		}
	}
	if f.reports != 1 {
		t.Fatal("unknown delivery replayed")
	}
	f.snapshot.LastReceipt = api.Receipt{ID: id, Outcome: "accepted"}
	if e := m.DeliverTaskReport(t.Context()); e != nil {
		t.Fatal(e)
	}
	if m.state.Records[v.ID].ReportState != "delivered" || f.reports != 1 {
		t.Fatal("receipt not reconciled")
	}
}
func TestReadAndStopSuppressReportsButNewTurnReportsOnce(t *testing.T) {
	f := newRuntime()
	m := openFixture(t, t.TempDir(), "fixture", f)
	v := start(t, m, "read-request")
	f.complete(v.ID)
	if _, e := m.ReadTask(t.Context(), v.ID); e != nil {
		t.Fatal(e)
	}
	if e := m.DeliverTaskReport(t.Context()); e != nil {
		t.Fatal(e)
	}
	if f.reports != 0 {
		t.Fatal("observed result reported again")
	}
	if _, e := m.SendTask(t.Context(), api.TaskMessage{ID: v.ID, RequestID: "new-request", Prompt: "Continue."}); e != nil {
		t.Fatal(e)
	}
	f.complete(v.ID)
	if e := m.DeliverTaskReport(t.Context()); e != nil {
		t.Fatal(e)
	}
	if e := m.DeliverTaskReport(t.Context()); e != nil {
		t.Fatal(e)
	}
	if f.reports != 1 {
		t.Fatal("new native generation not reported once")
	}
	if got := m.TaskForReportID(f.lastReport.ID); got != v.ID || m.TaskForReportID("unknown-report") != "" {
		t.Fatal("report receipt lost exact task source", got)
	}
	other := start(t, m, "stop-request")
	if _, e := m.StopTask(t.Context(), other.ID); e != nil {
		t.Fatal(e)
	}
	stopped := f.states[other.ID]
	stopped.Task.Status = "interrupted"
	f.states[other.ID] = stopped
	_ = m.DeliverTaskReport(t.Context())
	if f.reports != 1 {
		t.Fatal("stopped task woke secretary")
	}
}

func TestLatePreviousExecutionCannotReplaceResultOrRepeatNotice(t *testing.T) {
	root := t.TempDir()
	f := newRuntime()
	m := openFixture(t, root, "fixture", f)
	v := start(t, m, "generation-report-start")
	f.complete(v.ID)
	if err := m.DeliverTaskReport(t.Context()); err != nil {
		t.Fatal(err)
	}
	firstID := f.lastReport.ID
	if firstID == "" || f.reports != 1 {
		t.Fatal("first generation was not reported")
	}
	if _, err := m.SendTask(t.Context(), api.TaskMessage{ID: v.ID, RequestID: "generation-report-next", Prompt: "Produce B"}); err != nil {
		t.Fatal(err)
	}
	stateB := f.states[v.ID]
	if stateB.ExecutionKey == "native-turn-1" {
		t.Fatal("fixture did not advance execution")
	}
	if page, err := m.QueryTasks(api.TaskQuery{}); err != nil || page.Running != 1 {
		t.Fatal("old completion remained active while B worked", page, err)
	}
	f.complete(v.ID)
	stateB = f.states[v.ID]
	stateB.Task.Result = "result B"
	f.states[v.ID] = stateB
	if err := m.DeliverTaskReport(t.Context()); err != nil {
		t.Fatal(err)
	}
	secondID := f.lastReport.ID
	if secondID == firstID || f.reports != 2 {
		t.Fatal("B notice missing or reused old receipt", firstID, secondID, f.reports)
	}
	lateA := stateB
	lateA.ExecutionKey = "native-turn-1"
	lateA.Task.Result = "result A"
	f.states[v.ID] = lateA
	m = openFixture(t, root, "fixture", f)
	view, err := m.ReadTask(t.Context(), v.ID)
	if err != nil || view.Result != "result B" || view.Status != "completed" {
		t.Fatal("late A replaced persisted B after restart", view, err)
	}
	if err := m.DeliverTaskReport(t.Context()); err != nil || f.reports != 2 {
		t.Fatal("late A resent completion", err, f.reports)
	}
	ids := m.HostReportIDs()
	if !slices.Contains(ids, firstID) || !slices.Contains(ids, secondID) {
		t.Fatal("historical report receipts were discarded", firstID, secondID, ids, m.state.Records[v.ID].PreviousReports)
	}
}

func TestSupersededUnknownNoticeKeepsOriginalReceiptWithoutReplay(t *testing.T) {
	root := t.TempDir()
	f := newRuntime()
	m := openFixture(t, root, "fixture", f)
	v := start(t, m, "unknown-report-generation-a")
	f.complete(v.ID)
	f.unknownReport = true
	if err := m.DeliverTaskReport(t.Context()); err != nil || f.reports != 1 {
		t.Fatal("A notice was not attempted once", err, f.reports)
	}
	firstID := f.lastReport.ID
	if _, err := m.SendTask(t.Context(), api.TaskMessage{ID: v.ID, RequestID: "unknown-report-generation-b", Prompt: "Continue B"}); err != nil {
		t.Fatal(err)
	}
	m = openFixture(t, root, "fixture", f)
	if err := m.DeliverTaskReport(t.Context()); err != nil || f.reports != 1 {
		t.Fatal("unknown A notice was replayed after B", err, f.reports)
	}
	if reports := m.state.Records[v.ID].PreviousReports; len(reports) != 1 || reports[0].ID != firstID || reports[0].State != "dispatching" {
		t.Fatal("original unknown receipt lost", reports)
	}
	f.snapshot.LastReceipt = api.Receipt{ID: firstID, Outcome: "accepted"}
	if err := m.DeliverTaskReport(t.Context()); err != nil || f.reports != 1 {
		t.Fatal("receipt reconciliation redispatched A", err, f.reports)
	}
	if reports := m.state.Records[v.ID].PreviousReports; reports[0].State != "delivered" {
		t.Fatal("accepted original receipt not reconciled", reports)
	}
}
func TestFailedPersistenceCannotDispatchAndIsRetried(t *testing.T) {
	f := newRuntime()
	m := openFixture(t, t.TempDir(), "fixture", f)
	blocked := input("blocked-request")
	m.write = func() error {
		if m.state.Records[m.startTaskID(blocked)] != nil {
			return os.ErrPermission
		}
		return m.save()
	}
	refused, e := m.StartTask(t.Context(), blocked)
	var rejection *api.WorkMessageRejection
	if !errors.As(e, &rejection) || rejection.Code != "task_persistence_failed" ||
		!errors.Is(e, os.ErrPermission) || refused.ID != "" || refused.Outcome != "rejected" || f.starts != 0 {
		t.Fatal("undispatched persistence failure did not preserve its cause", refused, e, f.starts)
	}
	m.write = m.save
	v := start(t, m, "valid-request")
	f.complete(v.ID)
	m.write = func() error { return os.ErrPermission }
	if e := m.DeliverTaskReport(t.Context()); e == nil || f.reports != 0 {
		t.Fatal("reported before persistence")
	}
	if e := m.DeliverTaskReport(t.Context()); e == nil || f.reports != 0 {
		t.Fatal("dirty in-memory state bypassed retry")
	}
	m.write = m.save
	if e := m.DeliverTaskReport(t.Context()); e != nil || f.reports != 1 {
		t.Fatal("could not recover persistence", e)
	}
}
func TestNativeReportImportAndLegacyRequestDoNotDuplicate(t *testing.T) {
	root := t.TempDir()
	f := newRuntime()
	in := input("legacy-request")
	id := "task-" + hash(in.RequestID)
	f.states[id] = api.WorkState{Task: api.Task{ID: id, Status: "completed", Outcome: "accepted"}, ExecutionKey: "old-generation", PreviousReportID: "old-report-id", PreviousReportState: "delivered", StartFingerprint: hash(in.Title, in.Prompt)}
	m := openFixture(t, root, "codex", f)
	if v := start(t, m, in.RequestID); v.ID != id || f.starts != 0 {
		t.Fatal("legacy request recreated")
	}
	if e := m.DeliverTaskReport(t.Context()); e != nil || f.reports != 0 {
		t.Fatal("legacy completion redelivered", e)
	}
}
func TestProviderSwitchPreservesLedgerWithoutAdoptingWork(t *testing.T) {
	root := t.TempDir()
	a := newRuntime()
	ma := openFixture(t, root, "a", a)
	v := start(t, ma, "same-request")
	b := newRuntime()
	mb := openFixture(t, root, "b", b)
	other := start(t, mb, "same-request")
	if v.ID == other.ID || len(mb.ListTasks()) != 1 {
		t.Fatal("provider identity collision")
	}
	if _, e := mb.ReadTask(t.Context(), v.ID); e == nil {
		t.Fatal("foreign runtime task used")
	}
	ma = openFixture(t, root, "a", a)
	if len(ma.state.Records) != 2 || len(ma.ListTasks()) != 1 {
		t.Fatal("switch lost product records")
	}
}
func TestWorkspaceNeverAdoptsExistingOrSymlinkDirectory(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Tasks")
	if _, e := prepareWorkspace(root, "one"); e != nil {
		t.Fatal(e)
	}
	if _, e := prepareWorkspace(root, "one"); e == nil {
		t.Fatal("adopted existing directory")
	}
	link := filepath.Join(t.TempDir(), "redirect")
	if e := testutil.Redirect(t.TempDir(), link); e != nil {
		t.Fatal(e)
	}
	if _, e := prepareWorkspace(link, "two"); e == nil {
		t.Fatal("followed symlink")
	}
}

func (f *fixtureRuntime) SystemReceipt(id string) api.Receipt {
	if f.snapshot.LastReceipt.ID == id {
		return f.snapshot.LastReceipt
	}
	return api.Receipt{ID: id, Outcome: "unknown"}
}

type workbenchStopFixture struct {
	*fixtureRuntime
	stops []api.WorkStop
}

func (f *workbenchStopFixture) StopWorkRequest(ctx context.Context, in api.WorkStop) (api.Task, error) {
	f.stops = append(f.stops, in)
	return f.StopWork(ctx, in.ID)
}

func TestWorkbenchStopRejectsAnEarlierExecutionWithoutDispatch(t *testing.T) {
	base := newRuntime()
	f := &workbenchStopFixture{fixtureRuntime: base}
	root := t.TempDir()
	m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "fixture", f, base, base.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	task := start(t, m, "original-first-task")
	first := api.WorkerStopToken(base.states[task.ID])
	original := base.states[task.ID]
	for _, other := range []string{"unowned", "wrong-machine", "completed"} {
		state := original
		switch other {
		case "unowned":
			state.Task.ID = "foreign-task"
		case "wrong-machine":
			state.Task.Machine = "foreign-peer"
		case "completed":
			state.Task.Status = "completed"
			state.Activity = "idle"
		}
		base.states[state.Task.ID] = state
		token := api.WorkerStopTokenFor(state.Task.ID, state.StopExecutionKey, state.ExecutionKey)
		if _, err := m.StopTaskAt(t.Context(), state.Task.ID, token); err == nil || len(f.stops) != 0 {
			t.Fatal("stop crossed authority", other)
		}
		delete(base.states, state.Task.ID)
	}
	base.states[task.ID] = original
	base.complete(task.ID)
	in := api.TaskMessage{ID: task.ID, RequestID: "new-human-continuation", Prompt: "Continue"}
	if _, err = m.SendTask(api.WithWorkerUserMessage(t.Context(), in), in); err != nil {
		t.Fatal(err)
	}
	second := api.WorkerStopToken(base.states[task.ID])
	if first == "" || second == "" || first == second {
		t.Fatal("invalid execution fixture")
	}
	if got, err := m.StopTaskAt(t.Context(), task.ID, first); err == nil || got.Outcome != "rejected" || len(f.stops) != 0 {
		t.Fatalf("stale click reached native owner: %+v %v, calls %d", got, err, len(f.stops))
	}
	if _, err := m.StopTaskAt(t.Context(), task.ID, second); err != nil || len(f.stops) != 1 || f.stops[0].ExecutionKey != "native-turn-2" {
		t.Fatalf("current stop did not use the original execution: %+v %v", f.stops, err)
	}
}

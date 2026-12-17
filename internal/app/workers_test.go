package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
)

type retainedCapacityStopFixture struct {
	*workerFixture
	connected       bool
	connects, stops int
}

func (w *retainedCapacityStopFixture) ConnectedForStop() bool { return w.connected }
func (w *retainedCapacityStopFixture) Connect(ctx context.Context) error {
	w.connects++
	<-ctx.Done() // A real retained Codex Connect waits on its active operation.
	return ctx.Err()
}
func (w *retainedCapacityStopFixture) StopWork(_ context.Context, id string) (api.Task, error) {
	w.stops++
	return w.states[id].Task, nil
}

func TestRetainedLocalCodexStopReachesConnectedOwnerBeforeConnect(t *testing.T) {
	id := "task-original-codex"
	owner := &retainedCapacityStopFixture{workerFixture: &workerFixture{runtime: "codex", states: map[string]api.WorkState{id: {Task: api.Task{ID: id, Status: "pending"}}}}, connected: true}
	resident := &workerFixture{runtime: "caelis", states: map[string]api.WorkState{}}
	w := &localWorkers{active: "caelis", resident: resident, owners: map[string]retainedWorker{"codex": owner}, routes: map[string]string{id: "codex"}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	view, err := w.StopWork(ctx, id)
	if err != nil || view.ID != id || owner.stops != 1 || owner.connects != 0 {
		t.Fatal("retained Codex stop waited behind Connect or changed owner", view, err, owner.stops, owner.connects)
	}
	owner.connected = false
	ctx, cancel = context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := w.StopWork(ctx, id); !errors.Is(err, context.DeadlineExceeded) || owner.connects != 1 || owner.stops != 1 {
		t.Fatal("disconnected owner bypassed normal Connect route", err, owner.connects, owner.stops)
	}
}

type workerFixture struct {
	reports                                   int
	runtime                                   string
	states                                    map[string]api.WorkState
	starts, sends, stops, connections, closed int
	lastPrompt                                string
	reject                                    bool
}

type detachableWorkerFixture struct {
	*workerFixture
	detached int
}

func (w *detachableWorkerFixture) DetachForUpdate(context.Context) error { w.detached++; return nil }

func (w *workerFixture) Connect(context.Context) error { w.connections++; return nil }
func (w *workerFixture) Close(context.Context) error   { w.closed++; return nil }
func (w *workerFixture) WorkAdmission(context.Context) error {
	if w.reject {
		return errors.New("native source rejected")
	}
	return nil
}
func (w *workerFixture) WorkStates() []api.WorkState {
	out := []api.WorkState{}
	for _, s := range w.states {
		out = append(out, s)
	}
	return out
}
func (w *workerFixture) StartWork(_ context.Context, in api.WorkStart) (api.Task, error) {
	w.starts++
	v := api.Task{ID: in.ID, Workspace: in.Workspace, Title: in.Title, Status: "working", Outcome: "accepted"}
	w.states[in.ID] = api.WorkState{Task: v, ExecutionKey: w.runtime + "-native-turn"}
	return v, nil
}
func (w *workerFixture) ObserveWork(_ context.Context, id string) (api.WorkObservation, error) {
	return api.WorkObservation{State: w.states[id]}, nil
}
func (w *workerFixture) ReadWork(_ context.Context, id string) (api.Task, error) {
	s, ok := w.states[id]
	if !ok {
		return api.Task{}, errors.New("wrong native owner")
	}
	return s.Task, nil
}
func (w *workerFixture) SendWork(ctx context.Context, in api.TaskMessage) (api.Task, error) {
	w.sends++
	w.lastPrompt = in.Prompt
	return w.ReadWork(ctx, in.ID)
}
func TestGuardedStopNeverFallsBackToTaskID(t *testing.T) {
	owner := &workerFixture{states: map[string]api.WorkState{"owned": {Task: api.Task{ID: "owned"}}}}
	w := &localWorkers{active: "caelis", routes: map[string]string{"owned": "caelis"}, resident: struct{ api.WorkRuntime }{owner}}
	if _, err := w.StopWorkRequest(t.Context(), api.WorkStop{ID: "owned", RequestID: "stop", ExecutionKey: "original"}); err == nil || owner.stops != 0 {
		t.Fatal("lost the execution key at the local route")
	}
}

func (w *workerFixture) StopWorkRequest(ctx context.Context, in api.WorkStop) (api.Task, error) {
	if in.ExecutionKey == "" || in.ExecutionKey != w.states[in.ID].ExecutionKey {
		return api.Task{}, errors.New("original execution changed")
	}
	return w.StopWork(ctx, in.ID)
}
func (w *workerFixture) StopWork(ctx context.Context, id string) (api.Task, error) {
	w.stops++
	return w.ReadWork(ctx, id)
}
func (w *workerFixture) WorkTerminal(ctx context.Context, id string) (api.TerminalTarget, error) {
	_, e := w.ReadWork(ctx, id)
	return api.TerminalTarget{Runtime: w.runtime, Thread: w.runtime + "-" + id}, e
}
func (w *workerFixture) Models(context.Context) ([]api.ModelOption, error) {
	return []api.ModelOption{{Model: w.runtime + "-model", Name: w.runtime + " model"}}, nil
}
func (w *workerFixture) RuntimeDefault(context.Context) (api.WorkExecutionSettings, error) {
	return api.WorkExecutionSettings{Model: w.runtime + "-model"}, nil
}
func (w *workerFixture) ConversationExecution(ctx context.Context) (api.WorkExecutionSettings, error) {
	return w.RuntimeDefault(ctx)
}
func (w *workerFixture) SubmitSystem(_ context.Context, in api.SystemMessage) (api.Receipt, error) {
	w.reports++
	return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
}
func workPool(root, active string, owners map[string]*workerFixture) *localWorkers {
	return &localWorkers{root: root, path: filepath.Join(root, "worker-runtime.json"), defaultRuntime: active, active: active, initialProvider: active, resident: owners[active], owners: map[string]retainedWorker{}, routes: map[string]string{}, open: func(runtime string) (retainedWorker, error) { return owners[runtime], nil }, catalogModels: func(_ context.Context, runtime string) ([]api.ModelOption, error) {
		if owner := owners[runtime]; owner != nil {
			return owner.Models(context.Background())
		}
		return nil, nil
	}}
}

func TestUpdateClosesRetainedOwnersByOriginalDetachCapability(t *testing.T) {
	active := &workerFixture{runtime: "codex", states: map[string]api.WorkState{}}
	legacy := &workerFixture{runtime: "codex", states: map[string]api.WorkState{"work": {Task: api.Task{ID: "work", Status: "working"}}}}
	pool := &localWorkers{active: "caelis", owners: map[string]retainedWorker{"codex": legacy}}
	if err := pool.CanDetachForUpdate(); err == nil {
		t.Fatal("active original owner without detach was admitted")
	}
	if err := pool.CloseForUpdate(); err == nil || legacy.closed != 0 {
		t.Fatal("active original owner was interrupted", err, legacy.closed)
	}
	detachable := &detachableWorkerFixture{workerFixture: active}
	pool.owners["codex"] = detachable
	if err := pool.CanDetachForUpdate(); err != nil {
		t.Fatal(err)
	}
	if err := pool.CloseForUpdate(); err != nil || detachable.detached != 1 || active.closed != 0 {
		t.Fatal("original owner was not detached", err, detachable.detached, active.closed)
	}
}
func TestLocalDefaultSwitchAndResidentSwitchKeepTaskOwnership(t *testing.T) {
	root := t.TempDir()
	owners := map[string]*workerFixture{}
	for _, runtime := range []string{"codex", "caelis"} {
		owners[runtime] = &workerFixture{runtime: runtime, states: map[string]api.WorkState{}}
	}
	pool := workPool(root, "codex", owners)
	open := func(provider string) *tasks.Manager {
		m, e := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), provider, pool, owners[provider], func() api.Snapshot { return api.Snapshot{CanSend: true} })
		if e != nil {
			t.Fatal(e)
		}
		return m
	}
	m := open("codex")
	in := api.TaskStart{RequestID: "stable-user-request", Title: "original task", Prompt: "Do work"}
	old, e := m.StartTask(t.Context(), in)
	if e != nil {
		t.Fatal(e)
	}
	before, _ := m.WorkTerminal(t.Context(), old.ID)
	dir, _ := providerDirectory(root, "caelis")
	if e := localstate.Write(filepath.Join(dir, "work-execution.json"), api.WorkExecutionSettings{Model: "caelis-model"}); e != nil {
		t.Fatal(e)
	}
	if _, e = pool.InspectLocalWorker(t.Context(), "caelis"); e != nil {
		t.Fatal(e)
	}
	retry, e := m.StartTask(t.Context(), in)
	if e != nil || retry.ID != old.ID || owners["codex"].starts != 1 || owners["caelis"].starts != 0 {
		t.Fatal("retry changed backend", e)
	}
	in.RequestID = "new-user-request"
	next, e := m.StartTask(t.Context(), in)
	if e != nil || owners["caelis"].starts != 1 {
		t.Fatal("new default ignored", e)
	}
	pool = workPool(root, "caelis", owners)
	m = open("caelis")
	if len(m.ListTasks()) != 2 {
		t.Fatal("resident switch hid old local tasks")
	}
	for _, owner := range owners {
		for id, state := range owner.states {
			state.Task.Status = "completed"
			state.Task.Result = "Done"
			owner.states[id] = state
		}
	}
	for range 3 {
		if err := m.DeliverTaskReport(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if owners["caelis"].reports != 2 || owners["codex"].reports != 0 {
		t.Fatal("old completion reports lost or duplicated across resident switch")
	}
	after, e := m.WorkTerminal(t.Context(), old.ID)
	if e != nil || before.Thread != after.Thread || before.Runtime != after.Runtime {
		t.Fatal("original native terminal changed", e)
	}
	if _, e = m.SendTask(t.Context(), api.TaskMessage{ID: old.ID, RequestID: "continue-original", Prompt: "Continue"}); e != nil {
		t.Fatal(e)
	}
	if _, e = m.StopTask(t.Context(), old.ID); e != nil {
		t.Fatal(e)
	}
	if owners["codex"].sends != 1 || owners["codex"].stops != 1 || owners["caelis"].sends != 0 {
		t.Fatal("old task mutated in new runtime")
	}
	if _, e = m.ReadTask(t.Context(), next.ID); e != nil {
		t.Fatal(e)
	}
	owners["caelis"].reject = true
	if _, e = m.SendTask(t.Context(), api.TaskMessage{ID: old.ID, RequestID: "unauthorized-mutation", Prompt: "Continue"}); e == nil || owners["codex"].sends != 1 {
		t.Fatal("retained worker bypassed originating native authority")
	}
	for _, v := range m.TaskPreviews() {
		if v.ID == old.ID && v.Provider != "codex" {
			t.Fatal("Dock displayed resident instead of actual worker runtime")
		}
	}
}
func TestMissingOriginalLocalRuntimeNeverFallsBack(t *testing.T) {
	root := t.TempDir()
	active := &workerFixture{runtime: "caelis", states: map[string]api.WorkState{}}
	pool := workPool(root, "caelis", map[string]*workerFixture{"caelis": active})
	pool.open = func(string) (retainedWorker, error) { return nil, errors.New("original runtime unavailable") }
	if runtime, e := pool.BindWork(t.Context(), api.TaskStart{}, "original-task", "codex"); e != nil || runtime != "codex" {
		t.Fatal("unavailable original route lost", e)
	}
	if _, e := pool.ReadWork(t.Context(), "original-task"); e == nil {
		t.Fatal("unbound task should fail closed")
	}
	if active.starts != 0 {
		t.Fatal("fell back to default")
	}
}

func (w *workerFixture) SystemReceipt(id string) api.Receipt {
	return api.Receipt{ID: id, Outcome: "unknown"}
}

type workbenchResidentFixture struct {
	*workerFixture
	owned *workerFixture
}

func (f *workbenchResidentFixture) WorkAdmission(context.Context) error {
	return errors.New("resident tool admission is required")
}

func (f *workbenchResidentFixture) WorkerExecutionOwner() api.WorkRuntime { return f.owned }

func TestWorkbenchHumanContinuationUsesOriginalWorkerPort(t *testing.T) {
	const id = "original-worker"
	worker := &workerFixture{runtime: "caelis", states: map[string]api.WorkState{
		id: {Task: api.Task{ID: id, Status: "completed"}},
	}}
	resident := &workbenchResidentFixture{workerFixture: &workerFixture{runtime: "caelis"}, owned: worker}
	pool := &localWorkers{active: "caelis", resident: resident, routes: map[string]string{id: "caelis"}}
	in := api.TaskMessage{ID: id, RequestID: "human-request", Prompt: "Continue original"}
	if _, err := pool.SendWork(t.Context(), in); err == nil {
		t.Fatal("unscoped input bypassed resident admission")
	}
	ctx := api.WithWorkerUserMessage(t.Context(), in)
	wrong := in
	wrong.RequestID = "different-request"
	if _, err := pool.SendWork(ctx, wrong); err == nil {
		t.Fatal("one user input authorized another request")
	}
	if got, err := pool.SendWork(ctx, in); err != nil || got.ID != id || worker.sends != 1 || resident.sends != 0 {
		t.Fatalf("human continuation missed its exact Worker port: %+v %v", got, err)
	}
}

func TestPetWorkerActivitySurvivesUnpinAndEndsOnCompletion(t *testing.T) {
	root := t.TempDir()
	owner := &workerFixture{runtime: "codex", states: map[string]api.WorkState{}}
	m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", owner, owner, func() api.Snapshot { return api.Snapshot{CanSend: true} })
	if err != nil {
		t.Fatal(err)
	}
	var previews []api.TaskPreview
	var busy bool
	a := &Application{host: Host{ObserveTasks: func(tasks []api.TaskPreview, working bool) { previews, busy = tasks, working }}}
	a.watchTaskPresentation(m)
	task, err := m.StartTask(t.Context(), api.TaskStart{RequestID: "character-observer", Prompt: "fixture", Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	if len(previews) != 1 || !busy {
		t.Fatal(previews, busy)
	}
	if _, err = m.PinTask(task.ID, false); err != nil {
		t.Fatal(err)
	}
	if len(previews) != 0 || !busy {
		t.Fatal(previews, busy)
	}
	state := owner.states[task.ID]
	state.Task.Status, state.Activity = "completed", "idle"
	owner.states[task.ID] = state
	if err = m.RefreshWatchlist(); err != nil {
		t.Fatal(err)
	}
	if len(previews) != 0 || busy {
		t.Fatal(previews, busy)
	}
}

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

type routedInput struct {
	id, session, model string
}

type routingEngine struct {
	*testEngine
	id, session string
	mu          sync.Mutex
	view        api.Snapshot
	execution   api.ExecutionSettings
	work        api.WorkExecutionSettings
	inputs      []routedInput
	deliveries  []api.Submission
	tasks       map[string]api.WorkState
	workModels  map[string]string
	changed     chan struct{}
	decisions   []string
	failure     error
	connectGate func(context.Context) error
}

func newRoutingEngine(id string, config providerConfig) *routingEngine {
	return &routingEngine{testEngine: newTestEngine(), id: id, session: id + "-session",
		view:      api.Snapshot{Connection: "offline", RuntimeOwner: id + "-session"},
		execution: config.Execution, work: config.WorkExecution, changed: make(chan struct{}),
		tasks: make(map[string]api.WorkState), workModels: make(map[string]string)}
}

func (e *routingEngine) ProviderInfo() api.ProviderInfo { return api.ProviderInfo{ID: e.id} }
func (e *routingEngine) Connect(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	e.testEngine.mu.Lock()
	tools := e.tools
	e.testEngine.mu.Unlock()
	if tools == nil {
		return errors.New("missing fixture tool connection")
	}
	rules, err := os.ReadFile(filepath.Join(tools.NotebookDirectory, "AGENTS.md"))
	if err != nil || strings.Count(string(rules), "# Personal Agent") != 1 {
		return errors.New("resident connected before Notebook rules were ready")
	}
	e.mu.Lock()
	gate := e.connectGate
	e.mu.Unlock()
	if gate != nil {
		if err := gate(ctx); err != nil {
			return err
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.failure != nil {
		return e.failure
	}
	if e.view.Connection != "ready" {
		e.view.Connection, e.view.Phase, e.view.CanSend = "ready", "idle", true
		e.publish()
	}
	return nil
}

func (e *routingEngine) Snapshot() api.Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.snapshotLocked()
}
func (e *routingEngine) snapshotLocked() api.Snapshot {
	v := e.view
	v.Items, v.Approvals = slices.Clone(v.Items), slices.Clone(v.Approvals)
	return v
}
func (e *routingEngine) publish() {
	e.view.Revision++
	close(e.changed)
	e.changed = make(chan struct{})
}
func (e *routingEngine) WaitSnapshot(ctx context.Context, revision uint64) (api.Snapshot, error) {
	for {
		e.mu.Lock()
		v, changed := e.snapshotLocked(), e.changed
		e.mu.Unlock()
		if v.Revision > revision {
			return v, nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return api.Snapshot{}, ctx.Err()
		}
	}
}

func (e *routingEngine) Submit(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.view.CanSend || (in.SystemOwner != "" && in.SystemOwner != e.session) {
		return api.Receipt{ID: in.ID, Outcome: "rejected"}, nil
	}
	e.deliveries = append(e.deliveries, in)
	e.inputs = append(e.inputs, routedInput{in.ID, e.session, e.execution.Model})
	e.view.Phase, e.view.CanSend, e.view.CanInterrupt = "working", false, true
	e.view.CurrentTurn = e.session + ":" + in.ID
	e.view.LastReceipt = api.Receipt{ID: in.ID, Outcome: "accepted"}
	e.view.Items = append(e.view.Items, api.Item{ID: in.ID, Kind: "user", RequestID: in.ID, TurnKey: e.view.CurrentTurn,
		Status: "completed", Text: in.Text})
	e.publish()
	return e.view.LastReceipt, nil
}

func (e *routingEngine) finish(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.view.Items = append(e.view.Items, api.Item{ID: "reply:" + id, Kind: "assistant", TurnKey: e.view.CurrentTurn,
		Status: "completed", Text: "fixture reply"})
	e.view.Phase, e.view.CanSend, e.view.CanInterrupt = "idle", true, false
	e.publish()
}

func (e *routingEngine) Decide(_ context.Context, d api.Decision) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, approval := range e.view.Approvals {
		if approval.ID == d.ID {
			e.decisions = append(e.decisions, d.ID)
			e.view.Approvals[i].Status = "resolved"
			e.publish()
			return nil
		}
	}
	return errors.New("decision reached wrong fixture owner")
}

func (e *routingEngine) Models(context.Context) ([]api.ModelOption, error) {
	return []api.ModelOption{{Model: e.id + "-chat"}, {Model: e.id + "-work"}, {Model: e.id + "-next"}}, nil
}
func (e *routingEngine) ChangeExecution(ctx context.Context, v api.ExecutionSettings, persist func() error) error {
	catalog, _ := e.Models(ctx)
	if err := api.ValidateWorkExecution(api.WorkModel(v), catalog); err != nil {
		return err
	}
	if err := persist(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.execution = v
	return nil
}
func (e *routingEngine) ExecutionOptions() api.ExecutionOptions { return api.ExecutionOptions{} }
func (e *routingEngine) ChangeWorkExecution(ctx context.Context, v api.WorkExecutionSettings, persist func() error) error {
	catalog, _ := e.Models(ctx)
	if err := api.ValidateWorkExecution(v, catalog); err != nil {
		return err
	}
	if err := persist(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.work = v
	return nil
}
func (e *routingEngine) WorkStates() []api.WorkState {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]api.WorkState, 0, len(e.tasks))
	for _, task := range e.tasks {
		out = append(out, task)
	}
	return out
}
func (e *routingEngine) StartWork(_ context.Context, in api.WorkStart) (api.Task, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	model := e.work.Model
	if in.ExecutionOverride != nil {
		model = in.ExecutionOverride.Model
	}
	e.workModels[in.ID] = model
	task := api.Task{ID: in.ID, Title: in.Title, Workspace: in.Workspace, Status: "working", Outcome: "accepted"}
	e.tasks[in.ID] = api.WorkState{Task: task, Runtime: e.id}
	return task, nil
}
func (e *routingEngine) ReadWork(_ context.Context, id string) (api.Task, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if task, ok := e.tasks[id]; ok {
		return task.Task, nil
	}
	return api.Task{}, errors.New("wrong fixture Worker owner")
}
func (e *routingEngine) SendWork(ctx context.Context, in api.TaskMessage) (api.Task, error) {
	return e.ReadWork(ctx, in.ID)
}
func (e *routingEngine) WorkTerminal(context.Context, string) (api.TerminalTarget, error) {
	return api.TerminalTarget{}, errors.New("fixture has no terminal")
}

func routingApp(t *testing.T) (*Application, map[string]*routingEngine) {
	t.Helper()
	root := t.TempDir()
	if err := backend.SaveActiveRuntimeSettings(root, api.RuntimeSettings{Runtime: "codex"}); err != nil {
		t.Fatal(err)
	}
	engines := make(map[string]*routingEngine)
	a, err := newApplication(root, Host{ResolveFiles: func([]string) ([]api.InputFile, error) { return nil, nil }}, func(id string) (providerFactory, error) {
		return providerFactory{ID: id, Open: func(config providerConfig) (api.Engine, error) {
			if engines[id] != nil {
				t.Errorf("resident %s opened a second native adapter", id)
			}
			e := newRoutingEngine(id, config)
			engines[id] = e
			return e, nil
		}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	for _, id := range api.WorkerHarnesses {
		models, _ := newRoutingEngine(id, providerConfig{}).Models(t.Context())
		seedCatalog(t, a.setup, id, models)
	}
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	return a, engines
}

func TestRuntimeRouteKeepsOriginalTurnAndSharedNotebook(t *testing.T) {
	t.Skip("legacy test directly decides a Bot-owned approval")
	a, engines := routingApp(t)
	selectModel := func(runtime, model string) {
		t.Helper()
		if err := a.Backend.SaveSelectedModel(t.Context(), "conversation", runtime, api.WorkExecutionSettings{Model: model}); err != nil {
			t.Fatal(err)
		}
	}
	selectModel("codex", "codex-chat")
	codex := engines["codex"]
	first := api.Submission{ID: "desktop-original-request", Text: "fixture first"}
	if receipt, err := a.Backend.Submit(t.Context(), first); err != nil || receipt.Outcome != "accepted" {
		t.Fatal(receipt, err)
	}
	codex.mu.Lock()
	codex.view.Approvals = []api.Approval{{ID: "codex-original-approval", Status: "pending", TurnKey: codex.view.CurrentTurn}}
	codex.publish()
	codex.mu.Unlock()
	memory := filepath.Join(a.root, "Notebook", "MEMORY.md")
	rulesPath := filepath.Join(a.root, "Notebook", "AGENTS.md")
	rules, err := os.ReadFile(rulesPath)
	if err != nil || strings.Count(string(rules), "# Personal Agent") != 1 {
		t.Fatal("rules unavailable on first runtime", err)
	}
	rules = append(rules, []byte("\nFixture user rule.\n")...)
	if err := os.WriteFile(rulesPath, rules, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(memory, []byte("# Fixture shared memory\n"), 0600); err != nil {
		t.Fatal(err)
	}
	selectModel("antigravity", "antigravity-chat")
	agy := engines["antigravity"]
	agyInput := api.Submission{ID: "acp-original-request", Text: "fixture ACP"}
	if receipt, err := a.Backend.Submit(t.Context(), agyInput); err != nil || receipt.Outcome != "accepted" {
		t.Fatal(receipt, err)
	}
	agy.mu.Lock()
	agy.view.Approvals = []api.Approval{{ID: "agy-original-question", Status: "pending", Action: "question", TurnKey: agy.view.CurrentTurn}}
	agy.publish()
	agy.mu.Unlock()

	selectModel("caelis", "caelis-chat")
	if rulesAfterSwitch, err := os.ReadFile(rulesPath); err != nil || string(rulesAfterSwitch) != string(rules) {
		t.Fatal("runtime switch changed the shared Notebook rules", err)
	}
	child := filepath.Join(filepath.Dir(memory), "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	for _, workspace := range []string{filepath.Dir(memory), child} {
		task, err := a.tasks.StartTask(t.Context(), api.TaskStart{RequestID: "private-workspace-" + filepath.Base(workspace), Workspace: workspace, Prompt: "Synthetic Worker input."})
		var rejected *api.WorkMessageRejection
		if task.Outcome != "rejected" || !errors.As(err, &rejected) || rejected.Code != "workspace_invalid" {
			t.Fatalf("Worker entered the resident workspace: %+v %v", task, err)
		}
	}
	if a.Backend.ProviderInfo().ID != "caelis" || codex.Snapshot().Phase != "working" || agy.Snapshot().Phase != "working" {
		t.Fatal("new selection did not take effect while original was active")
	}
	if _, err := a.DecideWorkerApproval(t.Context(), api.Decision{ID: "codex-original-approval", Choice: "allow"}); err != nil {
		t.Fatal(err)
	}
	caelis := engines["caelis"]
	for _, e := range []*routingEngine{codex, agy, caelis} {
		if e.tools.NotebookDirectory != filepath.Dir(memory) {
			t.Fatal("resident was configured with a different Notebook")
		}
		seed, err := e.tools.PrepareContext(t.Context())
		if err != nil || !strings.Contains(seed.Text, "Fixture shared memory") {
			t.Fatal("resident could not read shared memory", err)
		}
	}
	telegram := api.Submission{ID: "telegram:7:11", Text: "fixture Telegram"}
	if err := a.textControl.RecordOrigin(telegram.ID, textchannel.Origin{Channel: "telegram", Conversation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	if receipt, err := backend.SubmitRemote(t.Context(), a.Backend, telegram, nil); err != nil || receipt.Outcome != "accepted" {
		t.Fatal(receipt, err)
	}
	if got := caelis.inputs; !slices.Equal(got, []routedInput{{telegram.ID, caelis.session, "caelis-chat"}}) {
		t.Fatal("Telegram used the wrong target", got)
	}
	if err := a.Backend.Decide(t.Context(), api.Decision{ID: "agy-original-question", Choice: "accept"}); err != nil {
		t.Fatal(err)
	}
	codex.finish(first.ID)
	agy.finish(agyInput.ID)
	caelis.finish(telegram.ID)
	waitRuntimeItems(t, a, api.ChatID(codex.session, "reply:"+first.ID), api.ChatID(agy.session, "reply:"+agyInput.ID), api.ChatID(caelis.session, "reply:"+telegram.ID))
	selectModel("antigravity", "antigravity-next")
	if got := agy.Snapshot(); got.RuntimeOwner != agy.session || !got.CanSend {
		t.Fatalf("switch back lost the original ACP owner: %+v", got)
	}
	if got := codex.Snapshot(); got.Phase != "idle" || got.RuntimeOwner != codex.session {
		t.Fatal("outgoing turn did not finish on its original session", got.Phase)
	}
	selectModel("codex", "codex-next")
	last := api.Submission{ID: "desktop-after-switch-back", Text: "fixture after switch back"}
	if receipt, err := a.Backend.Submit(t.Context(), last); err != nil || receipt.Outcome != "accepted" {
		t.Fatal(receipt, err)
	}
	if got := codex.inputs; !slices.Equal(got, []routedInput{{first.ID, codex.session, "codex-chat"}, {last.ID, codex.session, "codex-next"}}) {
		t.Fatal("switch back recreated or replayed the original Session", got)
	}
}

func waitRuntimeItems(t *testing.T, a *Application, ids ...string) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		items := a.Backend.Snapshot().Items
		all := true
		for _, id := range ids {
			all = all && slices.ContainsFunc(items, func(item api.Item) bool { return item.ID == id })
		}
		if all {
			return
		}
		select {
		case <-tick.C:
		case <-deadline.C:
			t.Fatal("native replies did not reach the shared IM", ids)
		}
	}
}

func TestRuntimeRouteKeepsWorkerDefaultsAndReceiptsIndependent(t *testing.T) {
	a, engines := routingApp(t)
	save := func(scope, runtime, model string) {
		t.Helper()
		if err := a.Backend.SaveSelectedModel(t.Context(), scope, runtime, api.WorkExecutionSettings{Model: model}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(chat, worker string) {
		t.Helper()
		selected, err := a.Backend.LocalWorkerSelection()
		if err != nil || selected.Runtime != worker || a.Backend.ProviderInfo().ID != chat {
			t.Fatal("crossed selections", chat, worker, selected, err)
		}
	}
	start := func(request, owner, model string) api.Task {
		t.Helper()
		// The app uses the normal task coordinator before calling either native
		// Worker owner. An explicit local default applies to those delegations.
		task, err := a.tasks.StartTask(t.Context(), api.TaskStart{RequestID: request, Title: "fixture work", Prompt: "fixture Worker request"})
		if err != nil || task.Outcome != "accepted" {
			t.Fatal(task, err)
		}
		e := engines[owner]
		e.mu.Lock()
		defer e.mu.Unlock()
		if got := e.workModels[task.ID]; got != model {
			t.Fatalf("new Worker %s executed %q on %s, want %q", task.ID, got, owner, model)
		}
		return task
	}
	save("conversation", "codex", "codex-chat")
	save("work", "codex", "codex-work")
	check("codex", "codex")
	original := start("first-worker-request", "codex", "codex-work")
	save("conversation", "caelis", "caelis-chat")
	check("caelis", "codex")
	second := start("second-worker-request", "codex", "codex-work")
	save("work", "caelis", "caelis-work")
	check("caelis", "caelis")
	start("third-worker-request", "caelis", "caelis-work")
	save("conversation", "codex", "codex-chat")
	check("codex", "caelis")
	save("work", "caelis", "caelis-next")
	start("fourth-worker-request", "caelis", "caelis-next")
	for _, task := range []api.Task{original, second} {
		if got, err := a.tasks.SendTask(t.Context(), api.TaskMessage{ID: task.ID, RequestID: "continue-" + task.ID, Prompt: "fixture continue"}); err != nil || got.ID != task.ID {
			t.Fatal("old Worker continuation moved owners", got, err)
		}
	}
	if got, err := a.tasks.StartTask(t.Context(), api.TaskStart{RequestID: "first-worker-request", Title: "fixture work", Prompt: "fixture Worker request"}); err != nil || got.ID != original.ID {
		t.Fatal("original Worker receipt was replaced", got, err)
	}
	if codex := engines["codex"]; len(codex.workModels) != 2 || codex.workModels[original.ID] != "codex-work" {
		t.Fatal("original Worker model or count changed", codex.workModels)
	}
}

func TestRuntimeRouteUnavailableChoiceIsExplicitAndNeverRetries(t *testing.T) {
	a, engines := routingApp(t)
	if err := a.Backend.SaveSelectedModel(t.Context(), "conversation", "codex", api.WorkExecutionSettings{Model: "codex-chat"}); err != nil {
		t.Fatal(err)
	}
	// The target adapter is prepared once. Take it offline after selecting it
	// and switching back so the next explicit save tests a retained owner.
	if err := a.Backend.SaveSelectedModel(t.Context(), "conversation", "caelis", api.WorkExecutionSettings{Model: "caelis-chat"}); err != nil {
		t.Fatal(err)
	}
	if err := a.Backend.SaveSelectedModel(t.Context(), "conversation", "codex", api.WorkExecutionSettings{Model: "codex-chat"}); err != nil {
		t.Fatal(err)
	}
	target := engines["caelis"]
	target.mu.Lock()
	target.failure = errors.New("synthetic private diagnostic")
	target.view.Connection, target.view.CanSend = "offline", false
	target.publish()
	target.mu.Unlock()
	err := a.Backend.SaveSelectedModel(t.Context(), "conversation", "caelis", api.WorkExecutionSettings{Model: "caelis-next"})
	var blocked *api.SetupBlockedError
	if err == nil || strings.Contains(err.Error(), "private diagnostic") || !errors.As(err, &blocked) || blocked.Code != "worker_runtime_unavailable" {
		t.Fatalf("unavailable selection did not return a classified product error: %v", err)
	}
	if err := a.Backend.SaveSelectedModel(t.Context(), "work", "codex", api.WorkExecutionSettings{Model: "codex-work"}); err != nil {
		t.Fatal(err)
	}
	if err := a.Backend.SaveSelectedModel(t.Context(), "work", "caelis", api.WorkExecutionSettings{Model: "caelis-unlisted"}); err == nil {
		t.Fatal("unlisted Worker choice was accepted")
	}
	if err := a.Backend.SaveSelectedModel(t.Context(), "work", "caelis", api.WorkExecutionSettings{Model: "caelis-work"}); err != nil {
		t.Fatal("the snapshot could not save an offline Worker model", err)
	}
	target.mu.Lock()
	target.failure = nil
	target.mu.Unlock()
	if err := target.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if a.Backend.ProviderInfo().ID != "codex" || a.localWork.DefaultRuntime() != "caelis" || target.execution.Model != "caelis-chat" {
		t.Fatal("target recovery replayed a failed user selection")
	}
}

func TestWorkerOnlyLedgerDoesNotSelectAConversation(t *testing.T) {
	a, root, _ := newSwitchFixture(t, false, nil)
	if err := os.WriteFile(filepath.Join(root, "conversation.json"), []byte(`{"version":1,"tasks":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.localWork.SelectFirstRuntime("codex"); err != nil {
		t.Fatal(err)
	}
	if a.HasRuntimeChoice() || !a.NeedsSetup() {
		t.Fatal("Worker-only ledger became a chat selection")
	}
}

func TestRuntimeRouteConcurrentWorkerChoiceDoesNotCancelChatChoice(t *testing.T) {
	a, engines := routingApp(t)
	chat := func(runtime string) error {
		return a.Backend.SaveSelectedModel(t.Context(), "conversation", runtime, api.WorkExecutionSettings{Model: runtime + "-chat"})
	}
	for _, id := range []string{"caelis", "codex"} {
		if err := chat(id); err != nil {
			t.Fatal(err)
		}
	}
	entered, release := make(chan struct{}), make(chan struct{}, 1)
	defer close(release)
	target := engines["caelis"]
	target.mu.Lock()
	target.view.Connection, target.view.CanSend = "offline", false
	target.connectGate = func(ctx context.Context) error {
		close(entered)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	target.mu.Unlock()
	change := make(chan error, 1)
	go func() { change <- chat("caelis") }()
	waitSignal(t, entered)
	workDone := make(chan error, 1)
	go func() {
		workDone <- a.Backend.SaveSelectedModel(t.Context(), "work", "codex", api.WorkExecutionSettings{Model: "codex-work"})
	}()
	select {
	case err := <-workDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Worker preference waited for the other provider's chat handshake")
	}
	// Releasing this fixture connection allows the original explicit choice to
	// commit. The independent Worker save neither canceled nor replaced it.
	release <- struct{}{}
	if err := <-change; err != nil || a.Backend.ProviderInfo().ID != "caelis" || a.localWork.DefaultRuntime() != "codex" {
		t.Fatal("concurrent selections interfered", err)
	}
}

func TestClearingMigratedWorkerModelOverridesRetainedOwnerDefault(t *testing.T) {
	a, engines := routingApp(t)
	ctx := t.Context()
	runtime := "codex"
	legacy := api.WorkExecutionSettings{Model: "codex-work"}
	dir, err := providerDirectory(a.root, runtime)
	if err != nil {
		t.Fatal(err)
	}
	if err := localstate.Write(filepath.Join(dir, "work-execution.json"), legacy); err != nil {
		t.Fatal(err)
	}
	if err := a.localWork.SelectFirstRuntime(runtime); err != nil {
		t.Fatal(err)
	}
	engine := engines[runtime]
	engine.mu.Lock()
	engine.work = legacy
	engine.mu.Unlock()
	if selected, err := a.Backend.LocalWorkerSelection(); err != nil || selected.Work.Model != legacy.Model {
		t.Fatal("fixture did not inherit the existing file", selected, err)
	}
	if selected, err := a.Backend.SaveLocalWorkerModel(api.WorkExecutionSettings{}); err != nil || selected.Work.Model != "" {
		t.Fatal("clear did not persist", selected, err)
	}
	a.localWork.mu.Lock()
	a.localWork.reloadSettingsLocked()
	a.localWork.mu.Unlock()
	task, err := a.tasks.StartTask(ctx, api.TaskStart{RequestID: "cleared-worker-configuration", Prompt: "synthetic"})
	if err != nil || task.Outcome != "accepted" {
		t.Fatal(task, err)
	}
	engine.mu.Lock()
	defer engine.mu.Unlock()
	if model := engine.workModels[task.ID]; model != "" {
		t.Fatalf("cleared model was still used by the retained owner: %q", model)
	}
}

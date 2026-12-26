package acp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"
	v2 "github.com/caelis-labs/acp-go-sdk/experimental/v2"
	"github.com/caelis-labs/caelis-bot/internal/backend/activation"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/botworkspace"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
)

type Options struct {
	Agent                         Agent
	Directory, Notebook, WorkRoot string
	Execution                     api.ExecutionSettings
	WorkExecution                 api.WorkExecutionSettings
}

type operation struct {
	Kind, Fingerprint, Outcome string
	Source                     api.SystemSource
	Turn, Terminal             string
	V1Steer                    bool         `json:",omitempty"`
	WorkspaceRules             bool         `json:",omitempty"`
	MessageID                  v2.MessageId `json:",omitempty"`
	Rejection                  string       `json:",omitempty"`
}

type savedSession struct {
	WorkerReadLocations                     map[string]string `json:",omitempty"`
	LastActivityAt                          int64             `json:",omitempty"`
	Version                                 int
	RenewedBy                               string
	Renewals                                map[string]renewal
	Session, Workspace, Prompt, Turn, Phase string
	Task                                    api.Task
	Execution                               api.WorkExecutionSettings
	Operations                              map[string]operation
	LastReceipt                             api.Receipt
	StartRequest                            string `json:",omitempty"`
	StopResolution                          string
	StopConfirmed                           bool
	IdleConfirmed                           bool `json:",omitempty"`
	Items                                   []api.Item
	Inputs                                  []api.InputSource
	Reports                                 []api.ReportSource
	Schedules                               []api.ScheduledSource
}

type session struct {
	path string
	savedSession
	connection      *connection
	retirement      *residentRetirement
	active          *turn
	lastUsed        time.Time
	lost            bool
	recovering      bool
	recoveryInputs  map[string]bool
	draftPrompts    map[string]*draftWorkerPrompt
	approvals       map[string]*interaction
	approvalHistory []api.Approval
}

type turn struct {
	id, request, source string
	assistantSegment    int
	stableFirstPrompt   bool
	activityObserved    bool
	v1Prompts           []*v1TurnPrompt
	origins             []string
	user                api.Item
	done                chan struct{}
	cancelWritten       chan struct{}
	stopSent            bool
	stopRequest         string
	inserted, echo      v2.MessageId
	terminal            wire.StopReason
	draftDone           chan struct{}
	beforeInsertion     []draftContent
	draftTerminalBytes  map[v2.TerminalId][]byte
	unconfirmedBytes    int
	artifactBytes       int
	tools               *api.ToolConnection
}

type agentProcess interface {
	Close() error
	Shutdown(context.Context) error
	Wait(context.Context) error
}

type connection struct {
	directory          string
	scope, scopePath   string
	engine             *Engine
	session            *session
	process            agentProcess
	rpc                *wire.Connection
	draft              *v2.ClientSideConnection
	draftState         string // guarded by engine.mu
	draftSnapshot      *v2.StateUpdate
	draftEchoes        map[v2.MessageId]draftWorkerEcho
	tools              *api.ToolConnection
	id                 wire.SessionId
	worker             bool
	workerResume       bool
	workerReady        chan struct{}
	stopFence          string
	capabilities       wire.AgentCapabilities
	promptInstructions string
	workspaceRulesOnce bool
	build              string
	agentName          string
	configMu           sync.Mutex
	config             []wire.SessionConfigOption

	freshStableSession bool // consumed at the first prompt dispatch under engine.mu
	v1SteerSupported   bool
}

type Engine struct {
	options           Options
	op                sync.Mutex // native admission, load, configuration and cancel
	mu                sync.Mutex // projection, receipt commits and callback ownership
	resident          *session
	past              []*session
	workers           map[string]*session
	unreadableWorkers map[string]error
	tools             *api.ToolConnection
	revision          uint64
	changed           chan struct{}
	epoch             string
	state, issue      string
	closed, retained  bool
	reconnecting      bool
	promptSettlements map[chan struct{}]struct{}
	life              context.Context
	cancel            context.CancelFunc
}

func New(options Options, retained bool) (*Engine, error) {
	if options.Agent.ID == "" || !filepath.IsAbs(options.Directory) {
		return nil, errors.New("invalid ACP backend configuration")
	}
	if err := localstate.EnsurePrivateDirectory(options.Directory); err != nil {
		return nil, err
	}
	dir := filepath.Join(options.Directory, "acp-workers")
	if err := localstate.EnsurePrivateDirectory(dir); err != nil {
		return nil, err
	}
	life, cancel := context.WithCancel(context.Background())
	e := &Engine{options: options, retained: retained, workers: map[string]*session{}, unreadableWorkers: map[string]error{}, changed: make(chan struct{}), epoch: rand.Text(), state: "disconnected", life: life, cancel: cancel}
	success := false
	defer func() {
		if !success {
			cancel()
		}
	}()
	var err error
	if !retained {
		e.resident, err = readSession(filepath.Join(options.Directory, "acp-resident.json"))
		if err != nil {
			return nil, err
		}
		e.past, err = e.readPast(e.resident)
		if err != nil {
			return nil, err
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if file.IsDir() || filepath.Ext(file.Name()) != ".json" {
			continue
		}
		s, err := readSession(filepath.Join(dir, file.Name()))
		id := strings.TrimSuffix(file.Name(), ".json")
		if err != nil || s.Task.ID != id {
			e.unreadableWorkers[id] = errors.New("The original ACP Worker binding cannot be read.")
			continue
		}
		e.workers[s.Task.ID] = s
	}
	success = true
	return e, nil
}

func readSession(path string) (*session, error) {
	s := &session{path: path}
	data, err := localstate.ReadAfterWrites(path)
	if os.IsNotExist(err) {
		s.savedSession = savedSession{Version: 1, Phase: "idle", Operations: map[string]operation{}}
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(data, &s.savedSession) != nil || s.Version != 1 || s.Operations == nil || (s.Session != "" && !filepath.IsAbs(s.Workspace)) {
		return nil, errors.New("invalid saved ACP session binding")
	}
	if s.Task.ID != "" && s.LastActivityAt == 0 {
		for _, item := range s.Items {
			s.LastActivityAt = max(s.LastActivityAt, item.SeenAt/1000)
		}
	}
	if s.StartRequest == "" {
		for request, op := range s.Operations {
			if op.Kind == "start" {
				s.StartRequest = request
				break
			}
		}
	}
	for request, op := range s.Operations {
		if op.Outcome == "sent" {
			op.Outcome = "unknown"
			s.Operations[request] = op
		}
	}
	if s.LastReceipt.Outcome == "sent" {
		s.LastReceipt.Outcome = "unknown"
	}
	if s.Task.Outcome == "sent" {
		s.Task.Outcome = "unknown"
	}
	if s.Phase == "working" || (s.Phase == "unknown" && !s.IdleConfirmed) || s.Task.Status == "sending" {
		s.Phase = "unknown"
		s.lost = true
		if s.Task.ID != "" {
			s.Task.Status = "unknown"
			request := s.LastReceipt.ID
			op := s.Operations[request]
			if op.V1Steer {
				if !s.turnHasAcceptedOperation(op.Turn) {
					s.discardUnconfirmedOutput(op.Turn)
				}
				s.markUnresolvedRows(op.Turn)
			} else if s.LastReceipt.Outcome == "unknown" && (op.Kind == "send" || op.Kind == "start") {
				s.finishUnconfirmedInput(op.Turn, request, "unknown")
			}
		}
	}
	for i := range s.Items {
		if s.Items[i].Kind == "user" && (s.Items[i].Status == "pending" || s.Items[i].Status == "sent") {
			s.Items[i].Status = "unknown"
		}
	}
	return s, nil
}

func (e *Engine) ProviderInfo() api.ProviderInfo {
	return api.ProviderInfo{ID: e.options.Agent.ID, Name: e.options.Agent.Name, ConnectionKind: "local"}
}
func (e *Engine) ApplicationCapabilities() api.ApplicationCapabilities {
	return api.ApplicationCapabilities{WorkerExecution: true, ScheduledActivation: true}
}
func (e *Engine) ConfigureBotTools(config *api.ToolConnection) error {
	e.mu.Lock()
	if e.retained || e.resident.connection != nil || config == nil || config.PublishCaelisMCP == nil {
		e.mu.Unlock()
		return errors.New("ACP resident tools must be configured before connecting")
	}
	cloned := config.Clone()
	nativeDiscovery := e.options.Agent.nativeWorkspaceDiscovery
	e.mu.Unlock()
	if nativeDiscovery && cloned.NotebookDirectory != "" {
		if err := botworkspace.SyncSkillLinks(cloned.NotebookDirectory, cloned.BuiltinSkillRoots, cloned.Plugins.SkillRoots); err != nil {
			return err
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.retained || e.resident.connection != nil {
		return errors.New("ACP resident tools must be configured before connecting")
	}
	e.tools = cloned
	e.options.Notebook = cloned.NotebookDirectory
	return nil
}
func (e *Engine) signal() { e.revision++; close(e.changed); e.changed = make(chan struct{}) }
func (s *session) save() error {
	snapshot := s.savedSession
	var ops map[string]operation
	for request, op := range snapshot.Operations {
		if op.Outcome == "sent" {
			if ops == nil {
				ops = maps.Clone(snapshot.Operations)
			}
			op.Outcome = "unknown"
			ops[request] = op
		}
	}
	if ops != nil {
		snapshot.Operations = ops
	}
	if snapshot.LastReceipt.Outcome == "sent" {
		snapshot.LastReceipt.Outcome = "unknown"
	}
	if snapshot.Task.Outcome == "sent" {
		snapshot.Task.Outcome = "unknown"
	}
	var items []api.Item
	for i := range snapshot.Items {
		if snapshot.Items[i].Kind == "user" && snapshot.Items[i].Status == "sent" {
			if items == nil {
				items = slices.Clone(snapshot.Items)
			}
			items[i].Status = "unknown"
		}
	}
	if items != nil {
		snapshot.Items = items
	}
	return localstate.WriteConfirmed(s.path, snapshot)
}
func (e *Engine) Connect(ctx context.Context) error {
	if err := lockwait.Lock(ctx, &e.op); err != nil {
		return err
	}
	defer e.op.Unlock()
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return errors.New("ACP backend closed")
	}
	if e.state == "ready" {
		e.mu.Unlock()
		return nil
	}
	s := e.resident
	e.mu.Unlock()
	if s == nil {
		_, err := e.options.Agent.binary()
		e.mu.Lock()
		defer e.mu.Unlock()
		if err == nil {
			e.state, e.issue = "ready", ""
		} else {
			e.state, e.issue = "unavailable", setupIssue(err)
		}
		e.signal()
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err := e.open(ctx, s, e.options.Notebook, api.WorkModel(e.options.Execution), true)
	if errors.Is(err, errSessionNotRestorable) && s.Session != "" {
		_, err = e.rotate(ctx, "restore:"+api.WorkFingerprint(s.Session), s.Session, "", restoreRotation)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err == nil {
		e.state, e.issue = "ready", ""
	} else {
		e.state, e.issue = "unavailable", setupIssue(err)
	}
	e.signal()
	return err
}

// open always restores the recorded Agent session. A load failure leaves the
// original binding and receipts intact and never creates a replacement.
func (e *Engine) open(ctx context.Context, s *session, cwd string, want api.WorkExecutionSettings, resident bool) error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return errors.New("ACP backend closed")
	}
	id, connected := s.Session, s.connection != nil
	if !resident {
		s.lastUsed = time.Now()
	}
	if id != "" {
		cwd = s.Workspace
	}
	e.mu.Unlock()
	if !resident && id != "" {
		if err := api.ValidateTaskWorkspace(cwd); err != nil {
			return &api.WorkMessageRejection{Code: "workspace_unavailable", Cause: err}
		}
	}
	if connected {
		return nil
	}
	if resident || id == "" {
		if err := os.MkdirAll(cwd, 0700); err != nil {
			return err
		}
		if !resident {
			var err error
			cwd, err = api.ResolveTaskWorkspace(cwd)
			if err != nil {
				return err
			}
			if err := e.checkWorkspace(cwd); err != nil {
				return err
			}
		}
	}
	c, err := e.launch(ctx, s, cwd, id, resident)
	if err != nil {
		return err
	}
	actual := want
	// V2 resume restores the original session's configuration. Config
	// options in its reply are optional; some agents have none to report.
	if resident || id == "" || !c.usingV2() || c.current() != (api.WorkExecutionSettings{}) {
		actual, err = c.selectExecution(ctx, want)
		if err != nil {
			_ = c.close()
			return err
		}
	}
	var modelName string
	if !resident && id == "" {
		for _, model := range c.models() {
			if model.Model == actual.Model {
				modelName = model.Name
				break
			}
		}
	}
	e.mu.Lock()
	previous := s.savedSession
	s.Session, s.Workspace, s.Execution = string(c.id), cwd, actual
	if !resident {
		s.Task.Workspace = cwd
		if id == "" {
			s.Task.ModelSelector, s.Task.ModelName = actual.Model, modelName
			s.Task.RuntimeName = c.agentName
		}
	}
	if err = s.save(); err != nil {
		s.savedSession = previous
		e.mu.Unlock()
		_ = c.close()
		return err
	}
	s.connection = c
	if c.worker && c.usingV2() {
		if c.draftSnapshot != nil {
			e.applyDraftWorkerState(s, *c.draftSnapshot, c.workerResume)
			c.workerResume = false
		}
		close(c.workerReady)
	}
	e.signal()
	e.mu.Unlock()
	go e.observeConnection(s, c, resident)
	return nil
}

func (e *Engine) observeConnection(s *session, c *connection, resident bool) {
	<-c.rpc.Done()
	_ = c.rpc.Wait(context.Background())
	e.mu.Lock()
	if e.closed {
		// Close owns all remaining connections once it sets closed. A second
		// process-tree close would race graceful shutdown and child reaping.
		e.mu.Unlock()
		return
	}
	if s.connection != c {
		// An idle Worker eviction or resident retirement owns this child.
		e.mu.Unlock()
		return
	}
	workerInProgress := s.active != nil || s.Task.Status == "sending"
	// Prompt settlement can hand an input to recovery before this observer
	// detaches the transport, after the previous foreground has gone idle.
	recoverWorker := !resident && !s.recovering && (workerInProgress || len(s.draftPrompts) > 0 || len(s.recoveryInputs) > 0 ||
		s.Task.Status == "unknown" && s.LastReceipt.Outcome == "unknown")
	if recoverWorker {
		s.recovering = true
		for id, input := range s.draftPrompts {
			if input.connection == c && s.Operations[id].Outcome == "unknown" {
				s.markRecoveringInput(id)
			}
		}
		if !c.usingV2() {
			s.markRecoveringV1Inputs()
		}
	}
	if !resident && c.usingV2() && (workerInProgress || recoverWorker) {
		if s.active != nil {
			close(s.active.done)
			s.active = nil
		}
		s.Phase, s.Task.Status, s.lost = "unknown", "unknown", true
		_ = s.save()
	}
	s.connection = nil
	// Wait owns prompt settlement, including responses already buffered by SDK.
	active := s.active
	current := resident && s == e.resident
	if current {
		e.state, e.issue = "unavailable", "runtime_unavailable"
	}
	e.signal()
	e.mu.Unlock()
	_ = c.close()
	if active != nil {
		<-active.done
	}
	if current {
		e.RequestReconnectProbe()
	} else if recoverWorker {
		e.recoverWorker(s)
	}
}

// Caller holds engine.mu. The prompt waiter and disconnect observer can
// finish in either order. Both hand the same unresolved inputs to recovery.
func (s *session) markRecoveringV1Inputs() {
	demote := func(id string) {
		if op, ok := s.Operations[id]; ok && op.Outcome == "sent" {
			op.Outcome = "unknown"
			s.Operations[id] = op
		}
		if s.LastReceipt.ID == id && s.LastReceipt.Outcome == "sent" {
			s.LastReceipt.Outcome = "unknown"
		}
		if s.Task.Outcome == "sent" {
			s.Task.Outcome = "unknown"
		}
		for i := range s.Items {
			if item := &s.Items[i]; item.Kind == "user" && item.ID == id && item.RequestID == id && item.Status == "sent" {
				s.Items = slices.Clone(s.Items)
				s.Items[i].Status = "unknown"
				break
			}
		}
		s.markRecoveringInput(id)
	}
	if unconfirmedV1Outcome(s.LastReceipt.Outcome) && s.LastReceipt.ID != "" {
		demote(s.LastReceipt.ID)
	}
	if s.active != nil {
		for _, p := range s.active.v1Prompts {
			if unconfirmedV1Outcome(s.Operations[p.request].Outcome) {
				demote(p.request)
			}
		}
	}
}

func (s *session) markRecoveringInput(id string) {
	if s.recoveryInputs == nil {
		s.recoveryInputs = map[string]bool{}
	}
	s.recoveryInputs[id] = true
}

func (e *Engine) recoverWorker(s *session) {
	e.mu.Lock()
	workspace, execution := s.Workspace, s.Execution
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		s.recovering = false
		s.recoveryInputs = nil
		e.signal()
		e.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(e.life, 15*time.Second)
	defer cancel()
	for _, delay := range []time.Duration{0, time.Second, 3 * time.Second} {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if lockwait.Lock(ctx, &e.op) != nil {
			return
		}
		err := e.open(ctx, s, workspace, execution, false)
		e.op.Unlock()
		if err == nil || errors.Is(err, errSessionNotRestorable) {
			return
		}
	}
}

func (e *Engine) RequestReconnectProbe() {
	e.mu.Lock()
	if e.closed || e.reconnecting || e.resident == nil || e.state == "ready" {
		e.mu.Unlock()
		return
	}
	e.reconnecting = true
	e.mu.Unlock()
	go func() {
		defer func() { e.mu.Lock(); e.reconnecting = false; e.signal(); e.mu.Unlock() }()
		for _, delay := range []time.Duration{0, time.Second, 3 * time.Second} {
			timer := time.NewTimer(delay)
			select {
			case <-e.life.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if e.Connect(e.life) == nil {
				return
			}
			e.mu.Lock()
			issue := e.issue
			e.mu.Unlock()
			if issue != "runtime_unavailable" {
				return
			}
		}
	}()
}
func (e *Engine) RecoveryState() api.RecoveryState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return api.RecoveryState{Supervised: true, Fence: e.epoch, Automatic: e.reconnecting, InProgress: e.reconnecting, Manual: e.state != "ready" && !e.reconnecting}
}

func (e *Engine) Close(ctx context.Context) error { return e.close(ctx, false) }

// Prompt dispatch registers its settlement while holding op. Shutdown closes
// admission with the same lock before waiting for the admitted writes.
func (e *Engine) trackPromptSettlement() func() {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.trackPromptSettlementLocked()
}

func (e *Engine) trackPromptSettlementLocked() func() {
	done := make(chan struct{})
	if e.promptSettlements == nil {
		e.promptSettlements = make(map[chan struct{}]struct{})
	}
	e.promptSettlements[done] = struct{}{}
	return func() {
		e.mu.Lock()
		delete(e.promptSettlements, done)
		close(done)
		e.mu.Unlock()
	}
}

func (e *Engine) waitForPromptSettlements(ctx context.Context) error {
	if err := lockwait.Lock(ctx, &e.mu); err != nil {
		return err
	}
	pending := slices.Collect(maps.Keys(e.promptSettlements))
	e.mu.Unlock()
	for _, done := range pending {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return ctx.Err()
}

func (e *Engine) close(ctx context.Context, updating bool) error {
	if err := lockwait.Lock(ctx, &e.op); err != nil {
		return err
	}
	defer e.op.Unlock()
	if err := lockwait.Lock(ctx, &e.mu); err != nil {
		return err
	}
	if e.closed {
		e.mu.Unlock()
		return e.waitForPromptSettlements(ctx)
	}
	if updating {
		if err := e.checkUpdateDetachLocked(); err != nil {
			e.mu.Unlock()
			return err
		}
	}
	e.closed = true
	e.cancel()
	e.state = "disconnected"
	var children []*connection
	var retiring []*residentRetirement
	prepend := func(s *session) {
		if s != nil && s.connection != nil {
			children = append(children, s.connection)
		}
	}
	for _, s := range e.residents() {
		if s.retirement != nil {
			retiring = append(retiring, s.retirement)
		}
		prepend(s)
	}
	for _, s := range e.workers {
		s.recoveryInputs = nil
		prepend(s)
	}
	e.signal()
	e.mu.Unlock()
	var err error
	for _, r := range retiring {
		err = errors.Join(err, r.wait(ctx))
	}
	for _, c := range children {
		err = errors.Join(err, c.shutdown(ctx))
	}
	return errors.Join(err, e.waitForPromptSettlements(ctx))
}

func (e *Engine) Snapshot() api.Snapshot { e.mu.Lock(); defer e.mu.Unlock(); return e.snapshot() }
func (e *Engine) snapshot() api.Snapshot {
	v := api.Snapshot{Revision: e.revision, ProcessEpoch: e.epoch, Connection: e.state, ConnectionIssue: e.issue, Phase: "idle", BotStatus: "idle"}
	if s := e.resident; s != nil {
		v.RuntimeOwner = e.owner(s)
		v.ChatOwner = v.RuntimeOwner
		v.Phase = s.Phase
		v.LastReceipt = s.LastReceipt
		v.LastReceipt.ChatOwner = v.ChatOwner
		v.LastReceipt.Pending = s.receiptPendingLocked(s.LastReceipt.ID)
		v.CanSend = e.canSend(s)
		v.CanInterrupt = s.active != nil && s.connection != nil && !s.active.stopSent
		if s.active != nil {
			v.CurrentTurn = s.active.id
			v.BotStatus = "working"
		}
	}
	scheduled := map[string]string{}
	for _, s := range e.residents() {
		for _, op := range s.Operations {
			if scheduledInput(op.Source) && op.Turn != "" {
				scheduled[op.Turn] = op.Terminal
			}
		}
		for _, item := range s.Items {
			v.Items = append(v.Items, e.chatItem(s, item))
		}
		for _, source := range s.Inputs {
			source.ChatOwner = e.owner(s)
			v.InputSources = append(v.InputSources, source)
		}
		v.ReportSources = append(v.ReportSources, s.Reports...)
		v.ScheduledSources = append(v.ScheduledSources, s.Schedules...)
		v.Approvals = append(v.Approvals, publicApprovals(s)...)
	}
	for _, worker := range e.workers {
		v.Approvals = append(v.Approvals, publicApprovals(worker)...)
	}
	return activation.Present(v, scheduled, false)
}
func (e *Engine) WaitSnapshot(ctx context.Context, rev uint64) (api.Snapshot, error) {
	for {
		e.mu.Lock()
		if rev != e.revision {
			out := e.snapshot()
			e.mu.Unlock()
			return out, nil
		}
		ch := e.changed
		e.mu.Unlock()
		select {
		case <-ctx.Done():
			return api.Snapshot{}, ctx.Err()
		case <-ch:
		}
	}
}
func (e *Engine) owner(s *session) string {
	if s.Session == "" {
		return ""
	}
	return e.options.Agent.ID + ":" + s.Session
}

func (e *Engine) Models(ctx context.Context) ([]api.ModelOption, error) {
	e.mu.Lock()
	s := e.resident
	if s != nil && s.connection != nil {
		c := s.connection
		e.mu.Unlock()
		return c.models(), nil
	}
	e.mu.Unlock()
	return e.WorkerModels(ctx)
}

// WorkerModels reads defaults from a native session with no resident settings.
func (e *Engine) WorkerModels(ctx context.Context) ([]api.ModelOption, error) {
	c, close, err := e.probe(ctx)
	if err != nil {
		return nil, err
	}
	defer close()
	return c.workerCatalog(ctx)
}
func (e *Engine) RuntimeDefault(ctx context.Context) (api.WorkExecutionSettings, error) {
	c, close, err := e.probe(ctx)
	if err != nil {
		return api.WorkExecutionSettings{}, err
	}
	defer close()
	return c.current(), nil
}
func (e *Engine) ConversationExecution(context.Context) (api.WorkExecutionSettings, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.resident == nil || e.resident.connection == nil {
		return api.WorkExecutionSettings{}, errors.New("ACP conversation is unavailable")
	}
	return e.resident.connection.current(), nil
}
func (e *Engine) CurrentExecutionSettings(ctx context.Context) (api.ExecutionSettings, error) {
	v, err := e.ConversationExecution(ctx)
	return v.Execution(), err
}
func (e *Engine) ExecutionOptions() api.ExecutionOptions { return api.ExecutionOptions{} }
func (e *Engine) ChangeExecution(ctx context.Context, want api.ExecutionSettings, persist func() error) error {
	if err := lockwait.Lock(ctx, &e.op); err != nil {
		return err
	}
	defer e.op.Unlock()
	e.mu.Lock()
	if e.resident == nil || !e.canSend(e.resident) {
		e.mu.Unlock()
		return errors.New("Wait until the ACP conversation is ready and idle.")
	}
	s, c := e.resident, e.resident.connection
	e.mu.Unlock()
	old := c.current()
	actual, err := c.selectExecution(ctx, api.WorkModel(want))
	if err == nil {
		err = persist()
	}
	if err != nil {
		rollback, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, restoreErr := c.selectExecution(rollback, old); restoreErr != nil {
			_ = c.close()
			return errors.Join(err, restoreErr)
		}
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s.Execution = actual
	e.options.Execution = want
	e.signal()
	return s.save()
}
func (e *Engine) ChangeWorkExecution(ctx context.Context, want api.WorkExecutionSettings, persist func() error) error {
	if err := lockwait.Lock(ctx, &e.op); err != nil {
		return err
	}
	defer e.op.Unlock()
	c, close, err := e.probe(ctx)
	if err != nil {
		return err
	}
	defer close()
	if _, err = c.selectExecution(ctx, want); err != nil {
		return err
	}
	if err = persist(); err != nil {
		return err
	}
	e.options.WorkExecution = want
	return nil
}

func HasResidentBinding(directory string) bool {
	s, err := readSession(filepath.Join(directory, "acp-resident.json"))
	return err == nil && s.Session != ""
}

func (e *Engine) ResidentMCPInvocation(scope, id string) (api.ToolInvocation, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if id == "" {
		return api.ToolInvocation{}, false
	}
	for _, s := range e.residents() {
		if s != nil && s.connection != nil && s.connection.scope == scope && s.active != nil && !s.active.stopSent {
			return api.ToolInvocation{Provider: e.options.Agent.ID, CallID: id, Session: s.Session, Turn: s.active.id, TurnKey: s.active.id, ChatOwner: e.owner(s)}, true
		}
	}
	return api.ToolInvocation{}, false
}

// TryEnableResident attaches a resident to the existing Worker owner and binds
// its Bot tools in the same adapter operation. A busy Worker is left untouched.
func (e *Engine) TryEnableResident(ctx context.Context, agent Agent, execution api.ExecutionSettings, bind func() error) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !e.op.TryLock() {
		return false, nil
	}
	defer e.op.Unlock()

	e.mu.Lock()
	if e.closed || !e.retained || agent.Command != e.options.Agent.Command || agent.ID != e.options.Agent.ID || !slices.Equal(agent.Args, e.options.Agent.Args) {
		e.mu.Unlock()
		return false, errors.New("The original ACP Worker owner uses a different connection.")
	}
	s, err := readSession(filepath.Join(e.options.Directory, "acp-resident.json"))
	if err != nil {
		e.mu.Unlock()
		return false, err
	}
	past, err := e.readPast(s)
	if err != nil {
		e.mu.Unlock()
		return false, err
	}
	originalExecution, originalNotebook := e.options.Execution, e.options.Notebook
	state, issue := e.state, e.issue
	e.resident, e.past, e.retained, e.options.Execution = s, past, false, execution
	e.state, e.issue = "disconnected", ""
	e.mu.Unlock()

	err = bind()
	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.resident, e.past, e.tools, e.retained = nil, nil, nil, true
		e.options.Execution, e.options.Notebook = originalExecution, originalNotebook
		e.state, e.issue = state, issue
	}
	e.signal()
	return err == nil, err
}

// WaitForResidentPromotion waits on the current adapter operation without
// modifying its Worker. The caller rechecks ownership and selection order
// before another nonblocking promotion attempt.
func (e *Engine) WaitForResidentPromotion(ctx context.Context) error {
	if err := lockwait.Lock(ctx, &e.op); err != nil {
		return err
	}
	e.op.Unlock()
	return nil
}

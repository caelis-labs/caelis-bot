package acp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/acp-go-sdk/transport/stdio"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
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
}

type savedSession struct {
	Version                                 int
	Session, Workspace, Prompt, Turn, Phase string
	Task                                    api.Task
	Execution                               api.WorkExecutionSettings
	Operations                              map[string]operation
	LastReceipt                             api.Receipt
	StopResolution                          string
	StopConfirmed                           bool
	Items                                   []api.Item
	Inputs                                  []api.InputSource
	Reports                                 []api.ReportSource
	Schedules                               []api.ScheduledSource
}

type session struct {
	path string
	savedSession
	connection *connection
	active     *turn
	lost       bool
	approvals  map[string]*interaction
}

type turn struct {
	id, request, source string
	origins             []string
	user                api.Item
	done                chan struct{}
	cancelPermission    chan struct{}
	stopSent            bool
	stopRequest         string
}

type connection struct {
	engine       *Engine
	session      *session
	child        *stdio.ClientProcess
	id           wire.SessionId
	capabilities wire.AgentCapabilities
	systemPrompt bool
	build        string
	configMu     sync.Mutex
	config       []wire.SessionConfigOption
}

type Engine struct {
	options           Options
	op                sync.Mutex // native admission, load, configuration and cancel
	mu                sync.Mutex // projection, receipt commits and callback ownership
	resident          *session
	workers           map[string]*session
	unreadableWorkers map[string]error
	tools             *api.ToolConnection
	revision          uint64
	changed           chan struct{}
	epoch             string
	state, issue      string
	closed, retained  bool
	reconnecting      bool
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
	s := &session{path: path, savedSession: savedSession{Version: 1, Phase: "idle", Operations: map[string]operation{}}}
	data, err := localstate.ReadAfterWrites(path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(data, &s.savedSession) != nil || s.Version != 1 || s.Operations == nil || (s.Session != "" && !filepath.IsAbs(s.Workspace)) {
		return nil, errors.New("invalid saved ACP session binding")
	}
	if s.Phase == "working" || s.Phase == "unknown" {
		s.Phase = "unknown"
		s.lost = true
		if s.Task.ID != "" {
			s.Task.Status = "unknown"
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
	defer e.mu.Unlock()
	if e.retained || e.resident.connection != nil || config == nil || config.PublishCaelisMCP == nil {
		return errors.New("ACP resident tools must be configured before connecting")
	}
	e.tools = config.Clone()
	e.options.Notebook = config.NotebookDirectory
	return nil
}
func (e *Engine) signal()      { e.revision++; close(e.changed); e.changed = make(chan struct{}) }
func (s *session) save() error { return localstate.WriteConfirmed(s.path, s.savedSession) }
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
	if s.connection != nil {
		e.mu.Unlock()
		return nil
	}
	id := s.Session
	if id != "" {
		cwd = s.Workspace
	}
	e.mu.Unlock()
	if err := os.MkdirAll(cwd, 0700); err != nil {
		return err
	}
	c, err := e.launch(ctx, s, cwd, id, resident)
	if err != nil {
		return err
	}
	actual, err := c.selectExecution(ctx, want)
	if err != nil {
		_ = c.child.Close()
		return err
	}
	e.mu.Lock()
	previous := s.savedSession
	s.Session, s.Workspace, s.Execution = string(c.id), cwd, actual
	if err = s.save(); err != nil {
		s.savedSession = previous
		e.mu.Unlock()
		_ = c.child.Close()
		return err
	}
	s.connection = c
	e.signal()
	e.mu.Unlock()
	go e.observeConnection(s, c, resident)
	return nil
}

func (e *Engine) observeConnection(s *session, c *connection, resident bool) {
	<-c.child.Connection.Done()
	e.mu.Lock()
	if s.connection != c {
		e.mu.Unlock()
		_ = c.child.Close()
		return
	}
	s.connection = nil
	// Wait owns prompt settlement, including responses already buffered by SDK.
	active := s.active
	if resident {
		e.state, e.issue = "unavailable", "runtime_unavailable"
	}
	e.signal()
	e.mu.Unlock()
	_ = c.child.Close()
	if active != nil {
		<-active.done
	}
	if resident {
		e.RequestReconnectProbe()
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

func (e *Engine) Close(ctx context.Context) error {
	if err := lockwait.Lock(ctx, &e.op); err != nil {
		return err
	}
	defer e.op.Unlock()
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	e.cancel()
	e.state = "disconnected"
	var children []*stdio.ClientProcess
	prepend := func(s *session) {
		if s != nil && s.connection != nil {
			children = append(children, s.connection.child)
		}
	}
	prepend(e.resident)
	for _, s := range e.workers {
		prepend(s)
	}
	e.signal()
	e.mu.Unlock()
	var err error
	for _, c := range children {
		err = errors.Join(err, c.Shutdown(ctx))
	}
	return err
}

func (e *Engine) Snapshot() api.Snapshot { e.mu.Lock(); defer e.mu.Unlock(); return e.snapshot() }
func (e *Engine) snapshot() api.Snapshot {
	v := api.Snapshot{Revision: e.revision, ProcessEpoch: e.epoch, Connection: e.state, ConnectionIssue: e.issue, Phase: "idle", BotStatus: "idle"}
	if s := e.resident; s != nil {
		v.RuntimeOwner = e.owner(s)
		v.Phase = s.Phase
		v.Items = slices.Clone(s.Items)
		v.InputSources = slices.Clone(s.Inputs)
		v.ReportSources = slices.Clone(s.Reports)
		v.ScheduledSources = slices.Clone(s.Schedules)
		v.LastReceipt = s.LastReceipt
		v.CanSend = e.state == "ready" && s.active == nil
		v.CanInterrupt = s.active != nil && s.connection != nil && !s.active.stopSent
		if s.active != nil {
			v.CurrentTurn = s.active.id
			v.BotStatus = "working"
		}
		v.Approvals = publicApprovals(s)
	}
	for _, worker := range e.workers {
		v.Approvals = append(v.Approvals, publicApprovals(worker)...)
	}
	return v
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
	return c.models(), nil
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
	if e.resident == nil || e.resident.active != nil || e.resident.connection == nil {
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
			_ = c.child.Close()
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

func (e *Engine) ResidentMCPInvocation(id string) (api.ToolInvocation, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.resident
	if id == "" || s == nil || s.connection == nil || s.active == nil || s.active.stopSent {
		return api.ToolInvocation{}, false
	}
	return api.ToolInvocation{Provider: e.options.Agent.ID, CallID: id, Session: s.Session, Turn: s.active.id, TurnKey: s.active.id}, true
}

// EnableResident attaches a resident to the existing local Worker owner.
// Workers keep their child processes and bindings through an ingress switch.
func (e *Engine) EnableResident(ctx context.Context, agent Agent, execution api.ExecutionSettings) error {
	if err := lockwait.Lock(ctx, &e.op); err != nil {
		return err
	}
	defer e.op.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || !e.retained || agent.Command != e.options.Agent.Command || agent.ID != e.options.Agent.ID || !slices.Equal(agent.Args, e.options.Agent.Args) {
		return errors.New("The original ACP Worker owner uses a different connection.")
	}
	s, err := readSession(filepath.Join(e.options.Directory, "acp-resident.json"))
	if err != nil {
		return err
	}
	e.resident, e.retained, e.options.Execution = s, false, execution
	e.state, e.issue = "disconnected", ""
	e.signal()
	return nil
}

func (e *Engine) DiscardResident() {
	e.op.Lock()
	defer e.op.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.resident != nil && e.resident.connection == nil {
		e.resident, e.tools, e.retained = nil, nil, true
		e.state, e.issue = "ready", ""
		e.signal()
	}
}

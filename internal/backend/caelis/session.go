package caelis

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/caelisruntime"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
	"github.com/caelis-labs/caelis-bot/internal/sharedruntime"
)

type Options struct {
	// WorkSourceIdentity is set by the authenticated host factory, not remote JSON.
	WorkSourceIdentity string
	Diagnostics        *diagnosticlog.Logger
	WorkExecution      api.WorkExecutionSettings
	Directory          string
	Settings           api.RuntimeSettings
	Execution          api.ExecutionSettings
	// ToolsOnly is for protocol acceptance without native execution. Product
	// assembly always requests workspace-write; it never silently falls back.
	ToolsOnly bool
	// RequireApproval keeps isolated manual acceptance explicit. Product defaults to Guardian.
	RequireApproval bool
}
type Session struct {
	cached                atomic.Pointer[api.Snapshot]
	cachedRecovery        atomic.Pointer[api.RecoveryState]
	retainedWorkers       bool
	workSourceIdentity    string
	sendingScheduled      string
	dispatching           map[string]bool     // Live POSTs; durable unknown journals also survive crashes.
	steers                []*steerReservation // Resident input only. Approvals and stops never join this queue.
	scheduledPreviousTurn string
	diagnostics           *diagnosticlog.Logger
	mu                    sync.Mutex
	historyMu             sync.Mutex
	// Lifecycle changes need exclusive access. Native calls can share
	// the binding but serialize by resident or immutable Worker identity.
	step        sync.RWMutex
	activeSteps sync.Map // string -> chan struct{}, only while in flight
	// Only passive poll reads may yield to a user waiting for step.
	promptWaiters         int
	yieldRead             context.CancelCauseFunc
	path                  string
	settings              api.RuntimeSettings
	execution             api.ExecutionSettings
	workExecution         api.WorkExecutionSettings
	executionMode         string
	requireApproval       bool
	confirmedSource       consentBinding // protected by step, never a persisted grant
	tools                 *api.ToolConnection
	profile               wire.SessionProfile
	state                 binding
	loadErr               error
	historyCache          map[string]*encodedHistory
	receiptCache          encodedReceipts
	checkpointPath        string // set only after a successful binding save, guarded by mu
	client                *client
	info                  wire.ServerInfo
	connected, closed     bool
	issue                 string
	revision              uint64
	changed               chan struct{}
	cancel                context.CancelFunc
	ctx                   context.Context
	wg                    sync.WaitGroup
	streamCtx             context.Context
	streamCancel          context.CancelFunc
	generation            uint64
	recoveryGeneration    uint64
	recoveryInstance      string
	observationBudgets    map[string]*sharedruntime.ObservationBudget
	wake                  chan struct{}
	streams               map[string]bool
	projectionSavedAt     time.Time
	projectionPublishedAt time.Time
	projectionPending     bool

	configurationRetryAt    time.Time
	configurationRetryDelay time.Duration
}

func New(opts Options) *Session {
	p := filepath.Join(opts.Directory, "application.json")
	b, e := loadBinding(p)
	if b.StoreDirectory != "" {
		opts.Settings.CaelisStore = b.StoreDirectory
	} else if dir, err := caelisruntime.Store(opts.Settings.CaelisStore); err == nil {
		opts.Settings.CaelisStore = dir
	}
	mode := "workspace-write"
	if opts.ToolsOnly {
		mode = "tools-only"
	}
	s := &Session{workSourceIdentity: opts.WorkSourceIdentity, requireApproval: opts.RequireApproval, diagnostics: opts.Diagnostics, path: p, settings: opts.Settings, execution: opts.Execution, workExecution: opts.WorkExecution, executionMode: mode, state: b, loadErr: e, revision: 1, changed: make(chan struct{}), streams: map[string]bool{}, wake: make(chan struct{}, 1), recoveryInstance: rand.Text()}
	s.bumpLocked()
	return s
}

// HasResidentBinding excludes a Worker-only ledger from automatic chat
// attachment on startup.
func HasResidentBinding(directory string) bool {
	saved, err := loadBinding(filepath.Join(directory, "application.json"))
	return err != nil || saved.Session.SessionId != "" || saved.CreateID != ""
}

func (*Session) ProviderInfo() api.ProviderInfo {
	return api.ProviderInfo{ID: "caelis", Name: "Caelis", ConnectionKind: "local-host", HelpURL: "https://caelis.dev", ConnectionHint: "使用本机 Caelis；安装与模型凭据由运行时管理。"}
}
func (s *Session) Connect(ctx context.Context) error {
	return s.connectResident(ctx)
}

// ConnectForModelSelection can repair an unsupported saved ACP model during
// attachment, but only when the user expressly selects a native model.
func (s *Session) ConnectForModelSelection(ctx context.Context, model api.WorkExecutionSettings) error {
	if err := api.ValidateExecutionSettings(model.Execution()); err != nil {
		return err
	}
	if model.Model == "" || isACPSelector(model.Model) {
		return s.Connect(ctx)
	}
	return s.connectResident(ctx, model)
}

func (s *Session) connectResident(ctx context.Context, selection ...api.WorkExecutionSettings) error {
	ctx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	if err := lockwait.WriteLock(ctx, &s.step); err != nil {
		return err
	}
	defer s.step.Unlock()
	s.mu.Lock()
	s.recoveryGeneration++
	if s.closed {
		s.mu.Unlock()
		return errors.New("连接已停止")
	}
	if s.connected {
		s.requestRefreshLocked() // Ensuring a healthy connection must not reset unrelated failures.
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	if s.tools == nil {
		return s.fail(errors.New("应用工具尚未配置"))
	}
	s.mu.Lock()
	if s.cancel == nil {
		s.ctx, s.cancel = context.WithCancel(context.Background())
		s.wg.Add(1)
		go s.pollLoop(s.ctx)
	}
	life := s.ctx
	s.mu.Unlock()
	cancelOnClose := context.AfterFunc(life, stop)
	defer cancelOnClose()
	if e := s.reloadOriginal(); e != nil {
		return s.fail(e)
	}
	if e := s.connectWithRecovery(ctx, selection...); e != nil {
		return s.fail(e)
	}
	s.mu.Lock()
	s.connected = true
	s.issue = ""
	s.requestRefreshLocked()
	s.bumpLocked()
	s.mu.Unlock()
	return nil
}

func (s *Session) reloadOriginal() error {
	if s.loadErr == nil {
		return nil
	}
	if _, err := os.Stat(s.path); err != nil {
		return s.loadErr
	}
	restored, err := loadBinding(s.path)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.state, s.loadErr = restored, nil
	if restored.StoreDirectory != "" {
		s.settings.CaelisStore = restored.StoreDirectory
	}
	s.mu.Unlock()
	return nil
}

func (s *Session) RecoveryState() api.RecoveryState {
	if state := s.cachedRecovery.Load(); state != nil {
		return *state
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recoveryLocked()
}
func (s *Session) recoveryLocked() api.RecoveryState {
	return api.RecoveryState{Fence: fmt.Sprintf("caelis:%s:%d", s.recoveryInstance, s.recoveryGeneration), Manual: s.recoveryGeneration > 0 && !s.connected && !s.closed}
}

func (s *Session) fail(e error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	record := diagnosticlog.Record{Level: "error", Component: "caelis", Code: "connection_unconfirmed"}
	if !record.SetLocalStateFailure(e) {
		record.Thread = s.state.Session.SessionId
		record.Reason = diagnosticlog.Reason(e.Error())
		record.Fingerprint = diagnosticlog.Fingerprint([]byte(e.Error()))
	}
	s.diagnostics.Write(record)
	if !s.connected && s.issue == e.Error() {
		return e
	}
	s.connected = false
	s.issue = e.Error()
	s.bumpLocked()
	return e
}

type discovery struct {
	DistributionVersion string `json:"distribution_version"`
	Schema              string `json:"schema_version"`
	Endpoint            string `json:"endpoint"`
	InstanceID          string `json:"instance_id"`
	PrincipalID         string `json:"principal_id"`
}

func readDiscovery(settings api.RuntimeSettings) (discovery, string, error) {
	dir, e := caelisruntime.Store(settings.CaelisStore)
	if e != nil {
		return discovery{}, "", e
	}
	raw, e := readDiscoveryFile(filepath.Join(dir, "runtime/service/discovery.json"), 65536)
	if e != nil {
		return discovery{}, "", errors.New("Caelis 服务尚未就绪，请在连接设置中启动服务")
	}
	var d discovery
	if json.Unmarshal(raw, &d) != nil || d.Schema != "caelis.control.service-discovery/v1" || d.PrincipalID == "" {
		return d, "", errors.New("Caelis 服务发现记录不兼容")
	}
	return d, dir, nil
}

func Discover(settings api.RuntimeSettings) (discovery, string, error) {
	d, dir, err := readDiscovery(settings)
	if err != nil {
		return d, "", err
	}
	b, e := readHostFile(filepath.Join(dir, "runtime/service/auth.token"), 65536)
	if e != nil {
		return d, "", errors.New("无法读取本机 Caelis 的受保护凭据")
	}
	return d, strings.TrimSpace(string(b)), nil
}

var required = []string{sessionAssemblyCapability, residentToolSetsCapability, "session-profile-control-v1", "turn-steering-receipts-v1", "session-profiles-v1", "session-hot-configuration-v1", "session-native-execution-v1", "session-workspace-binding-v1", "session-background-activation-v1", "execution-configuration-v1", "session-guardian-review-v1", "runtime-agent-team-v1"}
var errBotIncompatible = errors.New("Caelis 应用协议不兼容，请更新运行时并重启 Caelis 服务")

func initialize(ctx context.Context, c *client) (wire.ServerInfo, error) {
	var i wire.ServerInfo
	e := c.json(ctx, "GET", "/initialize", nil, &i, "", "")
	if e != nil {
		return i, e
	}
	if i.ProtocolVersion != 1 || i.ApiVersion != "v1" || i.EnvelopeVersion != "caelis.control.envelope/v1" || value(i.StoreId) == "" || value(i.InstanceId) == "" {
		return i, errBotIncompatible
	}
	for _, cap := range required {
		if !slices.Contains(i.Capabilities, cap) {
			return i, errBotIncompatible
		}
	}
	return i, nil
}
func Probe(ctx context.Context, settings api.RuntimeSettings) error {
	return ProbeBinding(ctx, settings, "")
}

// ProbeBinding validates the existing identity without registering or activating.
func ProbeBinding(ctx context.Context, settings api.RuntimeSettings, directory string) error {
	if _, e := caelisruntime.Find(settings.CLIPath); e != nil {
		return e
	}
	d, t, e := Discover(settings)
	if e != nil {
		return e
	}
	c, e := newClient(d.Endpoint, t)
	if e != nil {
		return e
	}
	defer c.http.CloseIdleConnections()
	i, e := initialize(ctx, c)
	if e == nil && value(i.InstanceId) != d.InstanceID {
		return errors.New("Caelis 服务已替换，请重新检测")
	}
	if e != nil || directory == "" {
		return e
	}
	b, e := loadBinding(filepath.Join(directory, "application.json"))
	if e != nil {
		return e
	}
	if b.StoreID != "" && (b.StoreID != value(i.StoreId) || b.PrincipalID != d.PrincipalID) {
		return errors.New("所选 Caelis 数据目录与已有 Bot 身份不一致，原有连接保持不变")
	}
	return nil
}

func (s *Session) connect(ctx context.Context, selection ...api.WorkExecutionSettings) error {
	d, token, e := Discover(s.settings)
	if e != nil {
		return e
	}
	host, e := newClient(d.Endpoint, token)
	if e != nil {
		return e
	}
	connected := false
	defer func() {
		if !connected {
			host.http.CloseIdleConnections()
		}
	}()
	info, e := initialize(ctx, host)
	if e != nil {
		return e
	}
	host.residentACP = supportsResidentACP(info)
	if err := s.checkCapabilityAssembly(info); err != nil {
		return err
	}
	if value(info.InstanceId) != d.InstanceID {
		return errors.New("Caelis 服务发现记录已过期")
	}
	s.mu.Lock()
	mismatch := s.state.StoreID != "" && (s.state.StoreID != value(info.StoreId) || s.state.PrincipalID != d.PrincipalID)
	s.mu.Unlock()
	if mismatch {
		return errors.New("Caelis 数据目录或授权主体已改变，原有绑定保持不变")
	}
	s.mu.Lock()
	old := s.client
	s.client = host
	s.info = info
	s.state.StoreID = value(info.StoreId)
	s.state.StoreDirectory = s.settings.CaelisStore
	s.state.PrincipalID = d.PrincipalID
	s.state.Endpoint = d.Endpoint
	s.generation++
	for _, view := range s.state.Views {
		view.CommandCaughtUp = false
	}
	for id, w := range s.state.Workers {
		w.Activity = ""
		w.Unconfirmed = true
		s.state.Workers[id] = w
	}
	if s.streamCancel != nil {
		s.streamCancel()
	}
	s.streamCtx = nil
	s.streamCancel = nil
	s.streams = map[string]bool{}
	s.state.InstanceID = value(info.InstanceId)
	e = s.saveLocked()
	s.mu.Unlock()
	if old != nil {
		old.http.CloseIdleConnections()
	}
	if e != nil {
		return e
	}
	if err := s.defaultNotebookTrust(ctx, host); err != nil {
		s.componentError("notebook_trust", "", err)
	}
	if e = s.ensureSession(ctx, host, selection...); e != nil {
		return e
	}
	s.mu.Lock()
	s.observationBudgets = nil // Only a successful new owner grants new observation attempts.
	if !s.retainedWorkers && s.state.Session.SessionId != "" {
		s.ensureStreamLocked(s.state.Session.SessionId)
	}
	s.mu.Unlock()
	connected = true
	return nil
}
func isRemoteStatus(e error, status int) bool {
	var r *remoteError
	return errors.As(e, &r) && r.Status == status
}

// Detaching observation does not cancel a turn or stop the Host.
func (s *Session) DetachForUpdate(ctx context.Context) error { return s.Close(ctx) }

func (s *Session) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.connected = false
	if s.cancel != nil {
		s.cancel()
	}
	if s.streamCancel != nil {
		s.streamCancel()
	}
	s.bumpLocked()
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
	}
	if err := lockwait.WriteLock(ctx, &s.step); err != nil {
		return err
	}
	defer s.step.Unlock()
	if s.client != nil {
		s.client.http.CloseIdleConnections()
	}
	return nil
}

// Reconnect after an explicit Host replacement, preserving durable identities and
// unknown operations. Connection recovery never resends a user prompt.
func (s *Session) Reconnect(ctx context.Context) error {
	s.mu.Lock()
	s.connected = false
	s.mu.Unlock()
	return s.Connect(ctx)
}

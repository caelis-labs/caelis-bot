// Package bot owns durable identity and finite wakeups, independent of a backend
// conversation, workspace, character asset or renderer.
package bot

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/eventcallback"
	"github.com/caelis-labs/caelis-bot/internal/eventplan"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
)

type Schedule struct {
	OriginRequests []string  `json:"originRequests,omitempty"`
	Runtime        string    `json:"runtime,omitempty"`
	ID             string    `json:"id"`
	Label          string    `json:"label"`
	Prompt         string    `json:"prompt"`
	At             string    `json:"at,omitempty"`
	EveryMinutes   int       `json:"everyMinutes,omitempty"`
	Daily          string    `json:"daily,omitempty"`
	Times          []string  `json:"times,omitempty"`
	Weekdays       []int     `json:"weekdays,omitempty"`
	WindowStart    string    `json:"windowStart,omitempty"`
	WindowEnd      string    `json:"windowEnd,omitempty"`
	TimeZone       string    `json:"timeZone,omitempty"`
	Next           time.Time `json:"next"`
	Enabled        bool      `json:"enabled"`
}
type Wake struct {
	OriginRequests []string            `json:"originRequests,omitempty"`
	Runtime        string              `json:"runtime,omitempty"`
	ID             string              `json:"id"`
	Prompt         string              `json:"prompt"`
	Messages       []string            `json:"messages,omitempty"` // Old pending batches.
	Reminders      []api.ReminderEvent `json:"reminders,omitempty"`
	ScheduleIDs    []string            `json:"scheduleIds"`
	Status         string              `json:"status"` // pending, dispatching, accepted, unknown
}
type State struct {
	Version         int                         `json:"version"`
	Delegations     map[string]delegationIntent `json:"delegations,omitempty"`
	PersonalVersion int                         `json:"personalVersion,omitempty"`
	ID              string                      `json:"id"`
	Schedules       []Schedule                  `json:"schedules"`
	Wake            *Wake                       `json:"wake,omitempty"`
}
type delegationIntent struct {
	Fingerprint string `json:"fingerprint"`
	Task        string `json:"task,omitempty"`
}
type Engine interface {
	Snapshot() api.Snapshot
	Submit(context.Context, api.Submission, []api.InputFile) (api.Receipt, error)
}

// residentState is shared by all provider Sessions of this Bot. In particular,
// a tool completing on an outgoing Session still writes the same Bot records.
type residentState struct {
	daily dailyCycle
	mu    sync.Mutex
	state State
}

type Runtime struct {
	*residentState
	replyRoutes     *replyroute.Store
	review          *reviewController // guarded by step
	diagnostics     *diagnosticlog.Logger
	deliveries      *systemDeliveryLog
	deliveryErr     error
	deliveryWarning sync.Once
	eventWarning    sync.Once
	wakeup          chan struct{}

	userWaiting      atomic.Int32
	events           *eventplan.Engine
	eventsErr        error
	callbacks        *eventcallback.Service
	callbackUnreg    func()
	notebook         *notebook.Vault
	dream            *dreamController  // guarded by step
	idle             *idleConversation // configured before Start
	handoff          *handoffStore     // application-private context seed
	nativeErr        error
	stopped          bool
	step             sync.Mutex
	resultDeliveries workerResultDeliveries
	reportDeliveries workerResultDeliveries
	toolAdmission    sync.Mutex // serializes resident Bot tool entry through a context handoff
	handoffRenewal   sync.Mutex // one native renewal attempt per original call
	paused           bool       // guarded by step; fences update shutdown against wakeups
	path             string
	persistState     func(State) error
	now              func() time.Time
	engine           Engine
	provider         string
	personal         api.PersonalTools
	tasks            api.TaskProvider
	interactions     api.WorkerInteractionPort
	reports          api.TaskReporter
	action           func(string) error
	done             chan struct{}
	cancel           context.CancelFunc

	continuity sync.Mutex // human ingress and final binding adoption; no native reads
}

// ConfigureNotebook binds the resident's workspace before tool admission.
func (r *Runtime) ConfigureNotebook(v *notebook.Vault) { r.notebook = v }

func (r *Runtime) ConfigureWorkerInteractions(port api.WorkerInteractionPort) {
	r.mu.Lock()
	r.interactions = port
	r.mu.Unlock()
}

func New(path string, action func(string) error) (*Runtime, error) {
	return NewForRuntime(path, "codex", action)
}

// NewForRuntime shares Bot identity while retaining each schedule execution target.
func NewForRuntime(path, provider string, action func(string) error) (*Runtime, error) {
	if provider == "" {
		return nil, errors.New("提醒需要明确的运行时")
	}
	r := &Runtime{path: path, provider: provider, now: time.Now, action: action, wakeup: make(chan struct{}, 1), residentState: &residentState{state: State{Version: 1, PersonalVersion: 1, ID: rand.Text(), Schedules: []Schedule{}}}}
	b, e := os.ReadFile(path)
	if e == nil {
		r.state = State{} // Existing files must supply identity; never fill missing fields with new defaults.
		if json.Unmarshal(b, &r.state) != nil || r.state.Version != 1 || r.state.ID == "" || r.state.PersonalVersion > 1 || r.state.PersonalVersion < 0 {
			return nil, errors.New("Bot 记录无法读取，请保留文件并重试")
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	// A process exit pauses missed activation. Repeating schedules resume at the
	// next future slot; due one-offs missed while quit are disabled, never replayed.
	now := r.now()
	for i, s := range r.state.Schedules {
		if s.Runtime == "" {
			s.Runtime = "codex"
			r.state.Schedules[i] = s
		}
		if s.Runtime != provider {
			continue
		}
		if !s.Next.After(now) {
			next, err := nextTime(s, now)
			if err != nil {
				s.Next = now.Add(time.Minute)
				r.state.Schedules[i] = s
				continue
			}
			s.Next = next
			s.Enabled = s.Enabled && !next.IsZero()
			r.state.Schedules[i] = s
		}
	}
	if r.state.Wake != nil && r.state.Wake.Runtime == "" {
		r.state.Wake.Runtime = "codex"
	}
	if r.state.Wake != nil && r.state.Wake.Status == "dispatching" {
		r.state.Wake.Status = "unknown"
	}
	if e := r.saveLocked(); e != nil {
		return nil, e
	}
	r.deliveries, r.deliveryErr = openSystemDeliveries(filepath.Dir(path))
	r.loadProviderState()
	return r, nil
}

// ForProvider binds the same Bot identity and ledgers to another native
// Session, with that provider's own context, schedule and tool transport.
func (r *Runtime) ForProvider(provider string) *Runtime {
	peer := &Runtime{residentState: r.residentState, path: r.path, provider: provider,
		now: r.now, action: r.action, wakeup: make(chan struct{}, 1),
		deliveries: r.deliveries, deliveryErr: r.deliveryErr}
	peer.loadProviderState()
	return peer
}

func (r *Runtime) loadProviderState() {
	r.review = openReview(filepath.Dir(r.path), r.provider)
	r.initEvents()
}

// BindEngine makes the tool bridge available during the native handshake.
// Start enables the resident loop after the route has committed.
func (r *Runtime) BindEngine(engine Engine) {
	r.mu.Lock()
	r.engine = engine
	r.mu.Unlock()
}

func (r *Runtime) State() State {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, _ := json.Marshal(r.state)
	var out State
	_ = json.Unmarshal(b, &out)
	for i := range out.Schedules {
		out.Schedules[i].OriginRequests = nil
	}
	if out.Wake != nil {
		out.Wake.OriginRequests = nil
	}
	return out
}
func (r *Runtime) saveLocked() error {
	if r.persistState != nil {
		return r.persistState(r.state)
	}
	return localstate.Write(r.path, r.state)
}

var identifier = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func (r *Runtime) Upsert(s Schedule) (Schedule, error) {
	s.Runtime = r.provider
	if !identifier.MatchString(s.ID) || strings.TrimSpace(s.Label) == "" || len(s.Label) > 200 || strings.TrimSpace(s.Prompt) == "" || len(s.Prompt) > 16000 {
		return s, errors.New("提醒需要有效标识、标题和内容")
	}
	if err := validateSchedule(&s); err != nil {
		return s, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	index := -1
	for i, old := range r.state.Schedules {
		if old.ID == s.ID {
			if old.Runtime != r.provider {
				return s, errors.New("该提醒属于其他运行时，请切换后管理")
			}
			index = i
			old.OriginRequests = nil
			old.Next = time.Time{}
			old.Enabled = false
			copy := s
			copy.OriginRequests = nil
			copy.Next = time.Time{}
			copy.Enabled = false
			if reflect.DeepEqual(old, copy) {
				return r.state.Schedules[i], nil
			}
			break
		}
	}
	if index < 0 && len(r.state.Schedules) >= 32 {
		return s, errors.New("最多保存 32 项提醒")
	}
	s.Next = time.Time{}
	next, e := nextTime(s, r.now())
	if e != nil {
		return s, e
	}
	if next.IsZero() {
		return s, errors.New("提醒时间必须在未来")
	}
	s.Next = next
	s.Enabled = true
	previous := append([]Schedule(nil), r.state.Schedules...)
	if index < 0 {
		r.state.Schedules = append(r.state.Schedules, s)
	} else {
		r.state.Schedules[index] = s
	}
	if e := r.saveLocked(); e != nil {
		r.state.Schedules = previous
		return s, e
	}
	r.RequestTick()
	return s, nil
}
func (r *Runtime) Remove(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.state.Schedules {
		if s.ID == id && s.Runtime != r.provider {
			return errors.New("该提醒属于其他运行时，请切换后管理")
		}
	}
	old := r.state.Schedules
	r.state.Schedules = nil
	for _, s := range old {
		if s.ID != id {
			r.state.Schedules = append(r.state.Schedules, s)
		}
	}
	// A queued batch is rebuilt without a removed reminder. An already dispatched
	// action cannot be silently recalled; user can use explicit Stop in the UI.
	previousWake := r.state.Wake
	if w := r.state.Wake; w != nil && w.Status == "pending" {
		next := *w
		next.ScheduleIDs = nil
		next.Messages = nil
		next.Reminders = nil
		for i, v := range w.ScheduleIDs {
			if v != id {
				next.ScheduleIDs = append(next.ScheduleIDs, v)
				if i < len(w.Reminders) {
					next.Reminders = append(next.Reminders, w.Reminders[i])
				}
				if i < len(w.Messages) {
					next.Messages = append(next.Messages, w.Messages[i])
				}
			}
		}
		if len(next.ScheduleIDs) == 0 {
			r.state.Wake = nil
		} else {
			next.rebuildLegacyPrompt()
			r.state.Wake = &next
		}
	}
	if e := r.saveLocked(); e != nil {
		r.state.Schedules = old
		r.state.Wake = previousWake
		return e
	}
	r.RequestTick()
	return nil
}

// ConfigureTasks binds the application coordinator, never a provider-specific product.
func (r *Runtime) ConfigureTasks(provider api.TaskProvider, reports api.TaskReporter) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped || r.cancel != nil && r.tasks != nil {
		return errors.New("任务宿主须在启动前绑定")
	}
	r.tasks = provider
	r.reports = reports
	if source, ok := reports.(interface{ SetReportWake(func()) }); ok {
		source.SetReportWake(r.RequestTick)
	}
	r.RequestTick()
	return nil
}
func (r *Runtime) Start(engine Engine) {
	r.step.Lock()
	defer r.step.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil || r.stopped {
		return
	}
	if r.engine == nil {
		r.engine = engine
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.done = make(chan struct{})
	go r.run(ctx)
	if r.idle != nil {
		r.RequestTick()
	}
}
func (r *Runtime) Stop() {
	r.mu.Lock()
	r.stopped = true
	cancel := r.cancel
	unreg := r.callbackUnreg
	r.callbackUnreg = nil
	r.mu.Unlock()
	if unreg != nil {
		unreg()
	}
	if cancel != nil {
		cancel()
	}
	if r.events != nil {
		r.events.Close()
	}
}
func (r *Runtime) Close() {
	r.Stop()
	r.mu.Lock()
	done := r.done
	r.mu.Unlock()
	if done != nil {
		<-done
	}
}

// PauseIfIdle serializes the final idle check with scheduled submissions and task
// reports. A rejected check leaves scheduling on.
func (r *Runtime) PauseIfIdle(guard func() error) error {
	r.step.Lock()
	defer r.step.Unlock()
	if err := guard(); err != nil {
		return err
	}
	r.daily.mu.Lock()
	if r.daily.flight != nil {
		r.daily.flight.cancel()
	}
	r.daily.mu.Unlock()
	r.paused = true
	return nil
}

func (r *Runtime) ResumeAfterUpdate() {
	r.step.Lock()
	r.paused = false
	r.RequestTick()
	r.step.Unlock()
}

// Tick uses wall time after wake to dispatch authorized schedules and reports.
func (r *Runtime) Tick(ctx context.Context) error {
	r.step.Lock()
	if !r.paused && r.idle != nil {
		r.step.Unlock()
		r.checkRenewal(ctx, "")
		r.step.Lock()
	}
	err := r.tickLocked(ctx)
	r.reportEventFault()
	r.mu.Lock()
	reports := r.reports
	r.mu.Unlock()
	r.step.Unlock()
	// Producers may do native reads; their delivery returns through SubmitSystem.
	// A scheduling failure must not starve independently persisted task reports.
	if pending, _ := r.reportWork(reports); pending && ctx.Err() == nil {
		err = errors.Join(err, reports.DeliverTaskReport(ctx))
	}
	if ctx.Err() == nil {
		err = errors.Join(err, r.ReviewContinuity(ctx))
	}
	return err
}

func (r *Runtime) tickLocked(ctx context.Context) (err error) {
	if r.paused {
		return nil
	}
	if r.engine == nil {
		return nil
	}
	if r.userWaiting.Load() != 0 {
		return nil
	}
	if r.legacyHandoff() && r.handoff != nil {
		pending := r.handoff.pending()
		if pending.CallID != "" && pending.Turn != "" && pending.NewSession == "" {
			// Keep queued feedback and scheduled input on their original receipts
			// while the native handoff is reconciled and the destination prepared.
			if err := r.RenewPendingToolHandoff(ctx); err != nil {
				return nil
			}
		}
	}
	// This protocol has no background authority. Keep schedules untouched and
	// never disguise a timer as a user message.
	if p, ok := r.engine.(api.ApplicationCapabilityProvider); ok && !p.ApplicationCapabilities().ScheduledActivation {
		return nil
	}
	// Reconcile an uncertain reminder before any new scheduled activation can
	// replace the latest receipt. Keep the wake unresolved if persistence fails.
	r.mu.Lock()
	w := r.state.Wake
	r.mu.Unlock()
	if w != nil && w.Runtime == r.provider && (w.Status == "unknown" || w.Status == "dispatching") {
		receipt := r.SystemReceipt(w.ID)
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.state.Wake == w && receipt.ID == w.ID && receipt.Outcome == "accepted" {
			next := *w
			next.Status = "accepted"
			r.state.Wake = &next
			if err := r.saveLocked(); err != nil {
				r.state.Wake = w
				return err
			}
		}
		return nil
	}
	// A failed event or callback store must not disable independently persisted reminders.
	scheduleErr := r.tickEvents(ctx)
	callbackErr := r.tickCallbacks(ctx)
	defer func() { err = errors.Join(err, scheduleErr, callbackErr) }()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	r.mu.Lock()
	now := r.now()
	if r.state.Wake != nil && r.state.Wake.Runtime != r.provider && r.state.Wake.Status != "accepted" {
		r.mu.Unlock()
		return nil
	}
	previous := r.state
	changed := false
	if r.state.Wake == nil || r.state.Wake.Status == "accepted" {
		var ids, origins []string
		var reminders []api.ReminderEvent
		textBytes := 0
		for i, s := range r.state.Schedules {
			if s.Runtime != r.provider || !s.Enabled || s.Next.After(now) {
				continue
			}
			if textBytes+len(s.Prompt) > 96000 {
				break
			}
			next, err := nextTime(s, now)
			if err != nil {
				continue
			}
			allowed := scheduleAllowed(s, now)
			// Do not combine known phone work with a different or missing source.
			// A pending batch retains its captured origin through later edits.
			if allowed && len(ids) > 0 && !slices.Equal(origins, s.OriginRequests) {
				continue
			}
			if !changed {
				r.state.Schedules = slices.Clone(r.state.Schedules)
				changed = true
			}
			s.Next = next
			s.Enabled = !next.IsZero()
			r.state.Schedules[i] = s
			if !allowed {
				continue
			}
			ids = append(ids, s.ID)
			origins = s.OriginRequests
			if len(reminders) > 0 {
				textBytes++
			}
			message := s.Label + "：" + s.Prompt
			reminders = append(reminders, api.ReminderEvent{Label: s.Label, Purpose: s.Prompt})
			textBytes += len(message)
			// Caelis grants authorize one schedule per native activation. Leave
			// other due schedules untouched for the next idle tick.
			if _, ok := r.engine.(api.BackgroundGrantRevoker); ok {
				break
			}
		}
		if len(ids) > 0 {
			r.state.Wake = &Wake{Runtime: r.provider, ID: "wake-" + rand.Text(), Reminders: reminders, ScheduleIDs: ids, OriginRequests: slices.Clone(origins), Status: "pending"}
			if e := r.saveLocked(); e != nil {
				r.state = previous
				r.mu.Unlock()
				return e
			}
		}
	}
	if r.state.Wake == nil || r.state.Wake.Status != "pending" {
		var err error
		if changed {
			err = r.saveLocked()
			if err != nil {
				r.state = previous
			}
		}
		r.mu.Unlock()
		return err
	}
	beforePrune := r.state.Wake
	r.prunePendingLocked(now)
	if r.state.Wake != beforePrune {
		if err := r.saveLocked(); err != nil {
			r.state.Wake = beforePrune
			r.mu.Unlock()
			return err
		}
	}
	if r.state.Wake == nil {
		r.mu.Unlock()
		return nil
	}
	if snapshot := r.engine.Snapshot(); !snapshot.CanSend {
		probe, canProbe := r.engine.(api.ReconnectProbe)
		newWake := (previous.Wake == nil || previous.Wake.ID != r.state.Wake.ID) && snapshot.Connection == "offline"
		r.mu.Unlock()
		if newWake && canProbe {
			probe.RequestReconnectProbe()
		}
		return nil
	}
	wake := *r.state.Wake
	r.state.Wake.Status = "dispatching"
	if e := r.saveLocked(); e != nil {
		r.state.Wake.Status = "pending"
		r.mu.Unlock()
		return e
	}
	r.mu.Unlock()
	receipt, e := r.submitSystemLocked(ctx, api.SystemMessage{ID: wake.ID, Text: wake.Prompt, Reminders: wake.Reminders, Source: api.SystemReminder, OriginRequests: wake.OriginRequests, Grants: wake.ScheduleIDs})
	r.mu.Lock()
	defer r.mu.Unlock()
	if receipt.ID != wake.ID {
		e = errors.Join(e, errors.New("reminder receipt identity mismatch"))
	}
	if receipt.ID == wake.ID && receipt.Outcome == "rejected" && receipt.Deferred {
		r.state.Wake.Status = "pending"
	} else if e != nil || receipt.Outcome == "unknown" {
		r.state.Wake.Status = "unknown"
	} else if receipt.Outcome == "accepted" {
		r.state.Wake.Status = "accepted"
	} else {
		r.state.Wake.Status = "pending"
	}
	if save := r.saveLocked(); save != nil {
		return save
	}
	return e
}

func (r *Runtime) Perform(action string) error {
	switch action {
	case "attention", "nod", "celebrate":
	default:
		return errors.New("不支持的角色动作")
	}
	if r.action == nil {
		return errors.New("角色暂不可用")
	}
	return r.action(action)
}
func (r *Runtime) Clock() map[string]string {
	now := r.localNow()
	zone := clockZone(now.Location())
	status := "known"
	if zone == "" {
		status = "unavailable"
	}
	return map[string]string{"now": now.Format(time.RFC3339), "timeZone": zone, "timeZoneStatus": status, "utcOffset": now.Format("-07:00"), "scheduling": "应用常驻时触发；睡眠期间合并；退出后暂停"}
}

func (w *Wake) rebuildLegacyPrompt() {
	if len(w.Messages) > 0 {
		w.Prompt = strings.Join(w.Messages, "\n") + "\nReply exactly " + api.SilentReminder + " if no update."
	}
}

func (r *Runtime) Status() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.deliveryErr != nil {
		return "System notices need recovery; chat remains available. Preserve local data and use the diagnostic report."
	}
	if r.nativeErr != nil && !errors.Is(r.nativeErr, eventplan.ErrWritePending) {
		return "Saved native arrangements need recovery; original data is preserved."
	}
	if r.state.Wake != nil && r.state.Wake.Runtime != r.provider && r.state.Wake.Status != "accepted" {
		return "提醒正在等待其所属运行时连接，不会改用当前运行时。"
	}
	if r.state.Wake != nil && r.state.Wake.Status == "unknown" {
		return "有一次定时任务的发送结果待确认。请重新连接核对；不会自动重复执行。"
	}
	return ""
}

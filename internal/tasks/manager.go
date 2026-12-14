// Package tasks owns Bot workspaces, task admission and finite completion
// reports. Runtime adapters retain native execution facts and approval policy.
package tasks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/botpolicy"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/i18n"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/workerfiles"
)

type record struct {
	FinishedExecution   string                             `json:"finishedExecution,omitempty"`
	FileStorageVersion  int                                `json:"fileStorageVersion,omitempty"`
	InputReferences     map[string][]api.TaskFileReference `json:"inputReferences,omitempty"`
	InputPaths          map[string][]string                `json:"inputPaths,omitempty"`
	Operations          map[string]api.WorkOperationQuery  `json:"operations,omitempty"`
	Requests            []string                           `json:"requests,omitempty"`
	ConfirmedRequests   map[string]bool                    `json:"confirmedRequests,omitempty"`
	UserFollowup        string                             `json:"userFollowup,omitempty"`
	RequestRejections   map[string]string                  `json:"requestRejections,omitempty"`
	RequestOutcomes     map[string]string                  `json:"requestOutcomes,omitempty"`
	RequestFingerprints map[string]string                  `json:"requestFingerprints,omitempty"`
	StartRejection      string                             `json:"startRejection,omitempty"`
	RetiredExecutions   []string                           `json:"retiredExecutions,omitempty"`
	PreviousReports     []reportReceipt                    `json:"previousReports,omitempty"`
	Runtime             string                             `json:"runtime,omitempty"`
	Sequence            int64                              `json:"sequence,omitempty"`
	CreatedAt           int64                              `json:"createdAt,omitempty"`
	Locked              bool                               `json:"locked,omitempty"`
	CompletedAt         int64                              `json:"completedAt,omitempty"`
	LastActivityAt      int64                              `json:"lastActivityAt,omitempty"`
	ActiveAt            int64                              `json:"activeAt,omitempty"`
	Pinned              *bool                              `json:"pinned,omitempty"`
	ExplicitPin         bool                               `json:"explicitPin,omitempty"`
	OriginalPrompt      string                             `json:"originalPrompt,omitempty"`
	View                api.Task                           `json:"view"`
	Provider            string                             `json:"provider"`
	Fingerprint         string                             `json:"fingerprint,omitempty"`
	Execution           string                             `json:"execution,omitempty"`
	ReportText          string                             `json:"reportText,omitempty"`
	ReportID            string                             `json:"reportId,omitempty"`
	ReportState         string                             `json:"reportState,omitempty"`
	StopResolution      string                             `json:"stopResolution,omitempty"`
	UnknownSince        int64                              `json:"unknownSince,omitempty"`
	UnknownNotice       string                             `json:"unknownNotice,omitempty"`
	Activity            string                             `json:"-"`
	chatObservation     chatWorkerObservation
	// An idle continuation can be confirmed before the new native run appears.
	FollowupBaseExecution string            `json:"followupBaseExecution,omitempty"` // legacy workbench receipt
	ContinuationBases     map[string]string `json:"continuationBases,omitempty"`     // request -> prior idle execution
}
type reportReceipt struct {
	ID    string `json:"id"`
	State string `json:"state"`
}
type state struct {
	WatchOrder map[string][]string `json:"watchOrder,omitempty"`
	Sequence   int64               `json:"sequence,omitempty"`
	Version    int                 `json:"version"`
	Records    map[string]*record  `json:"records"`
}

type Manager struct {
	diagnostics          *diagnosticlog.Logger
	finished             func(api.WorkState) error
	reserveFinish        func(string) func()
	operationObserver    func(api.WorkOperation) error
	environmentMu        sync.Mutex
	environmentOps       map[string]*environmentOperation // live target locks, no execution state
	inputMu              sync.Mutex
	inputActive          int
	inputCreated         map[string]os.FileInfo // guarded by inputMu; unpublished cache identities only
	fileStorageUncertain bool                   // guarded by mu; never execution state
	fileCopies           *workerfiles.Outputs
	fileCopiesOnce       sync.Once
	quarantined          map[string]*record
	inputResolver        func(context.Context, string) (api.WorkFileContent, error)
	now                  func() time.Time
	watchlistChanged     func([]api.TaskPreview)
	started              func(context.Context, api.Task)
	mu                   sync.Mutex
	op                   sync.Mutex
	observe              sync.Mutex      // serialize native observation through ledger projection
	inflight             map[string]bool // protected by mu; op still serializes submissions
	paused               bool            // protected by op; updater admission fence
	path, root, provider string
	notebook             string // set before publishing the manager
	work                 api.WorkRuntime
	reports              api.SystemDelivery
	reportWake           func()                     // guarded by mu; non-blocking notification only
	refreshDirty         bool                       // ledger may differ from the last successful save, guarded by mu
	refreshReportChanged bool                       // wake retained until the refresh write succeeds, guarded by mu
	chatWorkerStates     map[string]chatWorkerState // guarded by mu
	chatWorkerSnapshot   atomic.Pointer[chatWorkerSnapshot]
	history              atomic.Pointer[[]historyRow]
	approvalWaits        atomic.Pointer[map[approvalWait]int]
	snapshot             func() api.Snapshot
	localeMu             sync.RWMutex
	locale               func() i18n.Locale
	state                state
	persisted            string
	write                func() error
}

func (m *Manager) SetLocale(f func() i18n.Locale) {
	if m == nil {
		return
	}
	m.localeMu.Lock()
	defer m.localeMu.Unlock()
	m.locale = f
}

func (m *Manager) currentLocale() i18n.Locale {
	if m == nil {
		return i18n.DefaultLocale
	}
	m.localeMu.RLock()
	f := m.locale
	m.localeMu.RUnlock()
	// Invoke host callbacks without holding the locale lock or acquiring the task lock.
	if f != nil {
		if l := f(); l != "" {
			return l
		}
	}
	return i18n.DefaultLocale
}

func (m *Manager) text(key string, args ...map[string]any) string {
	l := m.currentLocale()
	var a map[string]any
	if len(args) > 0 {
		a = args[0]
	}
	return i18n.Text(l, key, a)
}

func Open(path, root, provider string, work api.WorkRuntime, reports api.SystemDelivery, snapshot func() api.Snapshot) (*Manager, error) {
	if !filepath.IsAbs(path) || !filepath.IsAbs(root) || provider == "" || work == nil || reports == nil || snapshot == nil {
		return nil, errors.New(i18n.Text(i18n.DefaultLocale, "host.taskHostConfigIncomplete", nil))
	}
	m := &Manager{now: time.Now, path: path, root: root, provider: provider, work: work, reports: reports, snapshot: snapshot, state: state{Version: 1, Records: map[string]*record{}}}
	if b, e := localstate.ReadAfterWrites(path); e == nil {
		if json.Unmarshal(b, &m.state) != nil || m.state.Version != 1 || m.state.Records == nil {
			return nil, errors.New(m.text("host.taskLedgerUnreadable"))
		}
		m.quarantined = map[string]*record{}
		for id, r := range m.state.Records {
			if r != nil && r.FollowupBaseExecution != "" && r.UserFollowup != "" {
				if r.ContinuationBases == nil {
					r.ContinuationBases = map[string]string{}
				}
				r.ContinuationBases[r.UserFollowup] = r.FollowupBaseExecution
				r.FollowupBaseExecution = ""
			}
			if r != nil && r.View.Status == "unavailable" {
				r.View.Status = "unknown"
			}
			if r == nil || r.View.ID != id || r.Provider == "" {
				m.quarantined[id] = r
				delete(m.state.Records, id)
			}
		}
		encoded, _ := json.MarshalIndent(m.state, "", "  ")
		m.persisted = string(encoded)
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	m.write = m.save
	if router, ok := work.(api.WorkRouter); ok {
		for id, r := range m.state.Records {
			if r.StartRejection != "" {
				continue // The receipt has no native binding to restore.
			}
			runtime := r.Runtime
			if runtime == "" && r.View.Machine == "" {
				runtime = r.Provider
			}
			var err error
			resolved, bindErr := router.BindWork(context.Background(), api.TaskStart{Machine: r.View.Machine}, id, runtime)
			err = bindErr
			if err == nil {
				r.Runtime = resolved
			}
			if err != nil {
				r.View.Status = "unknown"
			}
		}
	}
	if e := m.refresh(); e != nil && !errors.As(e, new(*observationConflict)) {
		return nil, e
	}
	return m, nil
}

func hash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}
func terminal(s string) bool {
	return s == "completed" || s == "failed" || s == "cancelled" || s == "interrupted"
}
func valid(id, text string) bool {
	return len(id) >= 8 && len(id) <= 128 && strings.TrimSpace(text) != "" && len(text) <= 24000
}

// Caller holds mu. A failed save can leave changes for the next passive refresh.
func (m *Manager) save() (err error) {
	defer func() { m.refreshDirty = err != nil }()
	state := m.state
	if len(m.quarantined) > 0 {
		state.Records = make(map[string]*record, len(m.state.Records)+len(m.quarantined))
		for id, r := range m.state.Records {
			state.Records[id] = r
		}
		for id, r := range m.quarantined {
			state.Records[id] = r
		}
	}
	b, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	if string(b) == m.persisted {
		if m.history.Load() == nil {
			m.publishHistory()
		}
		return nil
	}
	if err = localstate.Write(m.path, state); err != nil {
		// A late replacement or a failed parent sync invalidates the
		// equality shortcut, including when the caller rolls back.
		m.persisted = ""
		return err
	}
	m.persisted = string(b)
	m.publishHistory()
	return nil
}

func (m *Manager) SetReportWake(wake func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reportWake = wake
}

// ReportWork uses the product ledger only. Retained Workers can advance
// independently of the resident. A dispatched report only needs reconciliation
// on a resident edge because its receipt belongs to that resident.
func (m *Manager) ReportWork() (pending, poll bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.state.Records {
		if !m.owns(r) {
			continue
		}
		if r.ReportState == "pending" || r.ReportState == "" && !terminal(r.View.Status) {
			return true, true
		}
		if r.ReportState == "dispatching" {
			pending = true
		}
		for _, report := range r.PreviousReports {
			if report.State == "dispatching" {
				pending = true
				break
			}
		}
	}
	return pending, false
}

// Only already-owned executions can enter this ledger. The host router retains
// both providers; an unregistered provider remains inert, with no adopted IDs.
func (m *Manager) refresh() error {
	_, err := m.refreshTasks(nil, nil, true)
	return err
}

func (m *Manager) refreshTasks(currentStatuses map[string]api.WorkState, chatInputs *chatWorkerInputs, requireWrite bool) ([]api.WorkState, error) {
	m.observe.Lock()
	defer m.observe.Unlock()
	states := m.work.WorkStates()
	for i := range states {
		if states[i].Task.Status == "unavailable" {
			states[i].Task.Status = "unknown"
			states[i].TaskEnded = false
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var conflict error
	var receiptRollbacks []func()
	var rejected map[string]bool
	if chatInputs != nil {
		currentStatuses = make(map[string]api.WorkState, len(states))
		rejected = make(map[string]bool)
	}
	// A confirmed start refusal has no native owner. An owner router can still
	// project an unknown placeholder for the receipt's reserved route.
	for _, v := range states {
		if r := m.state.Records[v.Task.ID]; r != nil && r.StartRejection == "" && (!m.owns(r) || r.View.Machine != v.Task.Machine || r.Runtime != "" && v.Runtime != "" && r.Runtime != v.Runtime) {
			// Preserve the original owner; one conflicting observation cannot
			// prevent unrelated tasks and the resident conversation from refreshing.
			m.refreshDirty = m.refreshDirty || r.View.Status != "unknown"
			r.View.Status = "unknown"
			r.Activity = ""
			conflict = &observationConflict{m.text("host.taskConflictOtherRuntime")}
		}
	}
	if _, ok := m.work.(api.WorkRouter); ok {
		observed := map[string]bool{}
		for _, v := range states {
			observed[v.Task.ID] = true
		}
		for id, r := range m.state.Records {
			if m.owns(r) && r.Runtime != "" && !observed[id] && !terminal(r.View.Status) {
				m.refreshDirty = m.refreshDirty || r.View.Status != "unknown"
				r.View.Status = "unknown"
				r.Activity = ""
			}
		}
	}
	var waits map[approvalWait]int
	currentStates := states[:0]
	for _, v := range states {
		if v.Task.ID == "" {
			continue
		}
		r := m.state.Records[v.Task.ID]
		if r == nil {
			r = &record{Runtime: v.Runtime, Provider: m.provider, Fingerprint: v.StartFingerprint, View: v.Task, Execution: v.ExecutionKey, ReportID: v.PreviousReportID, ReportState: v.PreviousReportState}
			m.state.Records[v.Task.ID] = r
			m.refreshDirty, m.refreshReportChanged = true, true
		}
		if r.StartRejection != "" || !m.owns(r) || r.View.Machine != v.Task.Machine || r.Runtime != "" && v.Runtime != "" && r.Runtime != v.Runtime {
			continue
		}
		// The original input receipt is fenced by owner and operation identity,
		// independently of whether the execution sample is current.
		for _, receipt := range []*api.WorkOperation{v.StartReceipt, v.InputReceipt} {
			if receipt != nil && receipt.TaskID == v.Task.ID {
				if rollback := r.applyInputReceipt(*receipt); rollback != nil {
					receiptRollbacks = append(receiptRollbacks, rollback)
				}
			}
		}
		if retiredExecution(r, v) || r.chatObservation.rejects(v) {
			if rejected != nil {
				rejected[v.Task.ID] = true
			}
			continue // Late activity cannot change the execution or close current questions.
		}
		currentStates = append(currentStates, v)
		if v.PendingUserApprovals > 0 && v.Activity == "active" && !v.StopPending && v.ExecutionKey != "" {
			if waits == nil {
				waits = make(map[approvalWait]int)
			}
			waits[approvalWait{v.Task.ID, v.ExecutionKey}] = v.PendingUserApprovals
		}
		if currentStatuses != nil {
			currentStatuses[v.Task.ID] = v
		}
		executionChanged := v.ExecutionKey != "" && r.Execution != v.ExecutionKey
		m.refreshReportChanged = m.refreshReportChanged || r.View.Status != v.Task.Status || executionChanged
		if v.ExecutionKey != "" && v.LegacyExecutionKey != "" && r.Execution == v.LegacyExecutionKey {
			// Rename only an adapter-proven alias. Keep the existing report ID,
			// text and delivery receipt, including unknown delivery, unchanged.
			r.Execution = v.ExecutionKey
			m.refreshDirty = true
			for request, base := range r.ContinuationBases {
				if base == v.LegacyExecutionKey {
					r.ContinuationBases[request] = v.ExecutionKey
				}
			}
			if r.FinishedExecution == v.LegacyExecutionKey {
				r.FinishedExecution = v.ExecutionKey
			}
		}
		if r.Execution != "" && v.ExecutionKey != "" && r.Execution != v.ExecutionKey {
			r.RetiredExecutions = append(r.RetiredExecutions, r.Execution)
			r.ContinuationBases = nil
			if r.ReportID != "" {
				state := r.ReportState
				if state == "pending" {
					state = "observed" // superseded before dispatch
				}
				r.PreviousReports = append(r.PreviousReports, reportReceipt{ID: r.ReportID, State: state})
			}
		}
		if (r.Execution != "" && v.ExecutionKey != "" && r.Execution != v.ExecutionKey) || (terminal(r.View.Status) && !terminal(v.Task.Status)) {
			pin := true
			r.Pinned = &pin
			r.CompletedAt = 0
			r.ActiveAt = m.now().UnixMilli()
			m.promoteWatchLocked(v.Task.ID)
		}
		v.Task.Machine = r.View.Machine
		m.refreshDirty = m.refreshDirty || v.LastActivityAt > r.LastActivityAt || r.StopResolution != v.StopResolution ||
			(r.View != v.Task && !reflect.DeepEqual(r.View, v.Task))
		r.LastActivityAt = max(r.LastActivityAt, v.LastActivityAt)
		r.View = v.Task
		r.Activity = v.Activity
		r.chatObservation.remember(v)
		r.StopResolution = v.StopResolution
		if r.OriginalPrompt == "" {
			r.OriginalPrompt = v.OriginalPrompt
			m.refreshDirty = m.refreshDirty || v.OriginalPrompt != ""
		}
		if v.ExecutionKey != "" && (r.Execution != v.ExecutionKey || r.ReportID == "") {
			if r.Execution != v.ExecutionKey {
				// The uncertainty window belongs to the native execution, not
				// the reusable task handle. A new unknown run gets its own grace.
				r.UnknownSince = 0
			}
			r.Execution = v.ExecutionKey
			r.ReportID = "task-report-" + hash(r.Provider, v.Task.ID, v.ExecutionKey)
			r.ReportText = ""
			r.ReportState = "pending"
			m.refreshDirty = true
		}
		if v.StopAcknowledged && !v.StopPending && (v.Task.Status == "interrupted" || v.Task.Status == "cancelled" || v.Task.Status == "canceled") && r.ReportState == "pending" {
			r.ReportState = "observed"
			m.refreshDirty = true
		}
	}
	for _, r := range m.state.Records {
		if !m.owns(r) {
			continue
		}
		if r.View.Status == "unknown" {
			if r.UnknownSince == 0 {
				r.UnknownSince = m.now().UnixMilli()
				m.refreshDirty = true
			}
		} else if r.UnknownSince != 0 {
			r.UnknownSince = 0
			m.refreshDirty = true
		}
	}
	m.refreshDirty = m.metadataLocked() || m.refreshDirty
	// Mutation admission keeps its persistence checkpoint. Passive refreshes
	// only encode the ledger when they have a durable change to commit.
	if requireWrite || m.refreshDirty || len(receiptRollbacks) != 0 {
		if err := m.write(); err != nil {
			for _, rollback := range slices.Backward(receiptRollbacks) {
				rollback()
			}
			return currentStates, err
		}
	}
	if waits == nil {
		m.approvalWaits.Store(nil)
	} else {
		m.approvalWaits.Store(&waits)
	}
	if chatInputs != nil {
		m.projectChatWorkerStatuses(currentStatuses, rejected, *chatInputs)
	}
	if m.refreshReportChanged && m.reportWake != nil {
		m.reportWake()
	}
	m.refreshReportChanged = false
	return currentStates, conflict
}

func retiredExecution(r *record, v api.WorkState) bool {
	return v.ExecutionKey != "" && (slices.Contains(r.RetiredExecutions, v.ExecutionKey) || v.LegacyExecutionKey != "" && slices.Contains(r.RetiredExecutions, v.LegacyExecutionKey))
}

type observationConflict struct{ message string }

func (e *observationConflict) Error() string { return e.message }

// A registered host route owns its retained backend independently of the
// resident adapter. Direct single-provider fixtures keep their existing scope.
func (m *Manager) owns(r *record) bool {
	if r == nil {
		return false
	}
	if r.Provider == m.provider || r.View.Machine != "" {
		return true
	}
	p, ok := m.work.(api.WorkRouter)
	return ok && r.Runtime != "" && p.OwnsWork(r.Runtime)
}

// LegacySystemReceipts imports notification acknowledgments from pre-unification
// task records. Task ReportState remains the business acknowledgment/read state;
// reconciliation uses the shared delivery port, never the latest UI receipt.
func (m *Manager) LegacySystemReceipts() []api.Receipt {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []api.Receipt
	add := func(id, state string) {
		if id == "" || (state != "delivered" && state != "dispatching") {
			return
		}
		outcome := "unknown"
		if state == "delivered" {
			outcome = "accepted"
		}
		out = append(out, api.Receipt{ID: id, Outcome: outcome})
	}
	for _, r := range m.state.Records {
		if r == nil {
			continue
		}
		add(r.ReportID, r.ReportState)
		for _, previous := range r.PreviousReports {
			add(previous.ID, previous.State)
		}
	}
	return out
}

// HostReportIDs comes only from the native task ledger. A prior version may
// have submitted these exact IDs before the conversation binding tracked their
// origin. The resident adapter imports them before historical projection.
func (m *Manager) HostReportIDs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := []string{}
	for _, r := range m.state.Records {
		if r != nil && r.ReportID != "" && (r.ReportState == "delivered" || r.ReportState == "dispatching") {
			ids = append(ids, r.ReportID)
		}
		if r != nil {
			for _, report := range r.PreviousReports {
				if report.ID != "" && (report.State == "delivered" || report.State == "dispatching") {
					ids = append(ids, report.ID)
				}
			}
		}
	}
	sort.Strings(ids)
	return ids
}

// TaskForReportID resolves only a recorded native task report receipt.
// It does not parse report prose or infer ownership from a current task.
func (m *Manager) TaskForReportID(reportID string) string {
	if reportID == "" {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.state.Records {
		if r == nil || !m.owns(r) {
			continue
		}
		if r.ReportID == reportID {
			return r.View.ID
		}
		for _, previous := range r.PreviousReports {
			if previous.ID == reportID {
				return r.View.ID
			}
		}
	}
	return ""
}
func (m *Manager) ListTasks() []api.Task {
	// Projection is current even if persistence temporarily fails. Mutations and
	// report dispatch retry persistence and never use this read as admission.
	currentStatuses := map[string]api.WorkState{}
	_, _ = m.refreshTasks(currentStatuses, nil, false)
	m.mu.Lock()
	defer m.mu.Unlock()
	type listedTask struct {
		view     api.Task
		activity int64
	}
	listed := make([]listedTask, 0, len(m.state.Records))
	for _, r := range m.state.Records {
		if m.owns(r) {
			v := r.View
			current, observed := currentStatuses[v.ID]
			v.StatusCurrent = observed && v.Status == current.Task.Status && r.Activity == current.Activity &&
				(current.ExecutionKey == "" || current.ExecutionKey == r.Execution) &&
				m.workerStatusCurrent(r, current)
			if r.Runtime != "" {
				v.Runtime = r.Runtime
			}
			v.Result = ""
			// Old CompletedAt/ActiveAt describe dock aging and promotion.
			// Only native activity and recorded creation can date this list.
			activity := max(r.LastActivityAt, r.CreatedAt)
			if r.CreatedAt != 0 {
				v.CreatedAt = time.UnixMilli(r.CreatedAt).UTC().Format(time.RFC3339Nano)
			} else if at, err := time.Parse(time.RFC3339Nano, v.CreatedAt); err == nil {
				activity = max(activity, at.UnixMilli())
			}
			v.LastActivityAt = ""
			if activity > 0 {
				v.LastActivityAt = time.UnixMilli(activity).UTC().Format(time.RFC3339Nano)
			}
			listed = append(listed, listedTask{v, activity})
		}
	}
	sort.Slice(listed, func(i, j int) bool {
		a, b := listed[i], listed[j]
		if a.activity != b.activity {
			return a.activity > b.activity
		}
		return a.view.ID < b.view.ID
	})
	out := make([]api.Task, 0, len(listed))
	for _, entry := range listed {
		out = append(out, entry.view)
	}
	return out
}

func (m *Manager) markInflight(id string, active bool) {
	m.mu.Lock()
	if active {
		if m.inflight == nil {
			m.inflight = map[string]bool{}
		}
		m.inflight[id] = true
	} else {
		delete(m.inflight, id)
	}
	m.mu.Unlock()
}

func (m *Manager) codexInflight(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.state.Records[id]
	return m.inflight[id] && r != nil &&
		(r.Runtime == "codex" || r.Runtime == "" && r.Provider == "codex")
}

func prepareWorkspace(root, id string, loc ...i18n.Locale) (string, error) {
	if e := localstate.EnsurePrivateDirectory(root); e != nil {
		return "", e
	}
	info, e := os.Lstat(root)
	if e != nil {
		return "", e
	}
	l := i18n.DefaultLocale
	if len(loc) > 0 && loc[0] != "" {
		l = loc[0]
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New(i18n.Text(l, "host.taskSymlinkRedirectForbidden", nil))
	}
	r, e := os.OpenRoot(root)
	if e != nil {
		return "", e
	}
	defer r.Close()
	if e = r.Mkdir(id, 0700); e != nil {
		return "", e
	}
	if e = localstate.ProtectDirectory(filepath.Join(root, id)); e != nil {
		return "", e
	}
	return filepath.Join(root, id), nil
}

func (m *Manager) StartTask(ctx context.Context, in api.TaskStart) (task api.Task, err error) {
	if !valid(in.RequestID, in.Prompt) || len(in.Title) > 160 {
		return m.rejectStartBeforeDispatch(in.RequestID, "task_input_invalid", errors.New(m.text("host.taskRequiresParams")))
	}
	id := m.startTaskID(in)
	logPreDispatchRejection := true
	readOriginal := false
	var started func(context.Context, api.Task)
	defer func() {
		if readOriginal {
			// A failed read leaves the known task and original intent unresolved.
			// The explicit reconciliation endpoint can report the read error.
			task, _ = m.readInputReceipt(ctx, task, in.RequestID)
			return
		}
		if logPreDispatchRejection {
			m.logStartRejection(in, id, task, err)
			return
		}
		task, err = m.awaitACPInput(ctx, task, in.RequestID, err)
		if started != nil && task.Outcome != "rejected" && task.Outcome != "conflicted" {
			visible := task
			if !visible.InputPending && (err != nil || visible.Outcome == "unknown") {
				visible.Status, visible.Outcome = "unknown", "unknown"
			}
			started(ctx, visible)
		}
	}()
	finishInputs := m.beginInputPreparation(len(in.Attachments) > 0 || len(in.Files) > 0)
	defer finishInputs()
	in.Files, err = m.inputFiles(ctx, in.Attachments, in.Files)
	if err != nil {
		return m.rejectStartInput(in.RequestID, err)
	}
	in.FileDigests, err = api.WorkInputDigests(in.Files)
	if err != nil {
		return m.rejectStartInput(in.RequestID, err)
	}
	in.Title = taskDisplayTitle(in.Title, in.Prompt)
	release, sameStart, guardErr := m.waitEnvironment(ctx, in.Machine, id)
	if guardErr != nil {
		if sameStart {
			// Another call for this exact start can still be preparing its workspace.
			return api.Task{ID: id, Machine: in.Machine, Status: "unknown", Outcome: "unknown"}, guardErr
		}
		return m.rejectStartBeforeDispatch(in.RequestID, "work_admission_failed", guardErr)
	}
	defer release()
	m.op.Lock()
	defer m.op.Unlock()
	if m.paused {
		return m.rejectStartBeforeDispatch(in.RequestID, "updater_paused", errors.New(m.text("host.installingUpdateRetryLater")))
	}
	if e := m.refresh(); e != nil {
		return m.rejectStartBeforeDispatch(in.RequestID, "task_state_unavailable", e)
	}
	fp := hash(in.Title, in.Prompt)
	if in.Machine != "" {
		fp = hash(in.Title, in.Prompt, in.Machine)
	}
	if in.Workspace != "" {
		fp = hash(in.Title, in.Prompt, in.Workspace)
		if in.Machine != "" {
			fp = hash(in.Title, in.Prompt, in.Workspace, in.Machine)
		}
	}
	if in.Profile != "" {
		fp = hash(fp, in.Profile)
	}
	if in.Effort != "" {
		fp = hash(fp, "effort", in.Effort)
	}
	if len(in.FileDigests) > 0 || len(in.Attachments) > 0 {
		fp = hash(fp, api.WorkFingerprint(in.FileDigests), api.WorkFingerprint(in.Attachments))
	}
	m.mu.Lock()
	if _, ok := m.work.(api.WorkRouter); ok && in.Machine == "" {
		// Stable requests survive a default/secretary switch. Legacy provider IDs
		// remain recognizable; a retry cannot allocate a second native Worker.
		for _, provider := range []string{"codex", "caelis", "antigravity", m.provider} {
			candidate := "task-" + hash(provider, in.RequestID)
			if r := m.state.Records[candidate]; r != nil && m.owns(r) {
				id = candidate
				break
			}
		}
	}
	legacyID := "task-" + hash(in.RequestID)
	if r := m.state.Records[legacyID]; r != nil && m.owns(r) {
		id = legacyID
	}
	if r := m.state.Records[id]; r != nil {
		v := r.View
		owned := m.owns(r)
		same := r.Fingerprint == fp
		reason := r.StartRejection
		m.mu.Unlock()
		if !owned || !same {
			return v, errors.New(m.text("host.sameRequestIdDifferentTask"))
		}
		if reason != "" {
			logPreDispatchRejection = false
			return v, &api.WorkMessageRejection{Code: reason, Cause: errors.New(v.Result)}
		}
		readOriginal = true
		return v, nil
	}
	m.mu.Unlock()
	if e := m.work.WorkAdmission(ctx); e != nil {
		return m.rejectStartBeforeDispatch(in.RequestID, "work_admission_failed", e)
	}
	provider := m.provider
	if source, ok := m.reports.(interface{ ReportRuntime(context.Context) string }); ok {
		provider = source.ReportRuntime(ctx)
	}
	runtime := ""
	if router, ok := m.work.(api.WorkRouter); ok {
		var err error
		runtime, err = router.BindWork(ctx, in, id, "")
		if err != nil {
			var rejected *api.WorkMessageRejection
			if errors.As(err, &rejected) {
				return api.Task{Outcome: "rejected"}, err
			}
			return m.rejectStartBeforeDispatch(in.RequestID, "worker_configuration_invalid", err)
		}
	}
	// Until the task ledger is durable, failures are pre-dispatch. Release only
	// explicit reservations; legacy and unknown execution owners stay bound.
	ledgerWritten := false
	defer func() {
		if !ledgerWritten {
			if rollback, ok := m.work.(api.WorkPreparationRollback); ok {
				err = errors.Join(err, workerAction(m, in.Machine, func() error { return rollback.ReleaseWorkPreparation(id) }))
			}
		}
	}()
	workspace := filepath.Join(m.root, id)
	if in.Machine != "" {
		p, ok := m.work.(api.RemoteWorkspaceRuntime)
		if !ok {
			return m.rejectStartBeforeDispatch(in.RequestID, "environment_unavailable", errors.New("remote work unavailable"))
		}
		var err error
		workspace, err = workerIO(m, in.Machine, func() (string, error) { return p.PrepareRemoteWork(ctx, in, id) })
		if err != nil {
			var rejected *api.WorkMessageRejection
			if errors.As(err, &rejected) {
				return api.Task{Outcome: "rejected"}, err
			}
			return m.rejectStartBeforeDispatch(in.RequestID, "workspace_preparation_failed", err)
		}
		if router, ok := m.work.(api.WorkRouter); ok {
			runtime, err = router.BindWork(ctx, in, id, "")
			if err != nil {
				return m.rejectStartBeforeDispatch(in.RequestID, "workspace_preparation_failed", err)
			}
		}
	} else if in.Workspace != "" {
		var err error
		workspace, err = api.ResolveTaskWorkspace(in.Workspace)
		if err != nil {
			return api.Task{Outcome: "rejected"}, &api.WorkMessageRejection{Code: "workspace_invalid", Cause: err}
		}
		if err := m.checkNotebookWorkspace(workspace); err != nil {
			return m.rejectStartBeforeDispatch(in.RequestID, "workspace_invalid", err)
		}
	}
	if e := workerAction(m, in.Machine, func() error { return m.validateWorkerInputs(ctx, id, in.Files) }); e != nil {
		return api.Task{Outcome: "rejected"}, &api.WorkMessageRejection{Code: "input_validation_failed", Cause: e}
	}
	if m.paused {
		return m.rejectStartBeforeDispatch(in.RequestID, "updater_paused", errors.New(m.text("host.installingUpdateRetryLater")))
	}
	nativeStart := api.WorkStart{TaskStart: in, ID: id, Workspace: workspace, Instructions: botpolicy.WorkerInstructions}
	nativeIntent := nativeStart
	nativeIntent.Machine = ""
	m.mu.Lock()
	pinned := true
	now := m.now().UnixMilli()
	r := &record{Operations: map[string]api.WorkOperationQuery{in.RequestID: {TaskID: id, RequestID: in.RequestID, Kind: "start", Fingerprint: api.WorkFingerprint(nativeIntent)}}, RequestOutcomes: map[string]string{in.RequestID: "unknown"}, Requests: []string{in.RequestID}, Runtime: runtime, CreatedAt: now, ActiveAt: now, Pinned: &pinned, Provider: provider, Fingerprint: fp, OriginalPrompt: in.Prompt, View: api.Task{ID: id, Machine: in.Machine, Title: in.Title, Workspace: workspace, Profile: in.Profile, Status: "unknown", Outcome: "unknown"}}
	r.FileStorageVersion = 1
	r.retainInputFiles(in.RequestID, in.Attachments, in.Files)
	m.state.Sequence++
	r.Sequence = m.state.Sequence
	m.promoteWatchLocked(id)
	m.state.Records[id] = r
	e := m.write()
	if e != nil {
		m.fileStorageUncertain = true
		delete(m.state.Records, id)
	}
	m.mu.Unlock()
	if e != nil {
		return m.rejectStartBeforeDispatch(in.RequestID, "task_persistence_failed", e)
	}
	// Publish the durable pin even if native admission later becomes uncertain.
	ledgerWritten = true
	defer m.notifyWatchlist()
	if in.Workspace == "" && in.Machine == "" {
		workspace, e = prepareWorkspace(m.root, id, m.currentLocale())
	}
	if e != nil {
		m.mu.Lock()
		r.View.Status = "failed"
		r.View.Outcome = "rejected"
		rollback := r.applyInputReceipt(api.WorkOperation{WorkOperationQuery: r.Operations[in.RequestID], Outcome: "rejected", Rejection: "workspace_preparation_failed"})
		r.LastActivityAt = max(r.LastActivityAt, m.now().UnixMilli())
		delete(r.InputPaths, in.RequestID)
		delete(r.InputReferences, in.RequestID)
		saveErr := m.write()
		if saveErr != nil {
			if rollback != nil {
				rollback()
			}
			m.fileStorageUncertain = true
		}
		v := r.View
		m.mu.Unlock()
		return v, &api.WorkMessageRejection{Code: "workspace_preparation_failed", Cause: errors.Join(e, saveErr)}
	}
	m.markInflight(id, true)
	defer m.markInflight(id, false)
	v, e := workerIO(m, in.Machine, func() (api.Task, error) { return m.work.StartWork(ctx, nativeStart) })
	logPreDispatchRejection = startRefusalWithoutBinding(v, e)
	var result api.Task
	var captureErr error
	if logPreDispatchRejection {
		result, captureErr = m.settleStartRefusal(id, e)
	} else {
		result, captureErr = m.capture(id, v, e)
		if v.ID == id && (v.Outcome == "accepted" && e == nil || v.Outcome == "rejected" && definiteWorkRejection(e)) {
			m.mu.Lock()
			receipt := api.WorkOperation{WorkOperationQuery: r.Operations[in.RequestID], Outcome: v.Outcome, Rejection: inputRejectionCode(e)}
			captureErr = errors.Join(captureErr, m.saveInputReceipt(r, receipt))
			m.mu.Unlock()
		}
	}
	if result.Outcome == "rejected" || result.Outcome == "conflicted" {
		captureErr = errors.Join(captureErr, m.releaseRejectedInputFiles(id, in.RequestID))
	}
	if result.ID == id && (v.ID == "" || v.ID == id) {
		started = m.started
	}
	return result, captureErr
}

func definiteWorkRejection(err error) bool {
	var rejected *api.WorkMessageRejection
	return err == nil || errors.As(err, &rejected)
}

func taskDisplayTitle(title, prompt string) string {
	title = strings.TrimSpace(title)
	if title != "" {
		return title
	}
	line := ""
	for _, part := range strings.Split(prompt, "\n") {
		line = strings.TrimSpace(part)
		if line != "" {
			break
		}
	}
	runes := []rune(line)
	if len(runes) > 38 {
		return string(runes[:38]) + "…"
	}
	return line
}

// ObserveStarts emits one presentation event for a newly allocated task.
func (m *Manager) ObserveStarts(started func(api.Task)) {
	m.op.Lock()
	defer m.op.Unlock()
	m.started = func(_ context.Context, task api.Task) { started(task) }
}

// ObserveStartsWithContext preserves the original Bot tool invocation for
// presentation routing without making the Worker task a channel-specific object.
func (m *Manager) ObserveStartsWithContext(started func(context.Context, api.Task)) {
	m.op.Lock()
	defer m.op.Unlock()
	m.started = started
}

func (m *Manager) capture(id string, v api.Task, callErr error) (api.Task, error) {
	view, _, err := m.captureObserved(id, v, callErr)
	return view, err
}

// Return the same accepted observations used for this refresh. A retained
// record can still name a prior execution when current evidence is missing.
func (m *Manager) captureObserved(id string, v api.Task, callErr error) (api.Task, []api.WorkState, error) {
	states, err := m.refreshTasks(nil, nil, true)
	if err != nil {
		callErr = errors.Join(callErr, err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.state.Records[id]
	if v.ID != "" && v.ID != id {
		return r.View, nil, errors.Join(callErr, errors.New(m.text("host.runtimeReturnedDifferentTask")))
	}
	var rejection *api.WorkMessageRejection
	if r.View.Status == "unknown" && errors.As(callErr, &rejection) && rejection.Code == "profile_unavailable" {
		r.View.Status, r.View.Outcome = "failed", "rejected"
		r.LastActivityAt = max(r.LastActivityAt, m.now().UnixMilli())
	}
	if e := m.write(); e != nil {
		callErr = errors.Join(callErr, e)
	}
	out := r.View
	if v.ID == id && v.Outcome != "" {
		out.InputPending = v.InputPending
		out.Outcome = v.Outcome
	}
	return out, states, callErr
}
func (m *Manager) owned(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.state.Records[id]
	if r == nil || !m.owns(r) {
		return errors.New(m.text("host.onlyOperateBotCreatedTasks"))
	}
	return nil
}
func (m *Manager) ReadTask(ctx context.Context, id string) (api.Task, error) {
	if m.codexInflight(id) {
		// The adapter's ReadWork shares its submission lock. During an admitted
		// submission, WorkStates is the non-dispatching live projection.
		if err := m.owned(id); err != nil {
			return api.Task{}, err
		}
		if err := m.refresh(); err != nil {
			return api.Task{}, err
		}
		m.mu.Lock()
		r := m.state.Records[id]
		v := r.View
		var err error
		if terminal(v.Status) && r.ReportState == "pending" {
			r.ReportState = "observed"
			err = m.write()
		}
		m.mu.Unlock()
		return v, err
	}
	machine := m.taskEnvironment(id)
	release, err := m.environmentOperation(ctx, machine)
	if err != nil {
		return api.Task{}, err
	}
	defer release()
	m.op.Lock()
	defer m.op.Unlock()
	if e := m.owned(id); e != nil {
		return api.Task{}, e
	}
	m.mu.Lock()
	r := m.state.Records[id]
	if r.StartRejection != "" {
		v := r.View
		m.mu.Unlock()
		return v, nil // The product receipt is authoritative; no native task exists.
	}
	m.mu.Unlock()
	v, e := workerIO(m, machine, func() (api.Task, error) { return m.work.ReadWork(ctx, id) })
	v, e = m.capture(id, v, e)
	if e == nil && terminal(v.Status) {
		m.mu.Lock()
		if m.state.Records[id].ReportState == "pending" {
			m.state.Records[id].ReportState = "observed"
		}
		e = m.write()
		m.mu.Unlock()
	}
	return v, e
}

// captureMessage keeps this call's evidence separate from the task's older
// display outcome. An arbitrary owner/transport error remains uncertain.
func (m *Manager) captureMessage(id string, v api.Task, callErr error, reconciliation bool) (api.Task, error) {
	outcome := "unknown"
	var rejected *api.WorkMessageRejection
	if !reconciliation && (v.ID == "" || v.ID == id) && errors.As(callErr, &rejected) {
		outcome = "rejected"
		if v.Outcome == "conflicted" {
			outcome = "conflicted"
		}
	} else if callErr == nil && v.ID == id && (v.Outcome == "accepted" || v.Outcome == "rejected" || v.Outcome == "conflicted") {
		outcome = v.Outcome
	}
	out, err := m.capture(id, v, callErr)
	out.Outcome = outcome
	return out, err
}

func (m *Manager) rejectMessage(in api.TaskMessage, err error) (api.Task, error) {
	m.mu.Lock()
	r := m.state.Records[in.ID]
	recorded := r != nil && slices.Contains(r.Requests, in.RequestID)
	m.mu.Unlock()
	if recorded {
		// Refusing this reconciliation call says nothing about an earlier dispatch.
		return api.Task{ID: in.ID, Outcome: "unknown"}, err
	}
	return api.Task{Outcome: "rejected"}, &api.WorkMessageRejection{Cause: err}
}

func (m *Manager) SendTask(ctx context.Context, in api.TaskMessage) (task api.Task, err error) {
	dispatched, allowLiveFollowup := false, false
	defer func() {
		if dispatched && (!api.IsWorkerUserMessage(ctx, in) || !allowLiveFollowup) {
			task, err = m.awaitACPInput(ctx, task, in.RequestID, err)
		}
	}()
	finishInputs := m.beginInputPreparation(len(in.Attachments) > 0 || len(in.Files) > 0)
	defer finishInputs()
	var fileErr error
	in.Files, fileErr = m.inputFiles(ctx, in.Attachments, in.Files)
	if fileErr != nil {
		return m.rejectMessage(in, fileErr)
	}
	in.FileDigests, fileErr = api.WorkInputDigests(in.Files)
	if fileErr != nil {
		return m.rejectMessage(in, fileErr)
	}
	if !valid(in.RequestID, in.Prompt) {
		return m.rejectMessage(in, errors.New(m.text("host.requiresRequestIdAndRequirements")))
	}
	machine := m.taskEnvironment(in.ID)
	release, guardErr := m.environmentOperation(ctx, machine)
	if guardErr != nil {
		return m.rejectMessage(in, guardErr)
	}
	defer release()
	m.op.Lock()
	defer m.op.Unlock()
	if m.paused {
		return m.rejectMessage(in, errors.New(m.text("host.installingUpdateRetryLater")))
	}
	if err := m.refresh(); err != nil {
		return m.rejectMessage(in, err)
	}
	if e := m.owned(in.ID); e != nil {
		return m.rejectMessage(in, e)
	}
	if err := m.reconcileFinishedBeforeInput(in.ID); err != nil {
		return m.rejectMessage(in, err)
	}
	m.mu.Lock()
	if m.state.Records[in.ID].StartRejection != "" {
		m.mu.Unlock()
		return m.rejectMessage(in, errors.New(m.text("host.workerStartRejected")))
	}
	record := m.state.Records[in.ID]
	alreadyRecorded := slices.Contains(record.Requests, in.RequestID)
	workspace := record.View.Workspace
	m.mu.Unlock()
	if !alreadyRecorded {
		if machine == "" && api.WorkerQuestionAnswer(ctx) == "" {
			if err := m.checkNotebookWorkspace(workspace); err != nil {
				return api.Task{Outcome: "rejected"}, err
			}
		}
		if e := workerAction(m, machine, func() error { return m.validateWorkerInputs(ctx, in.ID, in.Files) }); e != nil {
			return m.rejectMessage(in, e)
		}
		// Remote validation releases op while waiting on the original owner.
		if m.paused {
			return m.rejectMessage(in, errors.New(m.text("host.installingUpdateRetryLater")))
		}
	}
	var live api.WorkState
	for _, state := range m.work.WorkStates() {
		if state.Task.ID == in.ID && state.Task.Machine == machine {
			live = state
			break
		}
	}
	m.mu.Lock()
	current := m.state.Records[in.ID]
	runtime := current.Runtime
	if runtime == "" && machine == "" {
		runtime = m.provider
	}
	allowLiveFollowup = live.Task.CanPromptWhileActive && runtime == live.Runtime && !retiredExecution(current, live)
	status := current.View.Status
	duplicate := slices.Contains(current.Requests, in.RequestID)
	if !duplicate && api.WorkerQuestionAnswer(ctx) != "" && current.FinishedExecution != "" && current.FinishedExecution == current.Execution {
		m.mu.Unlock()
		return m.rejectMessage(in, errors.New("original task explicitly finished"))
	}
	if duplicate {
		prior := current.View
		outcome, reason := current.RequestOutcomes[in.RequestID], current.RequestRejections[in.RequestID]
		_, hasQuery := current.Operations[in.RequestID]
		fingerprint, known := current.RequestFingerprints[in.RequestID]
		m.mu.Unlock()
		if known && fingerprint != messageFingerprint(in) {
			if in.SteerToken != "" {
				return api.Task{Outcome: "conflicted"}, errors.New(m.text("host.sameRequestIdDifferentTask"))
			}
			return prior, errors.New(m.text("host.sameRequestIdDifferentTask"))
		}
		if known && settledRequestOutcome(outcome) && (outcome != "rejected" || reason != "" || !hasQuery) {
			prior.Outcome, prior.InputPending, prior.InputRejection = outcome, false, reason
			return prior, nil
		}
		_, readsReceipts := m.work.(api.WorkOperationReader)
		if hasQuery && (readsReceipts || settledRequestOutcome(outcome)) {
			receipt, readErr := workerIO(m, machine, func() (api.WorkOperation, error) {
				return m.reconcileTaskRequest(ctx, in.ID, in.RequestID, false)
			})
			if readErr == nil {
				prior.Outcome, prior.InputPending, prior.InputRejection = receipt.Outcome, receipt.Pending, receipt.Rejection
				return prior, nil
			}
			if !errors.Is(readErr, api.ErrWorkOperationUnsupported) {
				prior.Outcome, prior.InputPending = "unknown", false
				return prior, readErr
			}
		}
		// Older ledgers contain only a boolean confirmation, which cannot
		// distinguish acceptance from rejection. Reconcile the original native
		// receipt rather than inventing an accepted outcome.
		recorded, ok := m.work.(api.RecordedWorkMessage)
		if !ok || !func() bool {
			v, _ := workerIO(m, machine, func() (bool, error) { return recorded.WorkMessageRecorded(in), nil })
			return v
		}() {
			prior.Outcome = "unknown"
			return prior, errors.New("original submission receipt is not confirmed; no Worker prompt was replayed")
		}
		m.markInflight(in.ID, true)
		defer m.markInflight(in.ID, false)
		v, err := workerIO(m, machine, func() (api.Task, error) { return m.work.SendWork(ctx, in) })
		v, err = m.captureMessage(in.ID, v, err, true)
		if v.Outcome == "rejected" || v.Outcome == "conflicted" || err == nil && v.Outcome == "accepted" {
			m.mu.Lock()
			if current.RequestFingerprints == nil {
				current.RequestFingerprints = map[string]string{}
			}
			current.RequestFingerprints[in.RequestID] = messageFingerprint(in)
			if current.Operations == nil {
				current.Operations = map[string]api.WorkOperationQuery{}
			}
			query := api.WorkOperationQuery{TaskID: in.ID, RequestID: in.RequestID, Kind: "send", Fingerprint: api.WorkFingerprint(in)}
			current.Operations[in.RequestID] = query
			receipt := api.WorkOperation{WorkOperationQuery: query, Outcome: v.Outcome, Rejection: inputRejectionCode(err)}
			rollback := current.applyInputReceipt(receipt)
			if saveErr := m.write(); saveErr != nil {
				if rollback != nil {
					rollback()
				}
				err = errors.Join(err, saveErr)
			}
			m.mu.Unlock()
		}
		return v, err
	}
	isFollowup := api.IsWorkerUserMessage(ctx, in)
	// Check the observed execution only for a fresh human submission. A
	// duplicate always reads its original receipt, even after the Turn ends.
	if in.SteerToken != "" {
		if !isFollowup || runtime != live.Runtime || retiredExecution(current, live) ||
			live.CurrentSteerToken() != in.SteerToken || current.unsettledFollowup() != "" {
			m.mu.Unlock()
			return api.Task{Outcome: "rejected"}, &api.WorkMessageRejection{
				Code: "worker_turn_changed", Cause: errors.New("original Worker is no longer available for steering"),
			}
		}
		allowLiveFollowup = true
	}
	if isFollowup && !allowLiveFollowup && (current.unsettledFollowup() != "" || !terminal(status) && status != "idle") {
		m.mu.Unlock()
		return m.rejectMessage(in, errors.New("the original Worker is not ready to continue"))
	}
	if !allowLiveFollowup && (status == "unknown" || status == "pending" || status == "sending") {
		m.mu.Unlock()
		return m.rejectMessage(in, errors.New("original task turn or receipt unresolved; read the original task before continuing"))
	}
	r := m.state.Records[in.ID]
	if !slices.Contains(r.Requests, in.RequestID) {
		priorFollowup := r.UserFollowup
		if isFollowup {
			r.UserFollowup = in.RequestID
		}
		// An idle continuation starts a new execution. Answers and live
		// steering can settle on the current one. Keep the UI receipt separate.
		if api.WorkerQuestionAnswer(ctx) == "" && r.Execution != "" && live.Activity != "active" && (terminal(status) || status == "idle") {
			if r.ContinuationBases == nil {
				r.ContinuationBases = map[string]string{}
			}
			r.ContinuationBases[in.RequestID] = r.Execution
		}
		r.Requests = append(r.Requests, in.RequestID)
		if r.RequestFingerprints == nil {
			r.RequestFingerprints = map[string]string{}
		}
		r.RequestFingerprints[in.RequestID] = messageFingerprint(in)
		if r.Operations == nil {
			r.Operations = map[string]api.WorkOperationQuery{}
		}
		r.Operations[in.RequestID] = api.WorkOperationQuery{TaskID: in.ID, RequestID: in.RequestID, Kind: "send", Fingerprint: api.WorkFingerprint(in)}
		r.retainInputFiles(in.RequestID, in.Attachments, in.Files)
		if e := m.write(); e != nil {
			m.fileStorageUncertain = true
			r.UserFollowup = priorFollowup
			delete(r.ContinuationBases, in.RequestID)
			r.Requests = r.Requests[:len(r.Requests)-1]
			delete(r.Operations, in.RequestID)
			delete(r.RequestFingerprints, in.RequestID)
			m.mu.Unlock()
			return m.rejectMessage(in, e)
		}
	}
	m.mu.Unlock()
	defer m.notifyWatchlist()
	m.markInflight(in.ID, true)
	defer m.markInflight(in.ID, false)
	dispatched = true
	v, e := workerIO(m, machine, func() (api.Task, error) { return m.work.SendWork(ctx, in) })
	v, e = m.captureMessage(in.ID, v, e, false)
	if v.Outcome == "rejected" || v.Outcome == "conflicted" {
		e = errors.Join(e, m.releaseRejectedInputFiles(in.ID, in.RequestID))
	}
	if v.Outcome == "rejected" || v.Outcome == "conflicted" || e == nil && v.Outcome == "accepted" {
		m.mu.Lock()
		receipt := api.WorkOperation{WorkOperationQuery: r.Operations[in.RequestID], Outcome: v.Outcome, Rejection: inputRejectionCode(e)}
		e = errors.Join(e, m.saveInputReceipt(r, receipt))
		m.mu.Unlock()
	}
	return v, e
}

func (m *Manager) StopTask(ctx context.Context, id string) (api.Task, error) {
	return m.stopTask(ctx, id, "")
}

func (m *Manager) StopTaskAt(ctx context.Context, id, token string) (api.Task, error) {
	if token == "" {
		return api.Task{Outcome: "rejected"}, errors.New("original_worker_execution_required")
	}
	return m.stopTask(ctx, id, token)
}

func (m *Manager) stopTask(ctx context.Context, id, token string) (api.Task, error) {
	if m.codexInflight(id) {
		// StopWork cancels the adapter's capacity wait before acquiring its
		// submission lock. Do not wait behind this task's Manager submission.
		if err := m.owned(id); err != nil {
			return api.Task{}, err
		}
		v, err := m.stopWork(ctx, id, token)
		return m.capture(id, v, err)
	}
	m.op.Lock()
	defer m.op.Unlock()
	if e := m.owned(id); e != nil {
		return api.Task{}, e
	}
	v, e := workerIO(m, m.taskEnvironment(id), func() (api.Task, error) { return m.stopWork(ctx, id, token) })
	return m.capture(id, v, e)
}

// Delivery can arrive after a continuation or report dispatch. A read
// acknowledges only its own pending report, never a native delivery attempt.
func (m *Manager) confirmReportRead(v api.WorkState) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.state.Records[v.Task.ID]
	if !m.owns(r) || r.ReportState != "pending" || r.Runtime != v.Runtime || r.View.Machine != v.Task.Machine ||
		r.Execution != v.ExecutionKey || r.View.Status != v.Task.Status || r.View.Outcome != v.Task.Outcome || r.View.Result != v.Task.Result || !m.workerStatusCurrent(r, v) {
		return
	}
	r.ReportState = "observed"
	if err := m.write(); err != nil {
		// Retain the actual read in memory for the next checkpoint, just
		// like ReadTask. Never synthesize an accepted delivery receipt.
		m.diagnostics.Write(diagnosticlog.Record{Component: "tasks", Code: "report_observation_unsaved", Reason: localstate.DescribeFailure(err).Reason()})
	}
}

// DeliverTaskReport is finite: native generation -> one durable dispatch.
// Uncertain delivery is only reconciled, never automatically resubmitted.
func (m *Manager) DeliverTaskReport(ctx context.Context) error {
	taskID, message, err := m.prepareTaskReport()
	if err != nil || message.ID == "" {
		return err
	}
	// Never hold the task operation gate while waiting for resident admission.
	// A human continuation may advance the execution; settle only the original ID.
	receipt, e := m.reports.SubmitSystem(ctx, message)
	m.mu.Lock()
	defer m.mu.Unlock()
	selected := m.state.Records[taskID]
	if selected == nil {
		return e
	}
	id := message.ID
	if selected.ReportID == id {
		m.settleReportLocked(id, &selected.ReportState, receipt)
	} else {
		for i := range selected.PreviousReports {
			if selected.PreviousReports[i].ID == id {
				m.settleReportLocked(id, &selected.PreviousReports[i].State, receipt)
				if selected.PreviousReports[i].State == "pending" {
					selected.PreviousReports[i].State = "observed" // superseded before dispatch
				}
			}
		}
	}
	return errors.Join(e, m.write())
}

func (m *Manager) settleReportLocked(id string, state *string, receipt api.Receipt) {
	if receipt.ID != id {
		return
	}
	switch receipt.Outcome {
	case "accepted":
		*state = "delivered"
	case "rejected":
		if receipt.Deferred {
			*state = "pending"
			return
		}
		if *state != "rejected" {
			m.diagnostics.Write(diagnosticlog.Record{Component: "tasks", Code: "report_rejected", Item: id})
		}
		*state = "rejected"
	}
}

func (m *Manager) prepareTaskReport() (string, api.SystemMessage, error) {
	m.op.Lock()
	defer m.op.Unlock()
	if m.paused {
		return "", api.SystemMessage{}, nil
	}
	if e := m.refresh(); e != nil {
		return "", api.SystemMessage{}, e
	}
	current := m.snapshot().CanSend
	ready := func(string) bool { return current }
	if source, ok := m.reports.(interface{ ReportReady(string) bool }); ok {
		ready = source.ReportReady
	}
	m.mu.Lock()
	changed := false
	var selected *record
	for _, r := range m.state.Records {
		if !m.owns(r) {
			continue
		}
		if r.ReportState == "dispatching" {
			m.settleReportLocked(r.ReportID, &r.ReportState, m.reports.SystemReceipt(r.ReportID))
			changed = changed || r.ReportState != "dispatching"
		}
		for i := range r.PreviousReports {
			previous := &r.PreviousReports[i]
			if previous.State == "dispatching" {
				m.settleReportLocked(previous.ID, &previous.State, m.reports.SystemReceipt(previous.ID))
				if previous.State == "pending" {
					previous.State = "observed"
				}
				changed = changed || previous.State != "dispatching"
			}
		}
		if terminal(r.View.Status) && r.ReportState == "pending" && r.ReportID != "" &&
			(selected == nil || r.View.ID < selected.View.ID) && ready(r.Provider) {
			selected = r
		}
	}
	if changed {
		if e := m.write(); e != nil {
			m.mu.Unlock()
			return "", api.SystemMessage{}, e
		}
	}
	if selected == nil {
		m.mu.Unlock()
		return "", api.SystemMessage{}, nil
	}
	id := selected.ReportID
	text := fmt.Sprintf("Task %s is %s.", selected.View.ID, selected.View.Status)
	if selected.StopResolution == "interrupted" {
		text = fmt.Sprintf("Task %s: the original native turn ended interrupted after a stop request. Earlier tool effects remain subject to their native receipts.", selected.View.ID)
	} else if selected.StopResolution != "" {
		text = fmt.Sprintf("Task %s: stop was requested, but its original native turn ended %s without confirmed timely interruption. The native result may have taken effect.", selected.View.ID, selected.StopResolution)
	}
	if selected.View.Failure != nil && selected.View.Status == "failed" {
		failure, _ := json.Marshal(selected.View.Failure)
		text += " Failure: " + string(failure)
	}
	if selected.ReportText == "" {
		selected.ReportText = text
	}
	text = selected.ReportText
	selected.ReportState = "dispatching"
	if e := m.write(); e != nil {
		selected.ReportState = "pending"
		m.mu.Unlock()
		return "", api.SystemMessage{}, e
	}
	m.mu.Unlock()
	return selected.View.ID, api.SystemMessage{ID: id, Text: text, Source: api.SystemWorkerResult, ReportRuntime: selected.Provider}, nil
}

var _ api.TaskProvider = (*Manager)(nil)
var _ api.TaskReporter = (*Manager)(nil)

func (m *Manager) TaskMachines() []api.TaskMachine {
	if p, ok := m.work.(api.TaskMachineProvider); ok {
		return p.TaskMachines()
	}
	return []api.TaskMachine{}
}

// SSH configuration is a host file, never a Worker capability or a grant.
func (m *Manager) SSHConfiguration() (api.SSHConfiguration, error) {
	p, ok := m.work.(interface {
		SSHConfiguration() (api.SSHConfiguration, error)
	})
	if !ok {
		return api.SSHConfiguration{}, errors.New("ssh_unavailable")
	}
	return p.SSHConfiguration()
}

func (m *Manager) WorkerModelProfiles(ctx context.Context, environment string) ([]api.ModelProfile, error) {
	if catalog, ok := m.work.(api.WorkerModelProfileCatalog); ok {
		return catalog.WorkerModelProfiles(ctx, environment)
	}
	return nil, errors.New("Worker model profiles are unavailable")
}

func (m *Manager) QueryWorkerModelProfiles(ctx context.Context, environment string, q api.ModelProfileQuery) (api.ModelProfileListing, error) {
	if catalog, ok := m.work.(api.WorkerModelProfileQuery); ok {
		return catalog.QueryWorkerModelProfiles(ctx, environment, q)
	}
	if q != (api.ModelProfileQuery{}) {
		return api.ModelProfileListing{}, errors.New("source queries are unavailable")
	}
	profiles, err := m.WorkerModelProfiles(ctx, environment)
	return api.ModelProfileListing{Profiles: profiles}, err
}

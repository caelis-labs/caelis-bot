package tasks

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Display density is a native concern; active tasks have no display-count cap.
const CompletedRetention = 30 * time.Minute

func (m *Manager) notifyWatchlist() {
	m.mu.Lock()
	f := m.watchlistChanged
	m.mu.Unlock()
	if f != nil {
		f(m.TaskPreviews())
	}
}

// The same opaque identity fences the durable claim and stale OS dismissal.
func unknownNoticeKey(r *record, id string) string {
	generation := r.Execution
	if generation == "" {
		generation = r.ReportID
	}
	if generation == "" {
		generation = id
	}
	return hash(r.Provider, id, generation)
}

// ClaimUnknownNotices records one alert per original execution before asking
// the native host to show it. A short grace lets automatic owner recovery finish;
// an uncertain task is never retried or replaced to produce this notice.
func (m *Manager) ClaimUnknownNotices() ([]string, error) {
	m.op.Lock()
	defer m.op.Unlock()
	if _, err := m.refreshTasks(nil, nil, false); err != nil {
		var conflict *observationConflict
		if !errors.As(err, &conflict) {
			return nil, err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var claimed []string
	previous := map[string]string{}
	for id, r := range m.state.Records {
		if !m.owns(r) || r.PinBeforeUnbound != nil || r.View.Status != "unknown" || r.UnknownSince == 0 || m.now().Sub(time.UnixMilli(r.UnknownSince)) < 30*time.Second {
			continue
		}
		key := unknownNoticeKey(r, id)
		if r.UnknownNotice == key {
			continue
		}
		previous[id] = r.UnknownNotice
		r.UnknownNotice = key
		claimed = append(claimed, id)
	}
	if len(claimed) > 0 {
		if err := m.write(); err != nil {
			for id, prior := range previous {
				m.state.Records[id].UnknownNotice = prior
			}
			return nil, err
		}
		sort.Strings(claimed)
	}
	return claimed, nil
}

func (m *Manager) activeLocked() int {
	n := 0
	for _, r := range m.state.Records {
		if !m.owns(r) {
			continue
		}
		if r.Activity == "active" {
			n++
			continue
		}
		if r.Activity == api.WorkActivityOwnerUnavailable {
			continue
		}
		switch r.View.Status {
		case "pending":
			if r.View.Outcome != "unknown" && r.View.Outcome != "unconfirmed" {
				n++
			}
		case "working", "running", "sending", "stopping", "interrupting", "awaiting_approval", "waiting_approval":
			n++
		}
	}
	return n
}

// An unresolved original execution may still be active even when its owner
// cannot be read. Report this activity separately from confirmed running work.
func (m *Manager) reservedLocked() int {
	n := 0
	for _, r := range m.state.Records {
		if m.owns(r) && r.View.Status == "unknown" && r.Activity != "active" && r.Activity != "idle" && r.Activity != api.WorkActivityOwnerUnavailable {
			n++
		}
	}
	return n
}
func summary(r *record) api.TaskSummary {
	return api.TaskSummary{Machine: r.View.Machine, MachineName: r.View.MachineName, ID: r.View.ID, Title: r.View.Title, Status: r.View.Status, Outcome: r.View.Outcome, Locked: r.Locked, Pinned: r.Pinned != nil && *r.Pinned}
}

// Failure is a searchable result, not a default dock card. Uncertain receipts
// with a session remain visible: a failed-looking transport response is not native rejection.
func watchFailure(status, outcome string) bool {
	return (status == "failed" || status == "rejected") && outcome != "unknown" && outcome != "unconfirmed"
}
func watchSettled(status, outcome string) bool {
	return (terminal(status) || status == "rejected") && outcome != "unknown" && outcome != "unconfirmed"
}

func stoppedStatus(status string) bool {
	switch status {
	case "interrupted", "cancelled", "canceled", "stopped":
		return true
	}
	return false
}

// A live input and an unconfirmed historical receipt have different
// lifetimes. Only the former can keep a stopped execution on the desktop.
func (m *Manager) needsDockAttention(r *record, v *api.WorkState) bool {
	id := r.View.ID
	if m.dockInteractions[id] || m.inflight[id] {
		return true
	}
	if v == nil {
		return false
	}
	// A transcript can retain already answered questions. Once the host
	// has supplied the open cards, its lifecycle takes precedence.
	if m.dockInteractions == nil && slices.ContainsFunc(v.AsyncQuestions, func(item api.Item) bool {
		return item.AsyncExpiresAt == 0 || item.AsyncExpiresAt > m.now().Unix()
	}) {
		return true
	}
	return v.Activity == "active" || v.StopPending || v.Task.InputPending || v.Task.AwaitingInput ||
		slices.ContainsFunc(v.InputReceiptList(), func(op api.WorkOperation) bool { return op.Pending }) ||
		v.PendingUserApprovals > 0 || r.waitingForExecution(*v)
}

// Only the aggregate observation can replace the host's pending set.
// Ordinary catalog refreshes have no authority to clear it.
func (m *Manager) rememberDockInteractions(inputs *chatWorkerInputs) {
	clear(m.dockInteractions)
	if m.dockInteractions == nil {
		m.dockInteractions = make(map[string]bool)
	}
	for id, pending := range inputs.questions {
		if pending {
			m.dockInteractions[id] = true
		}
	}
	for _, a := range inputs.approvals {
		if a.TaskID != "" && !a.HistoryOnly && (a.Status == "pending" || a.Status == "sending") {
			m.dockInteractions[a.TaskID] = true
		}
	}
}

// Hide only an unresolved initial dispatch. Never infer the lack of a
// session from a missing turn or a failed history read.
func (m *Manager) hideUnboundStart(r *record, v *api.WorkState) bool {
	if v != nil && (!v.UnboundStart || v.Task.Status != "unknown" || v.Task.Outcome != "unknown" ||
		v.ExecutionKey != "" || v.TurnKey != "" || v.StopRequested) {
		return false
	}
	if r.Execution != "" || r.ReportID != "" || len(r.Requests) > 1 || m.needsDockAttention(r, v) {
		return false
	}
	if len(r.Requests) == 1 {
		id := r.Requests[0]
		if settledRequestOutcome(r.RequestOutcomes[id]) || r.Operations[id].Kind == "send" {
			return false
		}
	}
	// A temporary loss of the owner cannot undo earlier binding evidence.
	return v != nil || r.PinBeforeUnbound != nil
}

// Legacy records acquire stable pagination order once. Only old unfinished work
// is migrated into the watchlist; historical records remain searchable.
func (m *Manager) metadataLocked(states []api.WorkState, inputs *chatWorkerInputs) bool {
	if inputs != nil {
		m.rememberDockInteractions(inputs)
	}
	observed := make(map[string]*api.WorkState, len(states))
	for i := range states {
		observed[states[i].Task.ID] = &states[i]
	}

	var ids []string
	changed := false
	for id, r := range m.state.Records {
		if r.Sequence == 0 {
			ids = append(ids, id)
		}
		if r.Sequence > m.state.Sequence {
			m.state.Sequence = r.Sequence
			changed = true
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		m.state.Sequence++
		m.state.Records[id].Sequence = m.state.Sequence
		changed = true
	}
	now := m.now()
	retainedSince := now.Add(-CompletedRetention).UnixMilli()
	for _, r := range m.state.Records {
		if r.Pinned == nil {
			p := !watchSettled(r.View.Status, r.View.Outcome)
			r.Pinned = &p
			changed = true
		}
		if !m.owns(r) {
			continue
		}
		v := observed[r.View.ID]
		if m.hideUnboundStart(r, v) {
			if r.PinBeforeUnbound == nil {
				r.PinBeforeUnbound = r.Pinned
				r.Pinned = new(false)
				changed = true
			}
			continue
		}
		if r.PinBeforeUnbound != nil {
			r.Pinned = r.PinBeforeUnbound
			r.PinBeforeUnbound = nil
			changed = true
		}
		if *r.Pinned && watchFailure(r.View.Status, r.View.Outcome) && !r.Locked && !r.ExplicitPin {
			r.Pinned = new(false)
			changed = true
		}
		settled := watchSettled(r.View.Status, r.View.Outcome)
		since := now.UnixMilli()
		if stoppedStatus(r.View.Status) {
			waiting := m.needsDockAttention(r, v)
			// A decision can be restored after the first owner snapshot on
			// restart. Revive only automatic expiry, never a manual dismissal.
			if waiting && r.StoppedExpired {
				r.Pinned = new(true)
				r.StoppedExpired = false
				changed = true
			}
			idle := v != nil && v.Activity == "idle" && v.ExecutionKey != "" && v.ExecutionKey == r.Execution
			settled = !waiting && (settled || idle)
			// Older ledgers repeatedly cleared CompletedAt for unknown delivery.
			// Reuse the owner's activity time when available, never creation time.
			if idle && v.LastActivityAt > 0 && !r.ExplicitPin {
				since = min(since, v.LastActivityAt)
			}
		}
		if !settled {
			if r.CompletedAt != 0 {
				r.CompletedAt = 0
				changed = true
			}
		} else if r.CompletedAt == 0 {
			r.CompletedAt = since
			changed = true
		}
		if !r.Locked && r.CompletedAt > 0 && r.CompletedAt <= retainedSince && (*r.Pinned || r.ExplicitPin) {
			r.Pinned = new(false)
			r.ExplicitPin = false
			r.StoppedExpired = stoppedStatus(r.View.Status)
			changed = true
		}
	}
	return changed
}

// RefreshWatchlist only reads adapter memory and ages the local ledger. No
// worker read, model turn, terminal launch or cancellation is dispatched.
func (m *Manager) RefreshWatchlist() error {
	_, err := m.refreshTasks(nil, nil, false)
	var conflict *observationConflict
	if err == nil || errors.As(err, &conflict) {
		m.notifyWatchlist()
	}
	return err
}

type pageCursor struct {
	Before int64  `json:"before"`
	Filter string `json:"filter"`
}

func (m *Manager) QueryTasks(q api.TaskQuery) (api.TaskPage, error) {
	page := api.TaskPage{Tasks: []api.TaskSummary{}, CompletedRetentionSeconds: int(CompletedRetention.Seconds())}
	if q.Limit == 0 {
		q.Limit = 20
	}
	if q.Limit < 1 || q.Limit > 50 || len(q.Query) > 500 || len(q.Status) > 64 || len(q.Cursor) > 512 {
		return page, errors.New(m.text("host.taskQueryInvalid"))
	}
	q.Query = strings.ToLower(strings.TrimSpace(q.Query))
	pinned := "all"
	if q.Pinned != nil {
		if *q.Pinned {
			pinned = "true"
		} else {
			pinned = "false"
		}
	}
	filter := hash(m.provider, q.Query, q.Status, pinned)
	var cursor pageCursor
	if q.Cursor != "" {
		b, err := base64.RawURLEncoding.DecodeString(q.Cursor)
		if err != nil || json.Unmarshal(b, &cursor) != nil || cursor.Before < 1 || cursor.Filter != filter {
			return page, errors.New(m.text("host.taskCursorInvalid"))
		}
	}
	if err := m.refresh(); err != nil {
		return page, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	page.Running = m.activeLocked()
	page.Reserved = m.reservedLocked()
	var matches []*record
	for _, r := range m.state.Records {
		v := summary(r)
		if !m.owns(r) || q.Status != "" && v.Status != q.Status || q.Pinned != nil && v.Pinned != *q.Pinned || q.Query != "" && !strings.Contains(strings.ToLower(v.ID+"\n"+v.Title+"\n"+r.OriginalPrompt), q.Query) {
			continue
		}
		page.Total++
		if cursor.Before == 0 || r.Sequence < cursor.Before {
			matches = append(matches, r)
		}
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].Sequence > matches[j].Sequence })
	for i, r := range matches {
		if i == q.Limit {
			b, _ := json.Marshal(pageCursor{Before: matches[i-1].Sequence, Filter: filter})
			page.NextCursor = base64.RawURLEncoding.EncodeToString(b)
			break
		}
		page.Tasks = append(page.Tasks, summary(r))
	}
	return page, nil
}

func (m *Manager) PinTask(id string, pinned bool) (api.TaskSummary, error) {
	m.op.Lock()
	defer m.op.Unlock()
	if err := m.refresh(); err != nil {
		return api.TaskSummary{}, err
	}
	if err := m.owned(id); err != nil {
		return api.TaskSummary{}, err
	}
	m.mu.Lock()
	r := m.state.Records[id]
	if r.PinBeforeUnbound != nil || *r.Pinned == pinned && r.ExplicitPin == pinned && !r.StoppedExpired {
		out := summary(r)
		m.mu.Unlock()
		return out, nil
	}
	previous := *r
	r.Pinned = &pinned
	r.ExplicitPin = pinned
	r.StoppedExpired = false
	if !pinned {
		r.Locked = false
	}
	if pinned && (watchSettled(r.View.Status, r.View.Outcome) || stoppedStatus(r.View.Status)) {
		r.CompletedAt = m.now().UnixMilli()
	}
	err := m.write()
	if err != nil {
		*r = previous
	}
	out := summary(r)
	changed := *previous.Pinned != pinned || watchFailure(r.View.Status, r.View.Outcome)
	m.mu.Unlock()
	if err == nil && changed {
		m.notifyWatchlist()
	}
	return out, err
}

func (m *Manager) ObserveWatchlist(changed func([]api.TaskPreview)) {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.watchlistChanged = changed
}

// LockTask keeps a task resident without changing its native execution.
func (m *Manager) LockTask(id string, locked bool) (api.TaskSummary, error) {
	m.op.Lock()
	defer m.op.Unlock()
	if err := m.refresh(); err != nil {
		return api.TaskSummary{}, err
	}
	if err := m.owned(id); err != nil {
		return api.TaskSummary{}, err
	}
	m.mu.Lock()
	r := m.state.Records[id]
	if r.PinBeforeUnbound != nil {
		out := summary(r)
		m.mu.Unlock()
		return out, nil
	}
	previous := *r
	r.Locked = locked
	if locked {
		r.StoppedExpired = false
		pin := true
		r.Pinned = &pin
	}
	// Unlocking a completed task gives the user the normal grace period.
	if terminal(r.View.Status) {
		r.CompletedAt = m.now().UnixMilli()
	}
	err := m.write()
	if err != nil {
		*r = previous
	}
	out := summary(r)
	m.mu.Unlock()
	if err == nil {
		m.notifyWatchlist()
	}
	return out, err
}

// ClearTasks dismisses unlocked items, including active ones, until a new
// native execution or an explicit pin. Locks, history and workers survive.
func (m *Manager) ClearTasks() error {
	m.op.Lock()
	defer m.op.Unlock()
	if err := m.refresh(); err != nil {
		return err
	}
	m.mu.Lock()
	previous := map[string]record{}
	for id, r := range m.state.Records {
		if m.owns(r) && !r.Locked && r.Pinned != nil && *r.Pinned {
			previous[id] = *r
			pin := false
			r.Pinned = &pin
			r.ExplicitPin = false
		}
	}
	err := m.write()
	if err != nil {
		for id, old := range previous {
			m.state.Records[id].Pinned = old.Pinned
			m.state.Records[id].ExplicitPin = old.ExplicitPin
		}
	}
	m.mu.Unlock()
	if err == nil {
		m.notifyWatchlist()
	}
	return err
}

// Manual ordering is independent of the immutable history pagination sequence.
// New native executions go to the front; ordinary polling preserves the order.
func (m *Manager) promoteWatchLocked(id string) {
	if order, ok := m.state.WatchOrder[m.provider]; ok {
		order = slices.DeleteFunc(slices.Clone(order), func(v string) bool { return v == id })
		m.state.WatchOrder[m.provider] = append([]string{id}, order...)
	}
}
func (m *Manager) MoveTask(id, before string) error {
	m.op.Lock()
	defer m.op.Unlock()
	if err := m.refresh(); err != nil {
		return err
	}
	previews := m.TaskPreviews()
	ids := make([]string, 0, len(previews))
	found, target := false, before == ""
	for _, p := range previews {
		if p.ID == id {
			found = true
			continue
		}
		ids = append(ids, p.ID)
		if p.ID == before {
			target = true
		}
	}
	if !found || !target || id == before {
		return errors.New("task order target is unavailable")
	}
	at := len(ids)
	if before != "" {
		at = slices.Index(ids, before)
	}
	ids = slices.Insert(ids, at, id)
	m.mu.Lock()
	if m.state.WatchOrder == nil {
		m.state.WatchOrder = map[string][]string{}
	}
	old, had := m.state.WatchOrder[m.provider]
	m.state.WatchOrder[m.provider] = ids
	err := m.write()
	if err != nil {
		if had {
			m.state.WatchOrder[m.provider] = old
		} else {
			delete(m.state.WatchOrder, m.provider)
		}
	}
	m.mu.Unlock()
	if err == nil {
		m.notifyWatchlist()
	}
	return err
}

// RunningCount uses the same owned activity as the desktop count without
// refreshing task history, reading Worker content, or counting reservations.
func (m *Manager) RunningCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeLocked()
}

// NotebookIdle is a conservative local check, including hidden tasks,
// unconfirmed operations and other resident providers. Never poll a Worker
// or refresh a ledger as a side effect of Notebook maintenance.
func (m *Manager) NotebookIdle() bool {
	if m == nil || !m.op.TryLock() {
		return false
	}
	defer m.op.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.paused || m.refreshDirty || len(m.quarantined) > 0 || len(m.inflight) > 0 {
		return false
	}
	for _, r := range m.state.Records {
		if r == nil || r.Activity == "active" || !terminal(r.View.Status) || r.View.InputPending || r.ReportState == "dispatching" {
			return false
		}
	}
	return true
}

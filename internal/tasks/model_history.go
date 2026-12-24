package tasks

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

type historyRow struct {
	entry             api.TaskHistoryEntry
	prompt, execution string
	created, sequence int64
}

type approvalWait struct{ task, execution string }

// Publish only committed, owned history. Listing must not wait behind an
// adapter's state lock or turn an unrelated observation into a ledger write.
func (m *Manager) publishHistory() {
	rows := make([]historyRow, 0, len(m.state.Records))
	for _, r := range m.state.Records {
		if !m.owns(r) {
			continue
		}
		environment := r.View.Machine
		if environment == "" {
			environment = "local"
		}
		entry := api.TaskHistoryEntry{ID: r.View.ID, Title: r.View.Title, Status: r.View.Status, Environment: environment}
		if r.CreatedAt != 0 {
			entry.CreatedAt = time.UnixMilli(r.CreatedAt).UTC().Format(time.RFC3339Nano)
		}
		rows = append(rows, historyRow{entry: entry, prompt: r.OriginalPrompt, execution: r.Execution, created: r.CreatedAt, sequence: r.Sequence})
	}
	m.history.Store(&rows)
}

// QueryTaskHistory searches the durable ownership ledger, including tasks
// whose desktop cards have expired. A missing legacy creation time stays
// unknown; such entries sort after dated entries by durable sequence and ID.
// createdAfter is inclusive and createdBefore is exclusive.
func (m *Manager) QueryTaskHistory(q api.TaskHistoryQuery) ([]api.TaskHistoryEntry, error) {
	if q.Limit == 0 {
		q.Limit = 20
	}
	if q.Limit < 1 || q.Limit > 50 || q.Offset < 0 || q.Offset > 1000000 || len(q.Query) > 500 || len(q.Status) > 64 || q.Order != "" && q.Order != "asc" && q.Order != "desc" {
		return nil, errors.New("invalid task history query")
	}
	var after, before time.Time
	var err error
	if q.CreatedAfter != "" {
		after, err = time.Parse(time.RFC3339Nano, q.CreatedAfter)
		if err != nil {
			return nil, errors.New("createdAfter must be an RFC3339 timestamp with timezone")
		}
	}
	if q.CreatedBefore != "" {
		before, err = time.Parse(time.RFC3339Nano, q.CreatedBefore)
		if err != nil {
			return nil, errors.New("createdBefore must be an RFC3339 timestamp with timezone")
		}
	}
	if !after.IsZero() && !before.IsZero() && !after.Before(before) {
		return nil, errors.New("createdAfter must precede createdBefore")
	}
	query := strings.ToLower(strings.TrimSpace(q.Query))
	var matches []historyRow
	for _, row := range *m.history.Load() {
		entry := row.entry
		if q.Status != "" && entry.Status != q.Status || query != "" && !strings.Contains(strings.ToLower(entry.ID+"\n"+entry.Title+"\n"+row.prompt), query) {
			continue
		}
		if !after.IsZero() && (row.created == 0 || time.UnixMilli(row.created).Before(after)) || !before.IsZero() && (row.created == 0 || !time.UnixMilli(row.created).Before(before)) {
			continue
		}
		matches = append(matches, row)
	}
	sort.Slice(matches, func(i, j int) bool {
		a, b := matches[i], matches[j]
		if (a.created == 0) != (b.created == 0) {
			return a.created != 0
		}
		if a.created != b.created {
			return a.created > b.created && q.Order != "asc" || a.created < b.created && q.Order == "asc"
		}
		if a.sequence != b.sequence {
			return a.sequence > b.sequence && q.Order != "asc" || a.sequence < b.sequence && q.Order == "asc"
		}
		return a.entry.ID < b.entry.ID
	})
	if q.Offset >= len(matches) {
		return []api.TaskHistoryEntry{}, nil
	}
	end := min(len(matches), q.Offset+q.Limit)
	out := make([]api.TaskHistoryEntry, 0, end-q.Offset)
	// Only project the current wait onto the same committed execution.
	// Never acquire the adapter lock or persist transient approval state.
	waits := m.approvalWaits.Load()
	for _, item := range matches[q.Offset:end] {
		if waits != nil && !terminal(item.entry.Status) {
			item.entry.PendingUserApprovals = (*waits)[approvalWait{item.entry.ID, item.execution}]
		}
		out = append(out, item.entry)
	}
	return out, nil
}

func (m *Manager) ReadTaskConversation(ctx context.Context, id string) (api.TaskConversation, error) {
	machine := m.taskEnvironment(id)
	release, e := m.environmentOperation(ctx, machine)
	if e != nil {
		return api.TaskConversation{}, e
	}
	defer release()
	m.op.Lock()
	defer m.op.Unlock()
	if err := m.owned(id); err != nil {
		return api.TaskConversation{}, err
	}
	m.mu.Lock()
	startRecord := m.state.Records[id]
	startRejection, startView := startRecord.StartRejection, startRecord.View
	m.mu.Unlock()
	if startRejection != "" {
		out := api.TaskConversation{Status: startView.Status, Rejection: startRejection, Messages: []api.TaskConversationMessage{}}
		if _, paged := workerread.Page(ctx); paged {
			out.History = &api.WorkerHistory{Items: []api.Item{}, Paged: true}
		}
		return out, nil
	}
	reader, ok := m.work.(api.WorkConversationReader)
	if !ok {
		return api.TaskConversation{}, errors.New("native task messages are unavailable for this Runtime")
	}
	var view api.Task
	var token string
	var observed api.WorkState
	read := workerread.FromContext(ctx)
	if read != nil {
		read.ResultFingerprint = ""
		read.ConfirmReport = nil
	}
	if _, paged := workerread.Page(ctx); paged {
		// The workbench observes current status independently. In particular,
		// Codex's legacy state read can hydrate all turns before it returns.
		m.mu.Lock()
		view = m.state.Records[id].View
		m.mu.Unlock()
	} else {
		current, err := workerIO(m, machine, func() (api.Task, error) { return m.work.ReadWork(ctx, id) })
		if err != nil {
			return api.TaskConversation{}, err
		}
		view, observed, err = m.conversationState(id, current)
		if err != nil {
			return api.TaskConversation{}, err
		}
		if read != nil && !read.Partial && observed.Task.ID == id {
			token = m.currentResultToken(observed)
		}
	}
	resultOnly := read != nil && read.ResultOnly
	if resultOnly {
		if token == "" || view.Status != "completed" {
			return api.TaskConversation{Status: view.Status, Failure: view.Failure, Rejection: m.taskRejection(id, view)}, nil
		}
		// Ask for the existing owner projection in the same transcript read.
		// A peer without matching turn evidence can still serve history.
		ctx = workerread.WithHistory(ctx)
	}
	messages, err := workerIO(m, machine, func() ([]api.TaskConversationMessage, error) { return reader.ReadWorkConversation(ctx, id) })
	if err != nil {
		return api.TaskConversation{}, err
	}
	if resultOnly {
		messages = workerread.Deliverable(observed, workerread.History(ctx), messages)
	}
	if messages == nil {
		messages = []api.TaskConversationMessage{}
	}
	messages = slices.Clone(messages)
	for i := range messages {
		messages[i].Artifacts = slices.Clone(messages[i].Artifacts)
		for j := range messages[i].Artifacts {
			a := &messages[i].Artifacts[j]
			a.ID = scopeWorkerArtifactID(id, a.ID)
		}
		messages[i].Links = scopeWorkerLinks(id, messages[i].Links)
	}
	// The history reader can observe a newer execution than the initial
	// sample. Keep unverified history readable, but never bind it to that sample.
	if read != nil && token != "" {
		fingerprint := workerread.ResultFingerprint(token, messages)
		if fingerprint != "" && ctx.Err() == nil && m.resultStillCurrent(ctx, id, machine, token) {
			read.ResultFingerprint = fingerprint
			if observed.ExecutionKey != "" {
				read.ConfirmReport = func() { m.confirmReportRead(observed) }
			}
		}
	}
	out := api.TaskConversation{Status: view.Status, Failure: view.Failure, Messages: messages}
	if resultOnly {
		if read.ResultFingerprint == "" {
			out.Messages = nil
			out.Rejection = m.taskRejection(id, view)
			if out.Rejection == "" {
				if history := workerread.History(ctx); history != nil && observed.TurnKey != "" {
					out.Rejection = history.TurnRefusals[observed.TurnKey]
				}
			}
		}
		return out, nil
	}
	if history := workerread.History(ctx); history != nil && history.Items != nil {
		history.Items = scopeWorkerItems(id, history.Items)
		out.History = history
	}
	return out, nil
}

// An unchanged conversation needs no ledger checkpoint. Leave unrelated
// transitions to the watchlist. A changed target still needs the usual
// execution and receipt fences before its result can be acknowledged.
func (m *Manager) conversationState(id string, current api.Task) (api.Task, api.WorkState, error) {
	if current.ID != "" && current.ID != id {
		return api.Task{}, api.WorkState{}, errors.New(m.text("host.runtimeReturnedDifferentTask"))
	}
	m.observe.Lock()
	defer m.observe.Unlock()
	states := m.work.WorkStates()
	m.mu.Lock()
	r := m.state.Records[id]
	for _, v := range states {
		if v.Task.ID != id {
			continue
		}
		if !m.refreshDirty && m.owns(r) && r.matchesConversation(current, v) {
			m.mu.Unlock()
			return v.Task, v, nil
		}
		break
	}
	m.mu.Unlock()

	accepted, err := m.applyObservations(states, nil, nil, false)
	m.mu.Lock()
	defer m.mu.Unlock()
	view := r.View
	if err != nil {
		var failure *localstate.WriteError
		if !errors.As(err, &failure) {
			return api.Task{}, api.WorkState{}, err
		}
		// The owner can still supply messages. Do not mint a fingerprint
		// or acknowledge a report from an uncommitted observation.
		m.diagnostics.Write(diagnosticlog.Record{Component: "tasks", Code: "history_checkpoint_unsaved", Reason: localstate.DescribeFailure(err).Reason()})
		return view, api.WorkState{}, nil
	}
	for _, v := range accepted {
		if v.Task.ID == id && current.ID == id && v.Task.Machine == view.Machine && v.Task.Status == current.Status && v.Task.Result == current.Result {
			return view, v, nil
		}
	}
	return view, api.WorkState{}, nil
}

func (r *record) matchesConversation(current api.Task, v api.WorkState) bool {
	if r.StartRejection != "" || v.Runtime != r.Runtime || v.ExecutionKey != r.Execution ||
		retiredExecution(r, v) || r.chatObservation.rejects(v) || !reflect.DeepEqual(r.View, v.Task) {
		return false
	}
	// Leave new or conflicting receipts to the normal reconciliation path.
	for _, op := range v.InputReceiptList() {
		if r.RequestOutcomes[op.RequestID] != op.Outcome || r.RequestRejections[op.RequestID] != op.Rejection {
			return false
		}
	}
	return current.ID == v.Task.ID && current.Status == v.Task.Status && current.Result == v.Task.Result
}

func (m *Manager) currentResultToken(state api.WorkState) string {
	m.mu.Lock()
	r := m.state.Records[state.Task.ID]
	current := m.owns(r) && r.View.Machine == state.Task.Machine && r.Runtime == state.Runtime && r.Execution == state.ExecutionKey && m.workerStatusCurrent(r, state)
	m.mu.Unlock()
	if !current {
		return ""
	}
	return api.TaskFinishToken(state)
}

func (m *Manager) resultStillCurrent(ctx context.Context, id, machine, token string) bool {
	if machine != "" {
		// WorkStates is a cache on a peer route. Check the original owner
		// after messages without fetching the transcript a second time.
		v, err := workerIO(m, machine, func() (api.WorkObservation, error) { return m.ObserveTask(ctx, id) })
		return err == nil && v.State.Task.StatusCurrent && api.TaskFinishToken(v.State) == token
	}
	for _, state := range m.work.WorkStates() {
		if state.Task.ID == id {
			return m.currentResultToken(state) == token
		}
	}
	return false
}

var _ api.TaskHistoryCatalog = (*Manager)(nil)
var _ api.TaskConversationReader = (*Manager)(nil)

func (m *Manager) taskRejection(id string, view api.Task) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.state.Records[id]
	if r == nil {
		return ""
	}
	if r.StartRejection != "" {
		return r.StartRejection
	}
	if view.Status != "failed" || view.Outcome != "rejected" && view.Outcome != "conflicted" {
		return ""
	}
	for i := len(r.Requests) - 1; i >= 0; i-- {
		req := r.Requests[i]
		if r.RequestOutcomes[req] == view.Outcome {
			if code := r.RequestRejections[req]; code != "" {
				return code
			}
		}
	}
	if view.Outcome == "conflicted" {
		return "native_conflict"
	}
	return "native_rejected"
}

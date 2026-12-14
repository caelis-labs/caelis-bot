package tasks

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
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
	} else if read != nil && read.Observed != nil {
		// Summary already has a fresh observation. Read only the messages,
		// without starting another owner read or acquiring a delivery receipt.
		view = read.Observed.Task
		if view.ID != id || view.Machine != machine || !view.StatusCurrent {
			return api.TaskConversation{}, api.ErrWorkObservationChanged
		}
		token = api.TaskFinishToken(*read.Observed)
	} else {
		current, err := workerIO(m, machine, func() (api.Task, error) { return m.work.ReadWork(ctx, id) })
		var states []api.WorkState
		view, states, err = m.captureObserved(id, current, err)
		if err != nil {
			return api.TaskConversation{}, err
		}
		if read != nil && !read.Partial && current.ID == id {
			for _, state := range states {
				if state.Task.ID != id || state.Task.Machine != machine || state.Task.Status != current.Status || state.Task.Result != current.Result {
					continue
				}
				observed = state
				token = m.currentResultToken(state)
				break
			}
		}
	}
	messages, err := workerIO(m, machine, func() ([]api.TaskConversationMessage, error) { return reader.ReadWorkConversation(ctx, id) })
	if err != nil {
		return api.TaskConversation{}, err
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
	if history := workerread.History(ctx); history != nil && history.Items != nil {
		history.Items = scopeWorkerItems(id, history.Items)
		out.History = history
	}
	return out, nil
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

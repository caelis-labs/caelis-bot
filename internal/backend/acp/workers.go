package acp

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

func (e *Engine) WorkAdmission(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return errors.New("ACP backend closed")
	}
	if e.retained {
		return nil
	}
	call, ok := api.ToolInvocationFromContext(ctx)
	if !ok || call.Provider != e.options.Agent.ID || call.CallID == "" || e.resident.active == nil || e.resident.connection == nil || call.Session != e.resident.Session || call.Turn != e.resident.active.id {
		return &api.WorkMessageRejection{Code: "source_not_authorized", Cause: errors.New("Worker work requires a call from the active ACP resident.")}
	}
	return nil
}

func (e *Engine) StartWork(ctx context.Context, in api.WorkStart) (api.Task, error) {
	if err := lockwait.Lock(ctx, &e.op); err != nil {
		return api.Task{}, err
	}
	defer e.op.Unlock()
	if !filepath.IsLocal(in.ID) || in.ID == "." || len(in.ID) > 160 || in.ID != filepath.Base(in.ID) || strings.ContainsAny(in.ID, "/\\") || in.RequestID == "" || !filepath.IsAbs(in.Workspace) {
		return api.Task{}, rejectWork("workspace_invalid", "A Worker needs an owned workspace and request.")
	}
	intent := in
	intent.Machine = ""
	fp := api.WorkFingerprint(intent)
	e.mu.Lock()
	s := e.workers[in.ID]
	if err := e.unreadableWorkers[in.ID]; err != nil {
		e.mu.Unlock()
		return api.Task{}, err
	}
	if s != nil {
		task := s.Task
		phase := s.Phase
		old, ok := s.Operations[in.RequestID]
		if ok && old.Kind == "start" && old.Fingerprint == fp {
			task.Outcome, task.InputPending, task.InputRejection = old.Outcome, s.receiptPendingLocked(in.RequestID), old.Rejection
			e.mu.Unlock()
			return task, nil
		}
		e.mu.Unlock()
		if !ok && phase == "idle" {
			task.Status, task.Outcome = "unknown", "unknown"
			return task, nil
		}
		task.Outcome = "conflicted"
		return task, rejectWork("native_conflict", "This Worker already has an original binding.")
	}
	e.mu.Unlock()
	if err := e.checkWorkspace(in.Workspace); err != nil {
		return api.Task{}, err
	}
	want := e.options.WorkExecution
	if in.ExecutionOverride != nil {
		want = *in.ExecutionOverride
	}
	if in.Effort != "" {
		want.Effort = in.Effort
	}
	task := api.Task{ID: in.ID, Title: in.Title, Workspace: in.Workspace, Profile: in.Profile, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Status: "unknown", Outcome: "unknown"}
	s = &session{path: filepath.Join(e.options.Directory, "acp-workers", in.ID+".json"), savedSession: savedSession{Version: 1, Phase: "idle", Prompt: in.Prompt, Task: task, Operations: map[string]operation{}}}
	if err := e.open(ctx, s, in.Workspace, want, false); err != nil {
		task.Status, task.Outcome = "failed", "rejected"
		code := "native_rejected"
		if in.Profile != "" {
			code = "profile_unavailable"
		}
		if in.Effort != "" && errors.Is(err, errThoughtLevel) {
			// No session was bound. Preserve the refusal in the host ledger.
			return api.Task{Outcome: "rejected"}, &api.WorkMessageRejection{Code: "worker_effort_unsupported", Cause: err}
		}
		return task, &api.WorkMessageRejection{Code: code, Cause: err}
	}
	defer e.trimIdleWorkers()
	e.mu.Lock()
	e.workers[in.ID] = s
	if s.Task.Profile == "" && s.Execution.Model != "" {
		s.Task.Profile = api.WorkerProfileID(e.options.Agent.ID, s.Execution.Model)
	}
	execution := s.Execution
	execution.Profile = s.Task.Profile
	s.Task.Execution = &execution
	c := s.connection
	e.mu.Unlock()
	if c == nil {
		task.Status, task.Outcome = "failed", "rejected"
		return task, rejectWork("native_rejected", "Original ACP Worker disconnected before input.")
	}
	text := in.Prompt
	retained, err := e.retainInputs(ctx, s, in.RequestID, text, in.Files)
	var blocks []wire.ContentBlock
	if err == nil {
		blocks, err = promptContent(c, text, retained, nil)
	}
	if err != nil {
		e.mu.Lock()
		s.Task.Status, s.Task.Outcome, s.Phase = "failed", "rejected", "failed"
		s.Operations[in.RequestID] = operation{Kind: "start", Fingerprint: fp, Outcome: "rejected"}
		_ = s.save()
		task = s.Task
		e.signal()
		e.mu.Unlock()
		return task, err
	}
	receipt, err := e.dispatch(ctx, s, c, in.RequestID, fp, "start", "", nil, api.Item{ID: in.RequestID, RequestID: in.RequestID, Kind: "user", Text: in.Prompt}, blocks)
	return e.workerDispatchResult(s, receipt, err)
}

func rejectWork(code, message string) error {
	return &api.WorkMessageRejection{Code: code, Cause: errors.New(message)}
}
func (e *Engine) checkWorkspace(workspace string) error {
	if e.options.Notebook == "" {
		return nil
	}
	notebook, err := filepath.EvalSymlinks(e.options.Notebook)
	if err != nil {
		notebook = e.options.Notebook
	}
	directory, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		directory = workspace
	}
	if within(notebook, directory) || within(directory, notebook) {
		return rejectWork("workspace_invalid", "Choose a workspace outside the private Bot Notebook.")
	}
	return nil
}
func within(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (e *Engine) ReadWork(_ context.Context, id string) (api.Task, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.workers[id]; s != nil {
		return e.workerState(s).Task, nil
	}
	return api.Task{}, errors.New("Original ACP Worker is unavailable.")
}
func (e *Engine) WorkMessageRecorded(in api.TaskMessage) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.workers[in.ID]; s != nil {
		_, ok := s.Operations[in.RequestID]
		return ok
	}
	return false
}
func (e *Engine) SendWork(ctx context.Context, in api.TaskMessage) (api.Task, error) {
	if err := lockwait.Lock(ctx, &e.op); err != nil {
		return api.Task{}, err
	}
	defer e.op.Unlock()
	fp := api.WorkFingerprint(in)
	e.mu.Lock()
	s := e.workers[in.ID]
	if s == nil || e.closed {
		e.mu.Unlock()
		return api.Task{}, errors.New("Original ACP Worker is unavailable.")
	}
	task := s.Task
	if old, ok := s.Operations[in.RequestID]; ok {
		r, err := existingReceipt(in.RequestID, fp, old)
		task.Outcome = r.Outcome
		if err == nil {
			task.InputPending, task.InputRejection = s.receiptPendingLocked(in.RequestID), old.Rejection
		}
		e.mu.Unlock()
		return task, err
	}
	if in.RequestID == "" || s.recovering || s.lost || s.active != nil && !s.canPromptWhileActive() {
		e.mu.Unlock()
		task.Outcome = "rejected"
		return task, rejectWork("native_rejected", "The original ACP Worker is active or its last result is uncertain. Read its original receipt.")
	}
	var target *turn
	if s.active != nil && s.connection.v1SteerSupported {
		target = s.active
	}
	if in.SteerToken != "" && (target == nil || in.SteerToken != s.v1SteerToken()) {
		e.mu.Unlock()
		task.Outcome = "rejected"
		return task, rejectWork("worker_turn_changed", "The original ACP Worker turn is no longer active.")
	}
	workspace, want, c := s.Workspace, s.Execution, s.connection
	e.mu.Unlock()
	if target != nil {
		// An active insertion must never launch or reload another child.
		if err := api.ValidateTaskWorkspace(workspace); err != nil {
			task.Outcome = "rejected"
			return task, rejectWork("workspace_unavailable", "The original ACP Worker workspace is unavailable.")
		}
	} else {
		if err := e.open(ctx, s, workspace, want, false); err != nil {
			task.Outcome = "rejected"
			if errors.Is(err, errSessionNotRestorable) {
				return task, &api.WorkMessageRejection{Code: "owner_unavailable", Cause: err}
			}
			return task, err
		}
		defer e.trimIdleWorkers()
		e.mu.Lock()
		c = s.connection
		e.mu.Unlock()
	}
	if c == nil {
		task.Outcome = "rejected"
		return task, rejectWork("native_rejected", "Original ACP Worker disconnected before input.")
	}
	retained, err := e.retainInputs(ctx, s, in.RequestID, in.Prompt, in.Files)
	if err != nil {
		task.Outcome = "rejected"
		return task, err
	}
	blocks, err := promptContent(c, in.Prompt, retained, nil)
	if err != nil {
		task.Outcome = "rejected"
		return task, err
	}
	item := api.Item{ID: in.RequestID, RequestID: in.RequestID, Kind: "user", Text: in.Prompt}
	if target != nil {
		receipt, err := e.dispatchV1WorkerSteer(ctx, s, c, target, fp, item, blocks)
		return e.workerDispatchResult(s, receipt, err)
	}
	receipt, err := e.dispatch(ctx, s, c, in.RequestID, fp, "send", "", nil, item, blocks)
	return e.workerDispatchResult(s, receipt, err)
}

func (e *Engine) workerDispatchResult(s *session, receipt api.Receipt, err error) (api.Task, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	task := e.workerState(s).Task
	task.Outcome = receipt.Outcome
	if op, ok := s.Operations[receipt.ID]; ok {
		// The same request may already have native confirmation.
		task.Outcome = op.Outcome
		task.InputPending = s.receiptPendingLocked(receipt.ID)
		if op.Rejection != "" {
			err = rejectWork(op.Rejection, "The original Worker rejected this input.")
		}
	}
	var rejection *api.WorkMessageRejection
	if err != nil && task.Outcome == "rejected" && !errors.As(err, &rejection) {
		err = &api.WorkMessageRejection{Code: "native_rejected", Cause: err}
	}
	return task, err
}
func (e *Engine) StopWork(ctx context.Context, id string) (api.Task, error) {
	return e.StopWorkRequest(ctx, api.WorkStop{ID: id})
}
func (e *Engine) StopWorkRequest(ctx context.Context, in api.WorkStop) (api.Task, error) {
	if err := lockwait.Lock(ctx, &e.op); err != nil {
		return api.Task{}, err
	}
	defer e.op.Unlock()
	e.mu.Lock()
	s := e.workers[in.ID]
	e.mu.Unlock()
	if s == nil {
		return api.Task{}, errors.New("Original ACP Worker is unavailable.")
	}
	err := e.stopWork(ctx, s, in)
	e.mu.Lock()
	task := s.Task
	// A successful session/cancel write only requests a stop. The task's
	// input outcome cannot acknowledge it, even when that input was accepted.
	task.Outcome = "unknown"
	if op, ok := s.Operations[in.RequestID]; ok && op.Kind == "stop" && op.Fingerprint == api.WorkFingerprint(in) {
		task.Outcome = op.Outcome
	}
	e.mu.Unlock()
	return task, err
}

// Caller holds engine.mu.
func (s *session) unknownDraftWorkerState() bool {
	c := s.connection
	return c != nil && c.usingV2() && (s.Task.Status == "unknown" ||
		c.draftSnapshot != nil && c.draftSnapshot.Unknown != nil)
}

// Caller holds engine.mu.
func (s *session) canPromptWhileActive() bool {
	c := s.connection
	if c == nil || c.rpc == nil || s.recovering || s.lost {
		return false
	}
	select {
	case <-c.rpc.Done():
		return false
	default:
	}
	if t := s.active; t != nil && (t.stopSent || t.stopRequest != "") {
		// Only v2 scopes cancellation to prompts received before the notification.
		// Keep the fence on uncertain writes and all turn-bound steering.
		select {
		case <-t.cancelWritten:
			return c.usingV2() && !c.workerResume
		default:
			return false
		}
	}
	if c.usingV2() {
		// Prompt insertion is session-scoped in every foreground state.
		// A resumed owner must first provide its synchronization snapshot.
		return !c.workerResume
	}
	return s.canSteerV1ActiveLocked()
}

func (e *Engine) workerState(s *session) api.WorkState {
	canPromptWhileActive := s.canPromptWhileActive()
	activity := "idle"
	if s.unknownDraftWorkerState() || s.recovering && s.active == nil {
		activity = ""
	} else if s.active != nil {
		activity = "active"
	} else if s.lost && !s.recovering || s.Phase == "idle" && !canPromptWhileActive {
		activity = api.WorkActivityOwnerUnavailable
	}
	v := api.WorkState{Runtime: e.options.Agent.ID, Task: s.Task, LastActivityAt: s.LastActivityAt, OriginalPrompt: s.Prompt, TurnKey: s.Turn, ExecutionKey: s.Turn, StopExecutionKey: s.workerStopKey(), Activity: activity, StopRequested: s.active != nil && s.active.stopSent, StopPending: s.active != nil && s.active.stopSent, StopResolution: s.StopResolution, StopAcknowledged: s.StopConfirmed}
	v.UnboundStart = s.Session == "" && s.StartRequest != ""
	v.Task.CanPromptWhileActive = canPromptWhileActive
	if canPromptWhileActive && s.connection.v1SteerSupported {
		v.SteerToken = s.v1SteerToken()
	}
	for _, p := range s.approvals {
		card := p.card
		if s.canDecide(p) && card.TaskID == s.Task.ID && card.TurnKey == s.Turn &&
			card.Status == "pending" && !card.HistoryOnly {
			v.PendingUserApprovals++
		}
	}
	if s.recovering && v.Task.Status == "unknown" || s.active == nil && len(s.draftPrompts) > 0 {
		v.Task.Status = "sending"
	}
	if id := s.LastReceipt.ID; id != "" {
		op := s.Operations[id]
		if op.Kind == "send" || op.Kind == "start" {
			q := api.WorkOperationQuery{TaskID: s.Task.ID, RequestID: id, Kind: op.Kind, Fingerprint: op.Fingerprint}
			v.InputReceipt = new(workerOperation(s, q, op))
		}
	}
	if id := s.StartRequest; id != "" {
		op := s.Operations[id]
		v.StartReceipt = new(workerOperation(s, api.WorkOperationQuery{TaskID: s.Task.ID, RequestID: id, Kind: op.Kind, Fingerprint: op.Fingerprint}, op))
	}
	// An overlapping prompt can settle after a newer one becomes LastReceipt.
	// Until its echo is positioned, a v2 input has its own provisional key.
	draft := s.connection != nil && s.connection.usingV2()
	if draft || s.Turn != "" && s.Operations[s.LastReceipt.ID].V1Steer {
		var extra []api.WorkOperation
		for id, op := range s.Operations {
			if id == "" || id == s.StartRequest || id == s.LastReceipt.ID || op.Kind != "send" {
				continue
			}
			if op.Turn != s.Turn && !(draft && op.Turn == s.Session+"/"+id && op.Terminal == "") {
				continue
			}
			extra = append(extra, workerOperation(s, api.WorkOperationQuery{TaskID: s.Task.ID, RequestID: id, Kind: op.Kind, Fingerprint: op.Fingerprint}, op))
		}
		if len(extra) > 0 {
			slices.SortFunc(extra, func(a, b api.WorkOperation) int { return strings.Compare(a.RequestID, b.RequestID) })
			v.InputReceipts = extra
		}
	}
	return v
}
func (e *Engine) WorkStates() []api.WorkState {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]api.WorkState, 0, len(e.workers))
	for _, s := range e.workers {
		out = append(out, e.workerState(s))
	}
	return out
}
func (e *Engine) WorkTerminal(context.Context, string) (api.TerminalTarget, error) {
	return api.TerminalTarget{}, errors.New("This ACP Worker does not expose a terminal attachment.")
}
func (e *Engine) ReadWorkConversation(ctx context.Context, id string) ([]api.TaskConversationMessage, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.workers[id]
	if s == nil {
		return nil, errors.New("Original ACP Worker is unavailable.")
	}
	items := s.Items
	if history := workerread.History(ctx); history != nil {
		before, paged := workerread.Page(ctx)
		if paged {
			end := len(items)
			if before != "" {
				for end > 0 && items[end-1].ID != before {
					end--
				}
				if end == 0 {
					return nil, errors.New("Original ACP history cursor is unavailable.")
				}
				end--
			}
			start := end
			for turns := 0; start > 0 && turns < workerread.PageSize; turns++ {
				start--
				turn := items[start].TurnKey
				for start > 0 && turn != "" && items[start-1].TurnKey == turn {
					start--
				}
			}
			history.Paged = true
			if start > 0 {
				history.Before = items[start].ID
			}
			items = items[start:end]
		}
		history.Items = projectWorkerSessionItems(s, items, false)
		for _, item := range history.Items {
			if item.TurnKey != "" && item.Kind == "tool" && (item.Status == "declined" || item.Status == "rejected") {
				if history.TurnRefusals == nil {
					history.TurnRefusals = make(map[string]string)
				}
				if history.TurnRefusals[item.TurnKey] == "" {
					history.TurnRefusals[item.TurnKey] = "action_declined"
				}
			}
			op, ok := s.workerInputOperation(item)
			if !ok || op.Outcome == "rejected" || op.Outcome != "accepted" && op.Terminal != "interrupted" {
				continue
			}
			switch op.Terminal {
			case "completed", "failed", "interrupted":
				if history.TurnStatuses == nil {
					history.TurnStatuses = make(map[string]string)
				}
				history.TurnStatuses[item.TurnKey] = op.Terminal
			}
		}
		if paged {
			return []api.TaskConversationMessage{}, nil
		}
	}
	out := []api.TaskConversationMessage{}
	for _, item := range items {
		switch {
		case item.Kind == "tool" && item.HasToolResult():
			projected := projectWorkerItemMedia(s, item)
			out = append(out, api.TaskConversationMessage{ID: item.ID, Role: "assistant", Artifacts: projected.Artifacts, Links: projected.Links})
		case (item.Kind == "assistant" || item.Kind == "user") && item.Status == "completed":
			projected := projectWorkerItemMedia(s, item)
			out = append(out, api.TaskConversationMessage{ID: item.ID, Role: item.Kind, Text: item.Text, Artifacts: projected.Artifacts, Links: projected.Links})
		}
	}
	return out, nil
}
func (e *Engine) ReadWorkOperation(_ context.Context, q api.WorkOperationQuery) (api.WorkOperation, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.workers[q.TaskID]; s != nil {
		if op, ok := s.Operations[q.RequestID]; ok && op.Kind == q.Kind && op.Fingerprint == q.Fingerprint {
			return workerOperation(s, q, op), nil
		}
	}
	return api.WorkOperation{WorkOperationQuery: q, Outcome: "unknown"}, nil
}

func workerOperation(s *session, q api.WorkOperationQuery, op operation) api.WorkOperation {
	return api.WorkOperation{WorkOperationQuery: q, Outcome: op.Outcome,
		Pending: op.Outcome == "unknown" && s.receiptPendingLocked(q.RequestID), Rejection: op.Rejection}
}
func (e *Engine) WorkCapabilities(_ context.Context, id string) (api.WorkCapabilities, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if id == "" {
		return e.workCapabilities(nil), nil
	}
	if s := e.workers[id]; s != nil {
		return e.workCapabilities(s), nil
	}
	return api.WorkCapabilities{}, errors.New("Original ACP Worker is unavailable.")
}
func (e *Engine) workCapabilities(s *session) api.WorkCapabilities {
	owner, build := e.options.Agent.ID+":"+api.WorkFingerprint(e.options.Directory), "ACP "+wire.SchemaTag
	if s != nil {
		owner = e.owner(s)
		if s.connection != nil {
			build = s.connection.build
		}
	}
	return api.WorkCapabilities{Contract: api.WorkerContract, Runtime: e.options.Agent.ID, Owner: owner, Build: build, History: true, Observe: true, Interactions: true, Reconcile: true, Files: true, InputMaxFiles: 4, InputMaxFileBytes: maxInputBytes}
}
func (e *Engine) ObserveWork(_ context.Context, id string) (api.WorkObservation, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.workers[id]
	if s == nil {
		return api.WorkObservation{}, errors.New("Original ACP Worker is unavailable.")
	}
	items := projectWorkerSessionItems(s, s.Items[max(0, len(s.Items)-100):], true)
	return api.WorkObservation{Revision: strconv.FormatUint(e.revision, 10), State: e.workerState(s), Approvals: publicApprovals(s), Items: items, Owner: e.workCapabilities(s)}, nil
}

// A prompt's final execution state and insertion outcome are independent.
// Session activity and stop receipts cannot prove insertion.
func (s *session) workerInputOperation(item api.Item) (operation, bool) {
	if item.Kind != "user" || item.RequestID == "" || item.ID != item.RequestID || item.TurnKey == "" {
		return operation{}, false
	}
	op := s.Operations[item.RequestID]
	return op, (op.Kind == "start" || op.Kind == "send") && op.Turn == item.TurnKey
}

func projectWorkerSessionItems(s *session, source []api.Item, bounded bool) []api.Item {
	items := projectWorkerItems(source, bounded)
	for i := range items {
		item := &items[i]
		if item.Status == "pending" || item.Status == "sent" || item.Status == "unknown" {
			op, ok := s.workerInputOperation(*item)
			switch {
			case ok && op.Outcome == "accepted":
				item.Status = "completed"
			case ok && op.Outcome == "rejected":
				item.Status = "rejected"
			case ok && op.Outcome == "sent":
				item.Status = "sent"
			case ok && s.receiptPendingLocked(item.RequestID):
				item.Status = "pending"
			case ok:
				item.Status = "unknown"
			}
		}
		items[i] = projectWorkerItemMedia(s, items[i])
		if item.WorkerTool != nil && item.WorkerTool.Kind == "read" {
			item.WorkerReadLocation = s.WorkerReadLocations[item.ID]
		}
	}
	return items
}

func projectWorkerItems(source []api.Item, bounded bool) []api.Item {
	items := append([]api.Item{}, source...)
	for i := range items {
		if items[i].Kind == "assistant" && items[i].Status == "running" {
			items[i].Status = "inProgress"
		}
		if bounded || items[i].Kind != "assistant" && items[i].Kind != "user" {
			items[i].Text = api.BoundWorkerText(items[i].Text, 32<<10)
		}
		items[i].HistoryID = items[i].ID
	}
	return items
}

func (e *Engine) DecideWork(ctx context.Context, in api.WorkDecision) error {
	if in.TaskID == "" || in.RequestID == "" {
		return api.DecisionValidationError{Message: "The original ACP Worker is unavailable."}
	}
	return e.decide(ctx, in.Decision, &in)
}
func (e *Engine) WorkApprovalURL(context.Context, string, string) (string, error) {
	return "", errors.New("This ACP operation has no approval URL.")
}

// The v2 stop targets the current foreground on this connection. A resume
// cannot prove that a previous stop token still identifies the same activity.
func (s *session) workerStopKey() string {
	if c := s.connection; c != nil && c.usingV2() {
		return s.Turn + "/" + c.stopFence
	}
	return s.Turn
}

func (e *Engine) stopWork(ctx context.Context, s *session, in api.WorkStop) error {
	if in.RequestID == "" {
		return e.interrupt(ctx, s, in.ExecutionKey)
	}
	e.mu.Lock()
	fp := api.WorkFingerprint(in)
	if prior, ok := s.Operations[in.RequestID]; ok {
		e.mu.Unlock()
		_, err := existingReceipt(in.RequestID, fp, prior)
		return err
	}
	if s.active == nil || s.connection == nil || in.ExecutionKey == "" || s.workerStopKey() != in.ExecutionKey {
		e.mu.Unlock()
		return rejectWork("native_conflict", "The original ACP turn is no longer active.")
	}
	if s.active.stopSent || s.active.stopRequest != "" {
		e.mu.Unlock()
		return rejectWork("native_conflict", "A stop has already been sent to the original ACP turn.")
	}
	s.Operations[in.RequestID] = operation{Kind: "stop", Fingerprint: fp, Outcome: "unknown"}
	if err := s.save(); err != nil {
		delete(s.Operations, in.RequestID)
		e.mu.Unlock()
		return err
	}
	s.active.stopRequest = in.RequestID
	turn := s.active.id
	e.mu.Unlock()
	return e.interrupt(ctx, s, turn)
}

// Keep recent continuations warm. Prefer retaining Workers whose agent cannot
// reload a session. Eviction releases only the child, never its saved binding.
const maxIdleWorkerProcesses = 2

// Caller holds op, so a follow-up cannot begin preparing input on a retiring child.
func (e *Engine) trimIdleWorkers() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	var idle []*session
	for _, s := range e.workers {
		c := s.connection
		if c != nil && s.active == nil && s.Task.Status != "sending" && len(s.draftPrompts) == 0 &&
			len(s.recoveryInputs) == 0 && !s.recovering && !s.lost && (c.draftState == "" || c.draftState == "idle") {
			idle = append(idle, s)
		}
	}
	if len(idle) <= maxIdleWorkerProcesses {
		e.mu.Unlock()
		return
	}
	slices.SortFunc(idle, func(a, b *session) int {
		if a.connection.capabilities.LoadSession != b.connection.capabilities.LoadSession {
			if a.connection.capabilities.LoadSession {
				return -1
			}
			return 1
		}
		return a.lastUsed.Compare(b.lastUsed)
	})
	var retired []*connection
	for _, s := range idle[:len(idle)-maxIdleWorkerProcesses] {
		retired = append(retired, s.connection)
		s.connection = nil
	}
	e.signal()
	e.mu.Unlock()
	for _, c := range retired {
		ctx, cancel := context.WithTimeout(e.life, idleAgentShutdownTimeout)
		_ = c.shutdown(ctx)
		cancel()
	}
}

func (e *Engine) trimAfterWorkerTurn() {
	e.op.Lock()
	defer e.op.Unlock()
	e.trimIdleWorkers()
}

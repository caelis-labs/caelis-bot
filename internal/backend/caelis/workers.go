package caelis

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

type invocationKey struct{}
type workerStart struct {
	Profile       wire.SessionProfile `json:"profile"`
	Prompt        string              `json:"prompt"`
	Authorization string              `json:"authorization"`
	Files         []workerInput       `json:"files,omitempty"`
	PrivateMCP    bool                `json:"privateMCP,omitempty"`
}

// The latest outbound prompt owns the Worker generation until its original
// receipt and native turn have both been observed. The preceding turn is only
// history; it cannot confirm or free a later prompt.
type workerSubmission struct {
	OperationID    string   `json:"operationID"`
	BeforePromptID string   `json:"beforePromptID,omitempty"`
	BeforeTurn     string   `json:"beforeTurn,omitempty"`
	BeforeTask     api.Task `json:"beforeTask"`
	Steering       bool     `json:"steering,omitempty"`
}
type worker struct {
	// Frozen before native admission; absent on local/legacy bindings.
	NativeScope string              `json:"nativeScope,omitempty"`
	HostStart   *workIntent         `json:"hostStart,omitempty"`
	Native      bool                `json:"native,omitempty"`
	Binding     wire.SessionBinding `json:"binding"`
	Task        api.Task            `json:"task"`
	Fingerprint string              `json:"fingerprint"`
	PromptID    string              `json:"promptID"`
	Stopped     bool                `json:"stopped"`
	Start       *workerStart        `json:"start,omitempty"`
	Submission  *workerSubmission   `json:"submission,omitempty"`
	Activity    string              `json:"-"`
	Unconfirmed bool                `json:"-"`
}

func (s *Session) workerOperationLocked(operation journal) bool {
	return s.operationTargetLocked(operation) != "resident"
}

func (s *Session) operationTargetLocked(operation journal) string {
	// A Worker can still be waiting for its create receipt and therefore
	// have no native Session ID. Match its durable host intent, never a
	// generic collection path or a model-supplied operation name.
	if operation.Path == "/sessions" && operation.Work != nil && operation.Work.Kind == "start" {
		w, ok := s.state.Workers[operation.Work.TaskID]
		if ok && w.HostStart != nil && *w.HostStart == *operation.Work {
			return "worker:" + operation.Work.TaskID
		}
	}
	for id, worker := range s.state.Workers {
		if sid := worker.Binding.SessionId; sid != "" && sid != s.state.Session.SessionId && strings.HasPrefix(operation.Path, "/sessions/"+idPath(sid)+"/") {
			return "worker:" + id
		}
	}
	return "resident"
}

// The private resident MCP endpoint and a trusted host-owned Worker port
// are the only mutation entry points. Neither accepts model-supplied provenance.
func (s *Session) workerInvocation(ctx context.Context) (private bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() == nil && s.connected && !s.closed {
		if owner, _ := ctx.Value(workOwnerKey{}).(*Session); owner == s {
			return false, nil
		}
		if call, ok := api.ToolInvocationFromContext(ctx); ok && call.CaelisMCP && !s.retainedWorkers && s.state.Session.SessionId != "" {
			return true, nil
		}
	}
	return false, &api.WorkAdmissionError{Code: "source_not_authorized", Cause: errors.New("需要当前助手请求的明确授权来源")}
}

func (s *Session) WorkAdmission(ctx context.Context) error {
	_, err := s.workerInvocation(ctx)
	return err
}

func (w worker) sendReceipt(j journal) *api.WorkOperation {
	return w.boundSendReceipt(w.PromptID, j)
}

// Check the native operation ID and session even for older prompts. A
// principal-wide journal can contain operations from many Worker bindings.
func (w worker) boundSendReceipt(op string, j journal) *api.WorkOperation {
	in := j.Work
	if in == nil || in.Kind != "send" || in.TaskID != w.Task.ID || in.RequestID == "" || in.Fingerprint == "" ||
		w.Binding.SessionId == "" || w.operationID("send", in.RequestID) != op {
		return nil
	}
	session := "/sessions/" + idPath(w.Binding.SessionId)
	if j.Path != session+"/prompt" && j.Path != session+"/steer" {
		return nil
	}
	return &api.WorkOperation{WorkOperationQuery: api.WorkOperationQuery(*in), Outcome: workOutcome(in.Kind, j.Outcome)}
}

func (s *Session) WorkStates() []api.WorkState {
	s.mu.Lock()
	defer s.mu.Unlock()
	// One pass over the journal, independent of the number of Workers.
	// A new PromptID must not hide the receipt of an earlier continuation.
	earlier := make(map[string][]api.WorkOperation)
	if s.loadErr == nil {
		for id, j := range s.state.Operations {
			if j.Work == nil || j.Work.Kind != "send" || j.Outcome == "unknown" {
				continue
			}
			w, ok := s.state.Workers[j.Work.TaskID]
			if !ok || id == w.PromptID {
				continue
			}
			if receipt := w.boundSendReceipt(id, j); receipt != nil {
				earlier[w.Task.ID] = append(earlier[w.Task.ID], *receipt)
			}
		}
	}
	out := []api.WorkState{}
	for _, w := range s.state.Workers {
		v := s.workerViewLocked(w)
		key, stopKey := "", ""
		var activityAt int64
		if p := s.state.Views[w.Binding.SessionId]; p != nil {
			key = observedTurn(p)
			stopKey = workStopExecutionKey(p.State)
			activityAt = p.LastActivityAt
		}
		activity := w.Activity
		if !s.connected {
			activity = ""
		}
		state := api.WorkState{
			UnboundStart: w.Binding.SessionId == "" && w.Start != nil,
			Task:         v, LastActivityAt: activityAt, TurnKey: key, Activity: activity, ExecutionKey: key,
			SteerToken:       s.workerSteerTokenLocked(w, v),
			StopExecutionKey: stopKey, StopRequested: w.Stopped, StopAcknowledged: s.workerStopAcknowledged(w, stopKey),
			StartFingerprint: w.Fingerprint, InputReceipt: w.sendReceipt(s.state.Operations[w.PromptID]),
			InputReceipts: earlier[w.Task.ID],
		}
		state.SortInputReceipts()
		if s.connected && !w.Stopped && v.Status == "waiting_approval" {
			state.PendingUserApprovals = 1
		}
		out = append(out, state)
	}
	return out
}
func nativeRunActive(state wire.SessionState) bool {
	if value(state.Run.Active) || value(state.Run.WaitingApproval) || state.Approval.Active != nil {
		return true
	}
	switch value(state.Run.Status) {
	case "working", "running", "pending", "waiting_approval", "awaiting_approval":
		return true
	}
	return false
}

func nativeWorkerInactive(ctx context.Context, c *client, sid string) bool {
	var status wire.AgentStatusSnapshot
	return c.json(ctx, "POST", "/sessions/"+idPath(sid)+"/agents/status", wire.AgentRequest{SessionId: &sid}, &status, "", "") == nil &&
		ctx.Err() == nil && value(status.SessionId) == sid && value(status.ControllerKind) != "" && !value(status.HasActiveTurn)
}

func terminalRunStatus(status string) bool {
	return status == "completed" || status == "failed" || status == "interrupted" || status == "cancelled" || status == "stopped"
}

func retainWorkerLifecycle(next, prior *view) {
	turn := observedTurn(next)
	if turn == "" || turn != observedTurn(prior) || retiredRunHead(next, turn) || nativeRunActive(next.State) || value(next.State.Run.Status) != "" || next.Turns[turn] != "" {
		return
	}
	if status := prior.Turns[turn]; terminalRunStatus(status) {
		if next.Turns == nil {
			next.Turns = make(map[string]string)
		}
		next.Turns[turn] = status
	}
}

func (s *Session) workerViewLocked(w worker) api.Task {
	out := s.rawWorkerViewLocked(w)
	// Stale cached run flags cannot keep presenting an active status after
	// disconnect, stream loss, or a failed original-owner read. Preserve the
	// receipt outcome and underlying view evidence for recovery.
	if (!s.connected || w.Unconfirmed) && (out.Status == "working" || out.Status == "running" || out.Status == "pending") {
		out.Status = "unknown"
	}
	return out
}

func (s *Session) rawWorkerViewLocked(w worker) api.Task {
	out := w.Task
	if out.ModelSelector == "" && out.Execution == nil {
		out.ModelSelector = w.Binding.Profile.Model
		if config := s.state.Configurations[w.Binding.SessionId]; config.Profile != nil && config.Profile.Model != "" {
			out.ModelSelector = config.Profile.Model
		}
	}
	out.Failure = nil
	if w.Start != nil {
		out.Status, out.Outcome, out.Result = "unknown", "unknown", ""
		return out
	}
	p := s.state.Views[w.Binding.SessionId]
	currentTurn := observedTurn(p)
	receipt, recorded := s.state.Operations[w.PromptID]
	if out.Status == "failed" && (out.Outcome == "rejected" || out.Outcome == "conflicted") && (!recorded || receipt.Outcome == "rejected" || receipt.Outcome == "conflicted") {
		return out
	}
	operationTurn := receipt.TurnID
	if operationTurn == "" && p != nil {
		for _, item := range p.Items {
			if item.Kind == "user" && item.RequestID == w.PromptID && item.TurnKey != "" {
				operationTurn = item.TurnKey
			}
		}
	}
	if recorded && receipt.Outcome == "unknown" {
		out.Status, out.Outcome, out.Result = "unknown", "unknown", ""
		return out
	}
	if w.Submission != nil && w.Submission.OperationID == w.PromptID {
		submission := w.Submission
		if recorded && (receipt.Outcome == "rejected" || receipt.Outcome == "conflicted") {
			out = submission.BeforeTask
			out.Outcome = receipt.Outcome
		} else if !recorded || receipt.Outcome == "unknown" {
			out.Status, out.Outcome, out.Result = "unknown", "unknown", ""
			return out
		} else if !submission.Steering && (operationTurn == "" || currentTurn != operationTurn || currentTurn == submission.BeforeTurn) {
			out.Status, out.Outcome, out.Result = "pending", "accepted", ""
			return out
		} else if submission.Steering {
			observedInput := false
			if p != nil && currentTurn == submission.BeforeTurn && (operationTurn == "" || operationTurn == submission.BeforeTurn) {
				for _, item := range p.Items {
					if item.Kind == "user" && item.RequestID == w.PromptID && item.TurnKey == submission.BeforeTurn {
						observedInput = true
						break
					}
				}
			}
			if !observedInput {
				out.Status, out.Outcome, out.Result = "pending", "accepted", ""
				return out
			}
		}
	} else if strings.HasPrefix(w.PromptID, "work-send-") && w.Task.Outcome == "unknown" {
		// A legacy continuation has no saved preceding-turn identity. Only an
		// exact accepted receipt with a matching native target can clear it.
		if receipt.Outcome == "rejected" || receipt.Outcome == "conflicted" {
			out.Outcome = receipt.Outcome
		} else if !recorded || receipt.Outcome != "accepted" && receipt.Outcome != "committed" || operationTurn == "" || currentTurn != operationTurn {
			out.Status, out.Outcome, out.Result = "unknown", "unknown", ""
			return out
		}
	}
	// A lost response leaves the cached Task unknown even after the journal
	// settles. Only the matching execution (or steering echo) above can use it.
	if out.Outcome == "unknown" && succeeded(wire.Outcome(receipt.Outcome)) && w.sendReceipt(receipt) != nil {
		out.Outcome = "accepted"
	}
	if p != nil {
		status := value(p.State.Run.Status)
		// An idle v0.83.1 snapshot can omit the finished run. Its exact
		// lifecycle remains in the canonical feed after reconnect.
		if status == "" && !nativeRunActive(p.State) && currentTurn != "" && currentTurn == operationTurn {
			if lifecycle := p.Turns[currentTurn]; terminalRunStatus(lifecycle) {
				status = lifecycle
			}
		}
		if value(p.State.Run.Active) {
			out.Status = "working"
		} else if status != "" {
			out.Status = status
		}
		if status == "cancelled" || status == "stopped" {
			out.Status = "interrupted"
		}
		if p.State.Approval.Active != nil && !s.automaticApprovalLocked(w.Binding.SessionId, p.State.Approval.Active) {
			out.Status = "waiting_approval"
		}
		var result []string
		turn := observedTurn(p)
		for _, i := range p.Items {
			if i.Kind == "assistant" && (turn == "" || i.TurnKey == turn) {
				result = append(result, i.Text)
			}
		}
		if out.Status == "failed" {
			out.Failure = api.UnknownTaskFailure("caelis", api.WorkFingerprint([]string{s.state.StoreID, w.Binding.SessionId, turn}))
		}
		out.Result = strings.Join(result, "\n")
		if len(out.Result) > 16000 {
			out.Result = out.Result[:16000]
		}
	}
	return out
}
func sameWorkerOwner(a, b worker) bool {
	return a.Task.ID == b.Task.ID && a.Task.Workspace == b.Task.Workspace && a.Native == b.Native && a.NativeScope == b.NativeScope && a.Fingerprint == b.Fingerprint && a.PromptID == b.PromptID &&
		reflect.DeepEqual(a.Submission, b.Submission) &&
		a.Binding.SessionId == b.Binding.SessionId && a.Binding.PrincipalId == b.Binding.PrincipalId && a.Binding.CreationDigest == b.Binding.CreationDigest && a.Binding.Archived == b.Binding.Archived
}

// Native operations are principal-global in Core. Each new foreign binding
// therefore freezes its own source-qualified domain; original host IDs remain
// in WorkIntent. Empty scope retains local/legacy receipt derivation unchanged.
func (w worker) operationID(kind, id string) string {
	if w.NativeScope != "" {
		id = w.NativeScope + "\x00" + w.Task.ID + "\x00" + id
	}
	return "work-" + kind + "-" + digest([]byte(id))
}
func (s *Session) workerWriteAllowed(w worker) error {
	if s.workSourceIdentity != "" && w.NativeScope == "" {
		return errors.New("original_worker_source_scope_unavailable")
	}
	return nil
}
func (s *Session) StartWork(ctx context.Context, in api.WorkStart) (api.Task, error) {
	if err := s.WorkAdmission(ctx); err != nil {
		return api.Task{}, err
	}
	if in.ID == "" || in.RequestID == "" || !filepath.IsAbs(in.Workspace) {
		return api.Task{}, errors.New("工作配置无效")
	}
	inputs, e := readWorkerInputs(in.Files)
	if e != nil {
		return api.Task{}, e
	}
	digests := workerInputDigests(inputs)
	if len(in.FileDigests) != 0 && !slices.Equal(in.FileDigests, digests) {
		return api.Task{}, errors.New("Worker input digest differs")
	}
	in.FileDigests = digests
	hostIntent := &workIntent{in.ID, in.RequestID, "start", api.WorkFingerprint(in)}
	unlock, lockErr := s.lockNativeStep(ctx, "worker:"+in.ID)
	if lockErr != nil {
		return api.Task{}, lockErr
	}
	defer unlock()
	private, e := s.workerInvocation(ctx)
	if e != nil {
		return api.Task{}, e
	}
	fp := digest([]byte(in.Title + "\x00" + in.Prompt))[:32]
	if in.TaskStart.Workspace != "" {
		fp = digest([]byte(in.Title + "\x00" + in.Prompt + "\x00" + in.TaskStart.Workspace))[:32]
	}
	s.mu.Lock()
	old, exists := s.state.Workers[in.ID]
	execution := s.workExecution
	if in.ExecutionOverride != nil {
		execution = *in.ExecutionOverride
	}
	s.mu.Unlock()
	if exists {
		if old.Fingerprint != fp || old.Task.Workspace != in.Workspace || old.HostStart != nil && *old.HostStart != *hostIntent || old.HostStart == nil && len(inputs) != 0 {
			return api.Task{}, errors.New("任务请求冲突")
		}
		s.mu.Lock()
		v := s.workerViewLocked(old)
		s.mu.Unlock()
		return v, nil
	}
	if in.TaskStart.Workspace != "" {
		resolved, err := api.ResolveTaskWorkspace(in.Workspace)
		if err != nil {
			return api.Task{}, err
		}
		if resolved != in.Workspace {
			return api.Task{}, errors.New("工作目录已发生重定向")
		}
	}
	if in.Effort != "" && execution.Model == "" {
		s.mu.Lock()
		fallback := s.profile
		s.mu.Unlock()
		execution, e = s.readRuntimeDefault(ctx, fallback)
		if e != nil {
			return api.Task{Outcome: "rejected"}, &api.WorkMessageRejection{Code: "worker_model_unavailable", Cause: e}
		}
	}
	if err := execution.ApplyTaskEffort(ctx, in.Effort, s.Models); err != nil {
		return api.Task{Outcome: "rejected"}, err
	}
	profile := wire.SessionProfile{Model: execution.Model, ReasoningEffort: pointer(execution.Effort), ServiceTier: pointer(execution.ServiceTier)}
	selectedProfile := in.Profile
	if selectedProfile == "" {
		selectedProfile = execution.Profile
	}
	if selectedProfile == "" && in.Effort != "" {
		// Followed and runtime-default models may have no profile ID. Pin the
		// resolved selector so advanceWorker verifies effort before the first prompt.
		selectedProfile = api.WorkerProfileID("caelis", execution.Model)
	}
	w := worker{HostStart: hostIntent, Native: true, Task: api.Task{ID: in.ID, Title: in.Title, Workspace: in.Workspace, Profile: selectedProfile, Status: "unknown", Outcome: "unknown"}, Fingerprint: fp, Start: &workerStart{Profile: profile, Prompt: in.Prompt, Files: inputs, PrivateMCP: private}}
	if s.workSourceIdentity != "" {
		w.NativeScope = digest([]byte(s.workSourceIdentity + "\x00" + rand.Text()))
	}
	w.PromptID = w.operationID("prompt", in.RequestID)
	if e = s.saveWorker(w); e != nil {
		return w.Task, e
	}
	out, e := s.advanceWorker(ctx, w)
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return out, e
}

var errWorkerStartReceiptPending = errors.New("original worker start receipt still needs reconciliation")

// Resume only a persisted, authorized start. command() reads an uncertain
// operation and never re-dispatches it. Later steps are issued only after the
// preceding receipt is known, including after a process crash.
func (s *Session) advanceWorker(ctx context.Context, w worker) (api.Task, error) {
	if w.Start == nil {
		return w.Task, nil
	}
	if err := s.workerWriteAllowed(w); err != nil {
		return w.Task, err
	}
	if w.HostStart != nil {
		ctx = context.WithValue(ctx, workIntentKey{}, w.HostStart)
	}
	s.mu.Lock()
	c := s.client
	op := w.operationID("create", w.Task.ID)
	_, createRecorded := s.state.Operations[op]
	prompt, promptRecorded := s.state.Operations[w.PromptID]
	principal := s.state.PrincipalID
	s.mu.Unlock()
	// Old profile Workers can reconcile their original receipt. Never turn
	// an unfinished preparation into a fresh grant or a new native Session.
	if !w.Native && (!promptRecorded || w.Binding.SessionId == "") {
		if createRecorded {
			if err := s.recoverOperation(ctx, op); err != nil {
				return w.Task, err
			}
		}
		return w.Task, errWorkerStartReceiptPending
	}
	partialCreate := false
	if w.Binding.SessionId == "" {
		if w.Start.PrivateMCP && !createRecorded {
			private, err := s.workerInvocation(ctx)
			if err != nil || !private {
				// Before the first native operation, an old preparation does
				// not carry the revoked connection's authority into recovery.
				w.Task.Status, w.Task.Outcome, w.Start = "failed", "rejected", nil
				cause := errors.Join(errors.New("private Worker preparation lost its original authority"), err)
				return w.Task, errors.Join(&api.WorkMessageRejection{Code: "source_not_authorized", Cause: cause}, s.saveWorker(w))
			}
		}
		request := wire.CreateSessionRequest{OperationId: &op, Cwd: &w.Task.Workspace, Title: &w.Task.Title, Model: &w.Start.Profile.Model, ReasoningEffort: w.Start.Profile.ReasoningEffort, FastMode: pointer(value(w.Start.Profile.ServiceTier) == "priority")}
		if createRecorded {
			_ = s.recoverOperation(ctx, op)
		}
		result, e := s.command(ctx, op, "/sessions", request)
		sid := value(result.SessionId)
		if sid == "" && result.Resource != nil {
			sid = value(result.Resource.Ref)
		}
		// Core can commit Session creation and fail the requested model change
		// in the same command. Use the original Session to verify the selection.
		partialCreate = e == nil && result.OperationId == op && result.Outcome == "unknown" &&
			w.Task.Profile != "" && sid != "" && !promptRecorded
		if !partialCreate && (e != nil || !succeeded(result.Outcome)) {
			if result.Outcome == "rejected" || result.Outcome == "conflicted" {
				w.Task.Status, w.Task.Outcome, w.Start = "failed", string(result.Outcome), nil
				save := s.saveWorker(w)
				if save == nil && !createRecorded && result.OperationId == op {
					e = nativeWorkerRefusal(result, e)
				}
				return w.Task, errors.Join(e, save)
			}
			return w.Task, errors.Join(e, errors.New("独立任务创建未确认"))
		}
		if sid == "" {
			return w.Task, errors.New("独立任务创建回执缺少 Session")
		}
		var state wire.SessionState
		if e = c.json(ctx, "GET", "/sessions/"+idPath(sid)+"/state", nil, &state, "", ""); e != nil {
			return w.Task, e
		}
		if state.SessionId != sid {
			return w.Task, errors.New("独立任务状态不匹配")
		}
		w.Binding = wire.SessionBinding{SessionId: sid, PrincipalId: principal}
		if w.Task.Profile == "" {
			captureWorkerModel(ctx, c, &w)
		}
		if !partialCreate {
			if e = s.saveWorker(w); e != nil {
				return w.Task, e
			}
		}
	}
	sid := w.Binding.SessionId
	if w.Binding.PrincipalId != principal {
		return w.Task, errors.New("独立任务绑定不匹配")
	}
	if promptRecorded {
		// Read the original receipt without preparing attachments or checking
		// a configuration that might have changed since actual dispatch.
		if prompt.Path != "/sessions/"+idPath(sid)+"/prompt" || prompt.Work != nil && w.HostStart != nil && *prompt.Work != *w.HostStart {
			return w.Task, errors.New("original Worker start receipt target differs")
		}
		err := s.recoverOperation(ctx, w.PromptID)
		s.mu.Lock()
		outcome := wire.Outcome(s.state.Operations[w.PromptID].Outcome)
		s.mu.Unlock()
		if outcome == "" || outcome == "unknown" {
			return w.Task, errors.Join(errWorkerStartReceiptPending, err)
		}
		return s.finishWorkerStart(w, outcome, err)
	}
	if w.Task.Profile != "" {
		actual, name, err := readNativeWorkerExecution(ctx, c, sid, w.Start.Profile)
		if err != nil {
			return w.Task, err
		}
		if !api.WorkerProfileMatches(w.Task.Profile, "caelis", actual.Model) || actual.Model != w.Start.Profile.Model ||
			value(w.Start.Profile.ReasoningEffort) != "" && value(w.Start.Profile.ReasoningEffort) != actual.Effort ||
			value(w.Start.Profile.ServiceTier) != actual.ServiceTier {
			rejected, err := s.finishWorkerStart(w, "rejected", nil)
			if err != nil {
				return rejected, err
			}
			return rejected, &api.WorkMessageRejection{Code: "profile_unavailable", Cause: errors.New("Caelis did not confirm the selected model profile.")}
		}
		if partialCreate {
			// A matching observation alone cannot authorize dispatch after an
			// unconfirmed compound command. Keep the original create receipt.
			return w.Task, errors.New("独立任务创建未确认")
		}
		actual.Profile = w.Task.Profile
		w.Task.Execution = &actual
		w.Task.ModelSelector, w.Task.ModelName = actual.Model, name
		if err := s.saveWorker(w); err != nil {
			return w.Task, err
		}
	}
	var result wire.CommandResult
	parts, e := s.encodeInputs(ctx, sid, w.PromptID, w.Start.Files, workerInputs, true)
	if e != nil {
		return w.Task, e
	}
	result, e = s.command(ctx, w.PromptID, "/sessions/"+idPath(sid)+"/prompt", wire.PromptRequest{OperationId: &w.PromptID, SessionId: &sid, Input: &w.Start.Prompt, ContentParts: parts})
	task, saveErr := s.finishWorkerStart(w, result.Outcome, e)
	if task.Status == "failed" && result.OperationId == w.PromptID {
		saveErr = nativeWorkerRefusal(result, saveErr)
	}
	return task, saveErr
}

func (s *Session) finishWorkerStart(w worker, outcome wire.Outcome, cause error) (api.Task, error) {
	before := w.Task
	switch outcome {
	case "accepted", "committed":
		w.Task.Status, w.Task.Outcome, w.Start = "pending", "accepted", nil
	case "rejected", "conflicted":
		w.Task.Status, w.Task.Outcome, w.Start = "failed", string(outcome), nil
	default:
		return before, cause
	}
	if err := s.saveWorker(w); err != nil {
		return before, errors.Join(cause, err)
	}
	return w.Task, cause
}

func (s *Session) saveWorker(w worker) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	previous, exists := s.state.Workers[w.Task.ID]
	s.state.Workers[w.Task.ID] = w
	if err := s.saveLocked(); err != nil {
		if exists {
			s.state.Workers[w.Task.ID] = previous
		} else {
			delete(s.state.Workers, w.Task.ID)
		}
		return err
	}
	s.bumpLocked()
	return nil
}

func (s *Session) ReadWork(ctx context.Context, id string) (api.Task, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	unlock, lockErr := s.lockNativeStep(ctx, "worker:"+id)
	if lockErr != nil {
		return api.Task{}, lockErr
	}
	defer unlock()
	s.mu.Lock()
	w, ok := s.state.Workers[id]
	if !ok {
		s.mu.Unlock()
		return api.Task{}, errors.New("任务不属于当前 Bot")
	}
	// A durable prepared intent without a journal could not have dispatched.
	// The command saves its journal before POST, so only this case may roll
	// back without an original-owner read.
	pending := w.Submission
	_, journalRecorded := s.state.Operations[w.PromptID]
	if pending != nil && !journalRecorded {
		previous := w
		w.Task, w.PromptID, w.Submission = pending.BeforeTask, pending.BeforePromptID, nil
		s.state.Workers[id] = w
		if err := s.saveLocked(); err != nil {
			s.state.Workers[id] = previous
			v := s.workerViewLocked(previous)
			s.mu.Unlock()
			return v, err
		}
	}
	if strings.HasPrefix(w.PromptID, "work-send-") && s.state.Operations[w.PromptID].Outcome == "unknown" {
		op := w.PromptID
		s.mu.Unlock()
		_ = s.recoverOperation(ctx, op) // Failure keeps the original unknown journal; never re-POST.
		s.mu.Lock()
		w = s.state.Workers[id]
		if w.PromptID != op {
			v := s.workerViewLocked(w)
			s.mu.Unlock()
			return v, errors.New("original worker receipt changed during reconciliation")
		}
	}
	projected := s.workerViewLocked(w)
	if w.Start != nil {
		s.mu.Unlock()
		return projected, errWorkerStartReceiptPending
	}
	original := w
	c, generation, instance := s.client, s.generation, s.state.InstanceID
	s.mu.Unlock()
	readState := func() (api.Task, error) {
		s.mu.Lock()
		w, exists := s.state.Workers[id]
		if !exists || s.client != c || !s.connected || s.closed || s.generation != generation || s.state.InstanceID != instance || !sameWorkerOwner(original, w) || w.Start != nil {
			s.mu.Unlock()
			return api.Task{}, errors.New("original worker binding changed before read")
		}
		if w.Activity == "idle" {
			w.Activity = "" // Invalidate old idle proof before releasing the owner lock.
			s.state.Workers[id] = w
		}
		projected := s.workerViewLocked(w)
		sid := w.Binding.SessionId
		before := s.state.Views[sid]
		var observed uint64
		var previous []byte
		if before != nil {
			observed = before.Observed
			var err error
			previous, err = json.Marshal(before.State)
			if err != nil {
				s.mu.Unlock()
				return projected, err
			}
		}
		s.mu.Unlock()
		if c == nil || sid == "" {
			return projected, errors.New("original worker binding unconfirmed")
		}
		var state wire.SessionState
		if err := c.json(ctx, "GET", "/sessions/"+idPath(sid)+"/state", nil, &state, "", ""); err != nil {
			s.markWorkerUnconfirmed(id, w, c, generation, before, observed)
			return projected, err
		}
		if state.SessionId != sid {
			s.markWorkerUnconfirmed(id, w, c, generation, before, observed)
			return projected, errors.New("original worker state mismatch")
		}
		if state.Run.Active == nil && !nativeRunActive(state) {
			// active is optional in the native contract. A fresh terminal state
			// from this exact owner also confirms inactivity, but says nothing
			// about whether its transcript can be read successfully.
			switch value(state.Run.Status) {
			case "completed", "failed", "cancelled", "stopped", "interrupted":
			case "":
				// An unloaded native Worker can have an empty run snapshot.
				// The agent status endpoint samples the exact Session's live
				// controller and active-turn registry independently of history.
				if !w.Native || !nativeWorkerInactive(ctx, c, sid) {
					s.markWorkerUnconfirmed(id, w, c, generation, before, observed)
					return projected, errors.New("original worker activity unconfirmed")
				}
			default:
				s.markWorkerUnconfirmed(id, w, c, generation, before, observed)
				return projected, errors.New("original worker activity unconfirmed")
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		current, exists := s.state.Workers[id]
		if !exists {
			return api.Task{}, errors.New("original worker binding changed")
		}
		p := s.state.Views[sid]
		var currentState []byte
		if p != nil {
			var err error
			currentState, err = json.Marshal(p.State)
			if err != nil {
				return s.workerViewLocked(current), err
			}
		}
		if s.client != c || !s.connected || s.closed || s.generation != generation || s.state.InstanceID != instance || !sameWorkerOwner(w, current) || current.Start != nil {
			return s.workerViewLocked(current), errors.New("original worker binding changed during read")
		}
		// A successful HTTP response can race cancellation. Check before
		// publishing a fresh idle/finish proof for this owner.
		changed := observationChanged(p, before, observed) || s.workerViewLocked(current).Status != projected.Status || !bytes.Equal(currentState, previous)
		if err := ctx.Err(); err != nil {
			if changed {
				return s.workerViewLocked(current), err
			}
			current.Activity = ""
			current.Unconfirmed = true
			s.state.Workers[id] = current
			s.bumpLocked()
			return s.workerViewLocked(current), err
		}
		if changed {
			return s.workerViewLocked(current), api.ErrWorkObservationChanged
		}
		created := p == nil
		if p == nil {
			p = &view{Items: []api.Item{}}
			s.state.Views[sid] = p
		}
		prior := snapshotHead(p)
		if retiredRunHead(p, value(state.Run.TurnId)) {
			return projected, errors.New("original worker read referenced an older turn")
		}
		retireRunHead(p, value(state.Run.TurnId))
		observeStateHead(p, state.Run)
		p.State = state
		p.Observed++
		current.Unconfirmed = false
		current.Activity = "idle"
		if nativeRunActive(state) {
			current.Activity = "active"
		}
		s.state.Workers[id] = current
		// Activity and Observed are live-only. A fresh GET that changed
		// neither the state nor its execution fences has nothing to publish.
		var saveErr error
		if created || !s.unchangedHeadLocked(prior, p) {
			saveErr = s.saveLocked()
		}
		if saveErr != nil {
			if created {
				delete(s.state.Views, sid)
			} else {
				p.State = prior.State
				p.HeadTarget = prior.HeadTarget
				p.RetiredTurns = prior.RetiredTurns
				p.Observed--
			}
			w.Activity = ""
			w.Unconfirmed = true
			s.state.Workers[id] = w
			s.bumpLocked()
			return projected, saveErr
		}
		s.bumpLocked()
		s.requestRefreshLocked("worker:" + id)
		return s.workerViewLocked(current), nil
	}
	// Only projection movement can retry this read, once within the original
	// deadline and against the same owner and receipt. Never replay an effect.
	result, err := readState()
	if errors.Is(err, api.ErrWorkObservationChanged) {
		return readState()
	}
	return result, err
}

func (s *Session) WorkMessageRecorded(in api.TaskMessage) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.state.Workers[in.ID]
	op := w.operationID("send", in.RequestID)
	if !ok || w.PromptID != op {
		return false
	}
	_, ok = s.state.Operations[op]
	return ok
}

func (s *Session) beginWorkerSubmission(w worker, op string, steer bool) (worker, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.beginWorkerSubmissionLocked(w, op, steer)
}

func (s *Session) beginWorkerSubmissionLocked(w worker, op string, steer bool) (worker, error) {
	previous := w
	before := s.workerViewLocked(w)
	w.Submission = &workerSubmission{OperationID: op, BeforePromptID: w.PromptID, BeforeTurn: observedTurn(s.state.Views[w.Binding.SessionId]), BeforeTask: before, Steering: steer}
	w.PromptID = op
	w.Activity = "" // A previous turn cannot prove the new dispatch idle.
	w.Task.Status, w.Task.Outcome, w.Task.Result = "unknown", "unknown", ""
	s.state.Workers[w.Task.ID] = w
	if err := s.saveLocked(); err != nil {
		s.state.Workers[w.Task.ID] = previous
		return previous, err
	}
	s.bumpLocked()
	s.requestRefreshLocked("worker:" + w.Task.ID)
	return w, nil
}

// nativeWorkerRefusal is only used for a fresh, exact-operation refusal after
// persistence succeeds. Native details remain an internal cause for the caller's
// diagnostic projection; the local code carries the refusal classification.
func nativeWorkerRefusal(result wire.CommandResult, cause error) error {
	code := "native_rejected"
	if result.Outcome == "conflicted" {
		code = "native_conflict"
	}
	if cause == nil {
		var details []string
		for _, detail := range []string{string(result.ErrorCode), string(result.ErrorKind), value(result.Detail)} {
			if detail != "" {
				details = append(details, detail)
			}
		}
		if len(details) == 0 {
			details = append(details, code)
		}
		cause = errors.New(strings.Join(details, ": "))
	}
	return &api.WorkMessageRejection{Cause: cause, Code: code}
}

func (s *Session) finishWorkerSubmission(w worker, result wire.CommandResult, callErr error) (api.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := w
	switch result.Outcome {
	case "rejected", "conflicted":
		w.Task = w.Submission.BeforeTask
		w.Task.Outcome = string(result.Outcome)
		w.Submission = nil
	case "accepted", "committed":
		w.Task.Status, w.Task.Outcome, w.Stopped = "pending", "accepted", false
	default:
		w.Task.Status, w.Task.Outcome = "unknown", "unknown"
	}
	s.state.Workers[w.Task.ID] = w
	if err := s.saveLocked(); err != nil {
		s.state.Workers[w.Task.ID] = previous
		return s.workerViewLocked(previous), errors.Join(callErr, err)
	}
	s.bumpLocked()
	// Only this newly submitted invocation reaches finishWorkerSubmission.
	// Preserve explicit pre-dispatch/native refusal, not an older projection or
	// a failed lookup of an unknown operation. Persistence must succeed first.
	if result.OperationId == previous.Submission.OperationID && (result.Outcome == "rejected" || result.Outcome == "conflicted") {
		callErr = nativeWorkerRefusal(result, callErr)
	}
	return s.workerViewLocked(w), callErr
}

func (s *Session) SendWork(ctx context.Context, in api.TaskMessage) (api.Task, error) {
	if in.SteerToken != "" {
		return s.sendWorkerSteer(ctx, in)
	}
	if err := s.WorkAdmission(ctx); err != nil {
		return api.Task{}, err
	}
	inputs, e := readWorkerInputs(in.Files)
	if e != nil {
		return api.Task{}, e
	}
	digests := workerInputDigests(inputs)
	if len(in.FileDigests) != 0 && !slices.Equal(in.FileDigests, digests) {
		return api.Task{}, errors.New("Worker input digest differs")
	}
	in.FileDigests = digests
	fingerprint := api.WorkFingerprint(in)
	ctx = withWorkIntent(ctx, in.ID, in.RequestID, "send", fingerprint)
	unlock, lockErr := s.lockNativeStep(ctx, "worker:"+in.ID)
	if lockErr != nil {
		return api.Task{}, lockErr
	}
	defer unlock()
	if err := s.WorkAdmission(ctx); err != nil {
		return api.Task{}, err
	}
	s.mu.Lock()
	w, ok := s.state.Workers[in.ID]
	v := s.state.Views[w.Binding.SessionId]
	op := w.operationID("send", in.RequestID)
	original, retry := s.state.Operations[op]
	busy := v != nil && (value(v.State.Run.Active) || v.State.Approval.Active != nil)
	// Workspace admission uses the full native activity projection. Keep busy
	// separate: it selects the original prompt or steer target.
	active := v != nil && nativeRunActive(v.State)
	projected := s.workerViewLocked(w)
	unresolved := projected.Status == "unknown" || projected.Status == "pending" || w.Start != nil
	s.mu.Unlock()
	if !ok || w.Binding.SessionId == "" || v == nil {
		return api.Task{}, errors.New("任务未就绪")
	}
	if err := s.workerWriteAllowed(w); err != nil {
		return w.Task, err
	}
	sid := w.Binding.SessionId
	// Read the original receipt without staging any files again.
	if retry && w.PromptID == op {
		if original.Work == nil {
			// Older native journals have only the wire digest. Reconstruct the
			// original paths for the command journal's exact request check.
			parts, err := s.encodeInputs(ctx, sid, op, inputs, workerInputs, false)
			if err != nil {
				return projected, err
			}
			result, err := s.submitNativeInput(ctx, sid, op, in.Prompt, parts, busy)
			projected.Outcome = workOutcome("send", string(result.Outcome))
			if err != nil {
				return projected, err
			}
		} else {
			receipt := w.sendReceipt(original)
			if receipt == nil || receipt.RequestID != in.RequestID || receipt.Fingerprint != fingerprint {
				return projected, errors.New("original Worker input does not match this request")
			}
			projected.Outcome = receipt.Outcome
		}
		if projected.Outcome == "unknown" {
			return projected, errors.New("original request receipt remains unknown")
		}
		return projected, nil
	}
	if unresolved {
		return projected, errors.New("original receipt unconfirmed; continuation refused")
	}
	if retry {
		return projected, errors.New("original request receipt already exists; read the exact request before continuing")
	}
	if active && api.IsWorkerUserMessage(ctx, in) {
		return projected, workerSteerRefusal("worker_turn_changed")
	}
	if !active {
		if err := api.ValidateTaskWorkspace(w.Task.Workspace); err != nil {
			return projected, &api.WorkMessageRejection{Code: "workspace_unavailable", Cause: err}
		}
	}
	parts, e := s.encodeInputs(ctx, sid, op, inputs, workerInputs, true)
	if e != nil {
		return projected, e
	}
	if api.IsWorkerUserMessage(ctx, in) && slices.ContainsFunc(parts, func(part wire.PromptContentPart) bool { return part.Type == "image" }) {
		capability, _ := s.sessionImageInput(ctx, sid)
		if capability.State == "unsupported" {
			return projected, &api.WorkMessageRejection{Code: "worker_attachments_unavailable", Cause: errors.New("worker image input unsupported")}
		}
	}
	w, e = s.beginWorkerSubmission(w, op, busy)
	if e != nil {
		return projected, e
	}
	res, err := s.submitNativeInput(ctx, sid, op, in.Prompt, parts, busy)
	return s.finishWorkerSubmission(w, res, err)
}

func (s *Session) StopWork(ctx context.Context, id string) (api.Task, error) {
	unlock, lockErr := s.lockNativeStep(ctx, "worker:"+id)
	if lockErr != nil {
		return api.Task{}, lockErr
	}
	defer unlock()
	s.mu.Lock()
	w, ok := s.state.Workers[id]
	s.mu.Unlock()
	if !ok {
		return api.Task{}, errors.New("任务不属于当前 Bot")
	}
	if err := s.workerWriteAllowed(w); err != nil {
		return w.Task, err
	}
	if e := s.interruptSession(ctx, w.Binding.SessionId); e != nil {
		return w.Task, e
	}
	s.mu.Lock()
	w.Stopped = true
	s.state.Workers[id] = w
	e := s.saveLocked()
	out := s.workerViewLocked(w)
	s.mu.Unlock()
	return out, e
}
func (s *Session) interruptSession(ctx context.Context, sid string) error {
	s.mu.Lock()
	c := s.client
	instance := s.state.InstanceID
	s.mu.Unlock()
	var state wire.SessionState
	if e := c.json(ctx, "GET", "/sessions/"+idPath(sid)+"/state", nil, &state, "", ""); e != nil {
		return e
	}
	if state.SessionId != sid || !value(state.Run.Active) {
		return errors.New("当前没有可停止的任务")
	}
	target := wire.TurnTarget{HandleId: value(state.Run.HandleId), RunId: value(state.Run.RunId), TurnId: value(state.Run.TurnId)}
	raw, _ := json.Marshal(target)
	op := "cancel-" + digest(append([]byte(instance+sid), raw...))
	res, e := s.command(ctx, op, "/sessions/"+idPath(sid)+"/cancel", wire.CancelRequest{OperationId: &op, SessionId: &sid, Target: target})
	if e != nil {
		return e
	}
	if !succeeded(res.Outcome) {
		return errors.New("取消结果尚未确认")
	}
	return nil
}

func (s *Session) refreshWorkers(ctx context.Context, c *client) error {
	return s.refreshSelectedWorkers(ctx, c, nil)
}

func (s *Session) refreshSelectedWorkers(ctx context.Context, c *client, selected observationPlan) error {
	s.mu.Lock()
	var workers []string
	for id, w := range s.state.Workers {
		if selected.includes("worker:"+id) && s.workerNeedsObservationLocked(w) {
			workers = append(workers, id)
		}
	}
	s.mu.Unlock()
	var failures error
	for _, id := range workers {
		key := "worker:" + id
		err := s.pollTarget(ctx, key, key, func() error { return s.refreshWorker(ctx, c, id) })
		if errors.Is(err, errObservationYielded) {
			s.componentError("worker_state", "", failures)
			return err
		}
		failures = errors.Join(failures, err)
	}
	return failures
}

// Read the Worker after reserving its target. Resuming preparation can
// issue a native command and must exclude another start or read of this ID.
func (s *Session) refreshWorker(ctx context.Context, c *client, id string) error {
	s.mu.Lock()
	generation, instance := s.generation, s.state.InstanceID
	current, ok := s.state.Workers[id]
	if !ok || !s.workerNeedsObservationLocked(current) {
		s.mu.Unlock()
		return nil
	}
	w := clone(current)
	s.mu.Unlock()
	if w.Start != nil {
		// Unknown worker admission must not disconnect an otherwise usable
		// resident assistant. Its durable state remains visible as unknown.
		_, _ = s.advanceWorker(ctx, w)
		s.mu.Lock()
		w = s.state.Workers[id]
		s.mu.Unlock()
	}
	sid := w.Binding.SessionId
	if sid == "" {
		return nil
	}
	s.mu.Lock()
	before := s.state.Views[sid]
	hadIdleProof := s.state.Workers[id].Activity == "idle"
	var observed, approvalVersion uint64
	if before != nil {
		observed = before.Observed
		approvalVersion = before.ApprovalVersion
	}
	s.mu.Unlock()
	var v wire.SessionState
	if e := s.pollRead(ctx, "worker:"+id, func(ctx context.Context) error {
		return c.json(ctx, "GET", "/sessions/"+idPath(sid)+"/state", nil, &v, "", "")
	}); e != nil {
		if errors.Is(e, errObservationYielded) {
			return e
		}
		s.markWorkerUnconfirmed(id, w, c, generation, before, observed)
		return e
	}
	if v.SessionId != sid {
		return errors.New("工作状态来源不匹配")
	}
	// An unloaded Worker can omit the entire run from /state. Recheck the
	// controller before replacing an idle proof from a successful read.
	idle := w.Native && hadIdleProof && v.Run.Active == nil &&
		value(v.Run.Status) == "" && !nativeRunActive(v) && nativeWorkerInactive(ctx, c, sid)
	s.mu.Lock()
	if s.client != c || s.generation != generation || s.state.InstanceID != instance || !sameWorkerOwner(w, s.state.Workers[id]) || s.closed {
		s.mu.Unlock()
		return nil
	}
	p := s.state.Views[sid]
	prior := snapshotHead(p)
	if p == nil {
		p = &view{Items: []api.Item{}}
		s.state.Views[sid] = p
	}
	if p == before && p.Observed == observed || before == nil && p.Observed == 0 {
		if retiredRunHead(p, value(v.Run.TurnId)) {
			s.mu.Unlock()
			return errors.New("original worker read referenced an older turn")
		}
		retireRunHead(p, value(v.Run.TurnId))
		approval := p.State.Approval
		p.State = v
		s.observeWorkerActivityLocked(sid, v)
		if idle && ctx.Err() == nil {
			current := s.state.Workers[id]
			current.Activity = "idle"
			current.Unconfirmed = false
			s.state.Workers[id] = current
		}
		p.State.Approval = approval
	}
	reconcileApproval(p, before, approvalVersion, v)
	s.ensureStreamLocked(sid)
	s.bumpLocked()
	var e error
	if !s.unchangedHeadLocked(prior, p) {
		e = s.saveLocked()
	}
	s.mu.Unlock()
	return e
}

// Legacy retired flags are ignored. Preserve identity and effect receipts; an
// unavailable cache is not a native execution result or a permission decision.
func (v *worker) UnmarshalJSON(raw []byte) error {
	type plain worker
	var decoded plain
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return err
	}
	if decoded.Task.Status == "unavailable" {
		decoded.Task.Status = "unknown"
	}
	if decoded.Submission != nil && decoded.Submission.BeforeTask.Status == "unavailable" {
		decoded.Submission.BeforeTask.Status = "unknown"
	}
	*v = worker(decoded)
	return nil
}

// Only fresh facts from the current authenticated client reach this helper.
func (s *Session) observeWorkerActivityLocked(sid string, state wire.SessionState) {
	for id, w := range s.state.Workers {
		if w.Binding.SessionId != sid {
			continue
		}
		w.Activity = ""
		if state.SessionId == "" {
			w.Unconfirmed = true
		} else {
			w.Unconfirmed = false
			if nativeRunActive(state) {
				w.Activity = "active"
			} else if state.Run.Active != nil {
				w.Activity = "idle"
			}
		}
		s.state.Workers[id] = w
	}
}

// Both failed reads and successful reads lose authority when the stream
// advances, even if it reports the very same run again.
func observationChanged(current, before *view, observed uint64) bool {
	return current != before || current != nil && current.Observed != observed
}

func (s *Session) markWorkerUnconfirmed(id string, w worker, c *client, generation uint64, before *view, observed uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if observationChanged(s.state.Views[w.Binding.SessionId], before, observed) {
		return
	}
	if current, ok := s.state.Workers[id]; ok && s.client == c && s.generation == generation && sameWorkerOwner(w, current) {
		current.Activity = ""
		current.Unconfirmed = true
		s.state.Workers[id] = current
		s.bumpLocked()
	}
}

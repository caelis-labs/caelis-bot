package caelis

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/diagnosticlog"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

// Only preparation failures carry this proof. Once native dispatch starts,
// uncertainty must be reconciled through the retained operation.
type commandNotDispatchedError struct{ error }

func (e *commandNotDispatchedError) Unwrap() error { return e.error }

// command persists exact bytes before dispatch. Unknown journals are read only;
// transport retries can never accidentally create a second native operation.
// Caller serializes mutations with step; stream projection only takes mu.
func (s *Session) command(ctx context.Context, op, path string, req any, scheduled ...api.Submission) (wire.CommandResult, error) {
	legacy := req
	switch input := req.(type) {
	case wire.PromptRequest:
		input.ContentParts = promptWithResourceText(value(input.Input), input.ContentParts)
		req = input
	case wire.SteerRequest:
		input.ContentParts = promptWithResourceText(value(input.Input), input.ContentParts)
		req = input
	}
	b, e := json.Marshal(req)
	if e != nil {
		return wire.CommandResult{}, &commandNotDispatchedError{e}
	}
	hash := digest(b)
	s.mu.Lock()
	old, exists := s.state.Operations[op]
	if exists {
		s.mu.Unlock()
		oldHash := old.Digest
		if oldHash == "" {
			oldHash = digest(old.Body)
		}
		if oldHash != hash {
			// An attachment operation already recorded in the older wire
			// shape still returns its original receipt and is never reissued.
			raw, _ := json.Marshal(legacy)
			hash = digest(raw)
		}
		intent, _ := ctx.Value(workIntentKey{}).(*workIntent)
		if old.Path != path || oldHash != hash || intent != nil && old.Work != nil && *intent != *old.Work {
			return wire.CommandResult{OperationId: op, Outcome: "conflicted"}, errors.New("操作标识已用于不同请求")
		}
		return wire.CommandResult{OperationId: op, Outcome: wire.Outcome(old.Outcome), Resource: &wire.CommandResource{Ref: pointer(old.Resource)}}, nil
	}
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return wire.CommandResult{}, &commandNotDispatchedError{err}
	}
	if s.client == nil {
		s.mu.Unlock()
		return wire.CommandResult{}, &commandNotDispatchedError{errors.New("Caelis 尚未连接")}
	}
	// Recheck under the same lock as the durable intent. The feed can replace
	// the live head during file encoding, including a resource upload.
	reserved, _ := ctx.Value(steerKey{}).(*steerReservation)
	unsent, queued := s.state.UnsentSteers[op]
	steer, isSteer := req.(wire.SteerRequest)
	if prompt, ok := req.(wire.PromptRequest); ok && reserved != nil && reserved.id == op &&
		(reserved.ready != nil || s.activeSteerLocked().Session != "" || value(prompt.SessionId) != s.state.Session.SessionId) {
		s.mu.Unlock()
		return wire.CommandResult{}, &commandNotDispatchedError{errSteerTargetChanged}
	}
	if queued && (!isSteer || reserved == nil || reserved.s != s || reserved.id != op || !reserved.currentLocked() ||
		reserved.frozen != unsent.steerTarget || unsent.Target != steer.Target || unsent.Session != value(steer.SessionId)) {
		s.mu.Unlock()
		return wire.CommandResult{}, &commandNotDispatchedError{errSteerTargetChanged}
	}
	source := wire.SessionSource{}
	var prompt wire.PromptRequest
	if strings.HasSuffix(path, "/prompt") {
		_ = json.Unmarshal(b, &prompt)
		source = wire.SessionSource{Kind: value(prompt.SourceKind), OperationId: op, GrantId: prompt.GrantId}
	}
	s.state.Operations[op] = journal{Path: path, Body: b, Digest: hash, Outcome: "unknown", Source: source, Scheduled: len(scheduled) > 0 && scheduled[0].Scheduled}
	if reserved != nil && reserved.id == op {
		j := s.state.Operations[op]
		if queued {
			j.TurnID = unsent.Target.TurnId
		}
		if reserved.selection {
			j.SelectionHash = reserved.digest
		}
		s.state.Operations[op] = j
	}
	if intent, ok := ctx.Value(workIntentKey{}).(*workIntent); ok {
		j := s.state.Operations[op]
		copy := *intent
		j.Work = &copy
		if cancel, ok := req.(wire.CancelRequest); ok && intent.Kind == "stop" {
			target := cancel.Target
			j.StopTarget = &target
		}
		s.state.Operations[op] = j
	}
	if len(scheduled) > 0 {
		j := s.state.Operations[op]
		j.WorkspaceRules, _ = ctx.Value(workspaceRulesKey{}).(bool)
		j.HostNotice = scheduled[0].HostNotice
		j.SystemSource = scheduled[0].SystemSource
		j.SystemFingerprint = scheduled[0].SystemFingerprint
		if j.Scheduled {
			j.OriginRequests = slices.Clone(scheduled[0].OriginRequests)
			j.OriginOwner = (inputScope{InstanceID: s.state.InstanceID, SessionID: s.state.Session.SessionId}).owner()
		}
		s.state.Operations[op] = j
	}
	if path == "/sessions/"+idPath(s.state.Session.SessionId)+"/prompt" && (source.Kind == "user" || s.state.Operations[op].hostNotice()) && !s.state.Operations[op].Scheduled {
		pending := &pendingInput{VisibleIDs: []string{}}
		if v := s.state.Views[s.state.Session.SessionId]; v != nil {
			pending.VisibleIDs = make([]string, 0, min(len(v.InputScopes), len(v.Items)))
			for _, item := range v.Items {
				if item.Kind == "user" {
					pending.VisibleIDs = append(pending.VisibleIDs, item.ID)
				}
			}
		}
		j := s.state.Operations[op]
		j.PendingInput = pending
		s.state.Operations[op] = j
	}
	if len(scheduled) > 0 && scheduled[0].Scheduled {
		s.sendingScheduled = op
		s.scheduledPreviousTurn = observedTurn(s.state.Views[s.state.Session.SessionId])
		defer func() {
			s.mu.Lock()
			s.sendingScheduled = ""
			s.scheduledPreviousTurn = ""
			s.bumpLocked()
			s.mu.Unlock()
		}()
	}
	delete(s.state.UnsentSteers, op)
	humanInput := reserved != nil && reserved.s == s && reserved.id == op && (isSteer || source.Kind == "user")
	if humanInput {
		e = s.saveBindingLocked(localstate.SubmissionWriter(ctx))
		if e != nil {
			s.componentError("prompt_journal", "", e)
		}
	} else {
		e = s.saveLocked()
	}
	if e != nil {
		if queued {
			s.state.UnsentSteers[op] = unsent
		}
		// Dispatch has not begun. Keep the in-memory journal consistent with
		// the durable pre-dispatch failure so a prepared Worker can roll back.
		delete(s.state.Operations, op)
		if humanInput {
			s.reconcileUnsentLocked(e)
		}
	}
	if e == nil {
		if s.dispatching == nil {
			s.dispatching = map[string]bool{}
		}
		s.dispatching[op] = true
		mainPath := "/sessions/" + idPath(s.state.Session.SessionId)
		if path == mainPath+"/prompt" || path == mainPath+"/steer" {
			s.requestRefreshLocked("main")
		}
		defer func() {
			s.mu.Lock()
			delete(s.dispatching, op)
			// Terminal outcomes were already published. Only an unsettled
			// operation still uses dispatching to compute the admission fence.
			if j, exists := s.state.Operations[op]; !exists || j.Outcome == "unknown" {
				if exists {
					s.diagnostics.Write(diagnosticlog.Record{Level: "warn", Component: "caelis", Code: "operation_reconciliation_pending"})
				}
				s.bumpLocked()
			}
			s.mu.Unlock()
		}()
	}
	if humanInput && e == nil {
		s.publishSendingLocked()
	} else {
		s.bumpLocked()
	}
	c := s.client
	s.mu.Unlock()
	if e != nil {
		return wire.CommandResult{}, &commandNotDispatchedError{e}
	}
	var out wire.CommandResult
	var headers struct {
		Revision string `json:"expected_revision"`
	}
	_ = json.Unmarshal(b, &headers)
	e = c.json(ctx, "POST", path, req, &out, op, headers.Revision)
	if e != nil {
		if errors.Is(e, api.ErrSystemDispatchExpired) {
			s.mu.Lock()
			prior, seed := s.state.Operations[op], s.state.Context
			prefix, hadPrefix := s.state.ContextInputs[op]
			fingerprint, hadFingerprint := s.state.ContextRequests[op]
			delete(s.state.Operations, op)
			delete(s.state.ContextInputs, op)
			delete(s.state.ContextRequests, op)
			s.state.Context.Resolve(op, "rejected")
			save := s.saveLocked()
			if save != nil {
				// Without a durable rollback the old intent still owns recovery.
				s.state.Operations[op], s.state.Context = prior, seed
				if hadPrefix {
					s.state.ContextInputs[op] = prefix
				}
				if hadFingerprint {
					s.state.ContextRequests[op] = fingerprint
				}
			}
			s.mu.Unlock()
			if save != nil {
				return wire.CommandResult{OperationId: op, Outcome: "unknown"}, save
			}
			return wire.CommandResult{}, &commandNotDispatchedError{e}
		}
		var remote *remoteError
		if errors.As(e, &remote) && (remote.Status == 400 || remote.Status == 401 || remote.Status == 403 || remote.Status == 404 || remote.Status == 409 || remote.Status == 413) {
			s.mu.Lock()
			j := s.state.Operations[op]
			if j.Outcome != "unknown" {
				s.mu.Unlock()
				return wire.CommandResult{OperationId: op, Outcome: wire.Outcome(j.Outcome)}, nil
			}
			prior := j
			j.Outcome = "rejected"
			j.PendingInput = nil
			if !strings.HasSuffix(path, "/steer") {
				j.Body = nil
			}
			s.state.Operations[op] = j
			s.state.Context.Resolve(op, "rejected")
			save := s.saveLocked()
			if save != nil && queued {
				s.state.Operations[op] = prior
			}
			s.bumpLocked()
			s.mu.Unlock()
			if save != nil {
				return wire.CommandResult{OperationId: op, Outcome: "unknown"}, save
			}
			return wire.CommandResult{OperationId: op, Outcome: "rejected"}, e
		}
		return wire.CommandResult{OperationId: op, Outcome: "unknown"}, e
	}
	if out.OperationId != op || !slices.Contains([]wire.Outcome{"accepted", "committed", "rejected", "conflicted", "unknown"}, out.Outcome) {
		return wire.CommandResult{OperationId: op, Outcome: "unknown"}, errors.New("Caelis 操作回执不匹配")
	}
	s.mu.Lock()
	j := s.state.Operations[op]
	if strings.HasSuffix(path, "/steer") && j.Outcome != "unknown" {
		s.mu.Unlock()
		return wire.CommandResult{OperationId: op, Outcome: wire.Outcome(j.Outcome)}, nil
	}
	if !matchesSteerReceipt(j, out) {
		s.mu.Unlock()
		return wire.CommandResult{OperationId: op, Outcome: "unknown"}, errors.New("Caelis 补充消息回执目标不匹配")
	}
	if j.ManualMCP != nil && !j.ManualMCP.matchesReceipt(out) {
		s.mu.Unlock()
		return wire.CommandResult{OperationId: op, Outcome: "unknown"}, errors.New("Caelis 原审批回执目标不匹配")
	}
	prior := j
	j.Outcome = string(out.Outcome)
	if j.ManualMCP != nil {
		if prior.Outcome == "committed" {
			j.Outcome = "committed"
		} else if out.Outcome == "accepted" {
			j.Outcome = "unknown"
		}
	}
	if j.Outcome != "unknown" {
		j.PendingInput = nil
	}
	if out.Target != nil && out.Target.TurnId != nil {
		j.TurnID = value(out.Target.TurnId)
	}
	if j.Outcome != "unknown" && !strings.HasSuffix(path, "/steer") {
		j.Body = nil
	}
	if out.Resource != nil {
		j.Resource = value(out.Resource.Ref)
	}
	if value(out.SessionId) != "" && path == "/sessions" {
		j.Resource = value(out.SessionId)
	}
	s.state.Operations[op] = j
	s.state.Context.Resolve(op, productOutcome(wire.Outcome(j.Outcome)))
	// Persist the ordinary user's success receipt with the operation that
	// proves it. Failed or ambiguous deliveries keep the reconciliation path.
	previousReceipt := s.state.LastReceipt
	if humanInput && succeeded(out.Outcome) {
		s.state.LastReceipt = api.Receipt{ID: op, ChatOwner: s.operationChatOwner(path), Outcome: productOutcome(out.Outcome)}
	}
	e = s.saveLocked()
	if e != nil {
		s.state.LastReceipt = previousReceipt
	}
	if e != nil && (queued || j.ManualMCP != nil || j.Work != nil && j.Work.Kind == "stop") {
		// A receipt that could not be recorded cannot grant a new effect or
		// suppress a Worker's report. Reconcile the durable original operation.
		s.state.Operations[op] = prior
		if queued {
			out.Outcome = "unknown"
		}
	}
	if e == nil {
		s.cleanupContextLocked()
	}
	s.bumpLocked()
	s.mu.Unlock()
	return out, e
}
func (s *Session) Submit(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
	ctx, slot, prior := api.AwaitSteer(ctx, s, in)
	if slot != nil {
		defer slot.Release()
	}
	if prior.ID != "" {
		return prior, nil
	}
	return s.submit(ctx, in, files, "user")
}
func (s *Session) submit(ctx context.Context, in api.Submission, files []api.InputFile, source string) (api.Receipt, error) {
	if source == "user" && !in.Scheduled && !in.HostNotice {
		unlock, err := s.lockPrompt(ctx)
		if err != nil {
			// A cancelled waiter cannot disprove an earlier dispatch.
			s.mu.Lock()
			_, journaled := s.state.Operations[in.ID]
			s.mu.Unlock()
			if journaled {
				return api.Receipt{ID: in.ID, Outcome: "unknown"}, err
			}
			return api.Receipt{ID: in.ID, Outcome: "rejected", Deferred: true}, err
		}
		defer unlock()
	} else {
		unlock, lockErr := s.lockNativeStep(ctx, "resident")
		if lockErr != nil {
			return api.Receipt{ID: in.ID, Outcome: "rejected", Deferred: true}, lockErr
		}
		defer unlock()
	}
	return s.submitGrantLocked(ctx, in, files, source, "")
}

func (s *Session) submitGrantLocked(ctx context.Context, in api.Submission, files []api.InputFile, source, grant string) (api.Receipt, error) {
	receipt := api.Receipt{ID: in.ID, Outcome: "rejected", Deferred: in.HostNotice}
	if in.ID == "" || len(in.ID) > 128 || len(in.ModelInputText()) > 256<<10 || len(in.ReferenceIDs) != 0 || len(files) > 4 {
		receipt.Message = "Caelis 不支持此消息或插件引用"
		return receipt, nil
	}
	s.mu.Lock()
	if in.NativeIngressFence != "" && in.NativeIngressFence != fmt.Sprintf("caelis:%s:%d", s.recoveryInstance, s.recoveryGeneration) {
		s.mu.Unlock()
		return api.Receipt{}, api.ErrRecoveryPending
	}
	v := s.submissionStateLocked()
	if in.SystemOwner != "" && in.SystemOwner != v.RuntimeOwner && in.SystemOwner != v.ChatOwner {
		s.mu.Unlock()
		return api.Receipt{ID: in.ID, Outcome: "rejected", Deferred: true}, nil
	}
	original, retry := s.state.Operations[in.ID]
	if !retry {
		reservation, _ := ctx.Value(steerKey{}).(*steerReservation)
		if reservation != nil {
			if reservation.ready == nil && s.activeSteerLocked().Session != "" {
				// This was an idle prompt. Never join a later queue under step.
				s.mu.Unlock()
				return steerEnded(in.ID, v.ChatOwner), nil
			}
			if reservation.ready != nil && !reservation.currentLocked() {
				s.mu.Unlock()
				return steerEnded(in.ID, reservation.owner), nil
			}
		}
		if prior, ok := s.state.UnsentSteers[in.ID]; ok && (reservation == nil || reservation.ready == nil) {
			receipt.ChatOwner = s.chatOwner(prior.Session)
			s.mu.Unlock()
			return receipt, nil
		}
	}
	// Retained upload paths are content-addressed. Reconcile before any file
	// I/O, including after cleanup or an upgrade from the resource wire shape.
	if retry && source == "user" && (len(files) != 0 || s.pastResidentOperationLocked(original.Path)) {
		fingerprint := s.state.ContextRequests[in.ID]
		owner := s.operationChatOwner(original.Path)
		s.mu.Unlock()
		if fingerprint == "" {
			return api.Receipt{ID: in.ID, Outcome: "unknown", ChatOwner: owner}, nil
		}
		if fingerprint != submissionFingerprint(in, files) {
			receipt.Message = "同一标识不能用于不同消息"
			return receipt, nil
		}
		return api.Receipt{ID: in.ID, Outcome: productOutcome(wire.Outcome(original.Outcome)), ChatOwner: owner}, nil
	}
	if retry && in.HostNotice && original.hostNotice() {
		// Reconcile the original intent, including legacy summary sources.
		// command still checks its exact path/body digest and never re-POSTs it.
		source = original.Source.Kind
	}
	sid := s.state.Session.SessionId
	receipt.ChatOwner = v.ChatOwner
	s.mu.Unlock()
	if !retry && !v.CanSend && !(source == "user" && v.CanSteer) {
		receipt.Deferred = true
		receipt.Message = "Caelis 当前不能发送新消息"
		if source == "user" && !in.Scheduled && !in.HostNotice {
			s.diagnostics.Write(diagnosticlog.Record{Level: "warning", Component: "caelis", Code: "prompt_admission", Phase: "unavailable"})
		}
		return receipt, nil
	}
	if in.ScreenInput && !retry {
		capability, err := s.ImageInput(ctx)
		if err != nil || capability.State != "supported" {
			receipt.Message = "当前 Bot 模型尚未确认支持图片，请切换到支持图片的模型"
			return receipt, nil
		}
	}
	if !retry && v.CanSend && s.tools != nil && s.tools.PrepareTurn != nil {
		if e := s.tools.PrepareTurn(ctx); e != nil {
			return receipt, e
		}
	}
	if !retry && v.CanSend {
		s.syncSourceConsent(ctx, sid)
	}
	if !retry && api.SystemDispatchExpired(ctx) {
		return receipt, api.ErrSystemDispatchExpired
	}
	chunks, err := in.AttachmentText(len(files))
	if err != nil {
		receipt.Message = err.Error()
		return receipt, nil
	}
	modelText := in.ModelInputText()
	if chunks != nil {
		modelText = "" // The typed parts carry the entire prompt.
	}
	req := wire.PromptRequest{OperationId: &in.ID, SessionId: &sid, Input: &modelText, SourceKind: &source}
	if grant != "" {
		req.GrantId = &grant
	}
	inputs, fileErr := readWorkerInputs(files)
	if fileErr != nil {
		receipt.Message = "附件不可用，请检查文件后重试"
		return receipt, nil
	}
	req.ContentParts, fileErr = s.encodeInputs(ctx, sid, in.ID, inputs, residentInputs)
	if fileErr != nil {
		receipt.Message = "附件不可用，请检查文件后重试"
		return receipt, nil
	}
	if chunks != nil {
		var parts []wire.PromptContentPart
		for i, chunk := range chunks {
			if strings.TrimSpace(chunk) != "" {
				parts = append(parts, wire.PromptContentPart{Type: "text", Text: &chunk})
			}
			if i < len(req.ContentParts) {
				parts = append(parts, req.ContentParts[i])
			}
		}
		req.ContentParts = parts
	}
	var out wire.CommandResult
	var e error
	var rules string
	if !retry && v.CanSend {
		rules, e = s.workspaceRules(ctx, sid)
		if e != nil {
			return receipt, e
		}
		if rules != "" {
			ctx = context.WithValue(ctx, workspaceRulesKey{}, true)
		}
	}
	if !retry {
		s.mu.Lock()
		if s.state.ContextInputs == nil {
			s.state.ContextInputs = map[string]int{}
		}
		prefix := in.ModelQuotePrefix()
		if chunks != nil && in.ModelInputOverride != "" {
			prefix = "" // Ordered uploads place the host metadata after the last file.
		}
		s.state.ContextInputs[in.ID] = len(prefix)
		if s.state.ContextRequests == nil {
			s.state.ContextRequests = map[string]string{}
		}
		s.state.ContextRequests[in.ID] = submissionFingerprint(in, files)
		// A native echo can contain the entire ordered prompt, including
		// private staging paths. Keep only the user's caption in chat.
		if len(files) != 0 && !in.ScreenInput {
			if s.state.AttachmentCaptions == nil {
				s.state.AttachmentCaptions = make(map[string]string)
			}
			s.state.AttachmentCaptions[in.ID] = in.Text
		}
		s.mu.Unlock()
	}
	if !retry && v.CanSend {
		s.mu.Lock()
		var seed string
		s.cleanupContextLocked()
		seed, e = s.state.Context.Prepare(api.WithContextSession(ctx, sid, s.state.RenewedBy), s.tools, in.ID)
		seed = rules + seed
		if e == nil && seed != "" {
			if s.state.ContextInputs == nil {
				s.state.ContextInputs = map[string]int{}
			}
			s.state.ContextInputs[in.ID] += len(seed)
			if chunks != nil {
				req.ContentParts = append([]wire.PromptContentPart{{Type: "text", Text: &seed}}, req.ContentParts...)
			} else {
				text := seed + modelText
				req.Input = &text
			}
		}
		s.mu.Unlock()
		if e != nil {
			return receipt, e
		}
	} else if retry {
		s.mu.Lock()
		j := s.state.Operations[in.ID]
		if s.state.ContextInputs[in.ID] > 0 {
			if s.state.ContextRequests[in.ID] != submissionFingerprint(in, files) {
				s.mu.Unlock()
				receipt.Message = "同一标识不能用于不同消息"
				return receipt, nil
			}
			s.mu.Unlock()
			return api.Receipt{ID: in.ID, Outcome: productOutcome(wire.Outcome(j.Outcome)), ChatOwner: receipt.ChatOwner}, nil
		}
		s.mu.Unlock()
	}
	if source == "user" && (!retry && v.CanSteer || s.isSteeringRetry(in.ID)) {
		out, e = s.submitNativeInput(ctx, sid, in.ID, modelText, req.ContentParts, true)
	} else {
		out, e = s.command(ctx, in.ID, "/sessions/"+idPath(sid)+"/prompt", req, in)
	}
	if errors.Is(e, errSteerTargetChanged) {
		return steerEnded(in.ID, receipt.ChatOwner), nil
	}
	var undispatched *commandNotDispatchedError
	if errors.As(e, &undispatched) {
		// No native operation exists. Do not turn a second receipt write to the
		// same unavailable journal into an uncertainty fence.
		receipt.Deferred = true
		return receipt, e
	}
	receipt.Deferred = false
	receipt.Outcome = productOutcome(out.Outcome)
	if receipt.Outcome == "" {
		receipt.Outcome = "unknown"
	}
	if e != nil {
		receipt.Message = e.Error()
	}
	s.mu.Lock()
	if reserved, ok := ctx.Value(steerKey{}).(*steerReservation); ok && reserved.ready != nil && receipt.Outcome == "rejected" && !reserved.currentLocked() {
		receipt = steerEnded(in.ID, receipt.ChatOwner)
	}
	// Original-owner reconciliation may finish before this call returns. Do not
	// replace its durable terminal receipt with a late transport timeout.
	if settled, ok := s.state.Operations[in.ID]; ok && receipt.Outcome == "unknown" && settled.Outcome != "unknown" {
		receipt.Outcome = productOutcome(wire.Outcome(settled.Outcome))
		receipt.Message = ""
	}
	if e == nil && !retry && receipt.Outcome == "accepted" && s.state.LastReceipt == receipt && s.checkpointPath == s.path {
		s.mu.Unlock()
		return receipt, nil
	}
	s.state.LastReceipt = receipt
	save := s.saveLocked()
	s.bumpLocked()
	s.mu.Unlock()
	if save != nil {
		return api.Receipt{ID: in.ID, Outcome: "unknown", Message: "发送回执未能保存，请重新连接核对", ChatOwner: receipt.ChatOwner}, nil
	}
	return receipt, nil
}

func submissionFingerprint(in api.Submission, files []api.InputFile) string {
	return api.WorkFingerprint(struct {
		Input   api.Submission
		Files   []api.InputFile
		Offsets []int `json:",omitempty"`
	}{in, files, in.AttachmentOffsets})
}
func (s *Session) Interrupt(ctx context.Context) error {
	unlock, lockErr := s.lockNativeStep(ctx, "resident")
	if lockErr != nil {
		return lockErr
	}
	defer unlock()
	s.mu.Lock()
	sid := s.state.Session.SessionId
	v := s.state.Views[sid]
	if !s.connected || v == nil || !value(v.State.Run.Active) {
		s.mu.Unlock()
		return errors.New("当前没有可停止的主对话")
	}
	target := wire.TurnTarget{HandleId: value(v.State.Run.HandleId), RunId: value(v.State.Run.RunId), TurnId: value(v.State.Run.TurnId)}
	s.mu.Unlock()
	targetBytes, _ := json.Marshal(target)
	op := "cancel-" + digest(append([]byte(s.state.InstanceID+"\x00"+sid+"\x00"), targetBytes...))
	out, e := s.command(ctx, op, "/sessions/"+idPath(sid)+"/cancel", wire.CancelRequest{OperationId: &op, SessionId: &sid, Target: target})
	if e != nil {
		return e
	}
	if !succeeded(out.Outcome) {
		return errors.New("停止结果尚未确认")
	}
	return nil
}
func (s *Session) Decide(ctx context.Context, d api.Decision) error {
	s.mu.Lock()
	ref, ok := s.approvalLocked(d.ID)
	key := "resident"
	if ok {
		if candidate := s.sessionObservationKeyLocked(ref.sid); strings.HasPrefix(candidate, "worker:") {
			key = candidate
		}
	}
	s.mu.Unlock()
	if !ok {
		return &api.DecisionValidationError{Message: "此审批已失效，请重新核对"}
	}
	unlock, err := s.lockNativeStep(ctx, key)
	if err != nil {
		return err
	}
	defer unlock()
	return s.decideLocked(ctx, d, "", "approval-"+d.ID)
}

// The task scope is verified under the same lock as the native head read and
// exact-target resolve. No HTTP preflight can race a different owner here.
func (s *Session) decideLocked(ctx context.Context, d api.Decision, taskID, op string) error {
	s.mu.Lock()
	ref, ok := s.approvalLocked(d.ID)
	if taskID != "" {
		worker, owned := s.state.Workers[taskID]
		ok = ok && owned && ref.sid == worker.Binding.SessionId
	}
	c := s.client
	connected := s.connected
	s.mu.Unlock()
	if !ok {
		return &api.DecisionValidationError{Message: "此审批已失效，请重新核对"}
	}
	if !connected {
		return errors.New("此审批已失效，请重新核对")
	}
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if v := s.state.Views[ref.sid]; v != nil {
			v.ApprovalDirty = true
			v.ApprovalVersion++
			s.requestRefreshLocked(s.sessionObservationKeyLocked(ref.sid))
		}
	}()
	// Fetch the authoritative head immediately before resolving; never reuse a stale UI target.
	var head wire.SessionState
	if e := c.json(ctx, "GET", "/sessions/"+idPath(ref.sid)+"/state", nil, &head, "", ""); e != nil {
		return e
	}
	a := head.Approval.Active
	if a == nil || approvalID(s.state.InstanceID, ref.sid, a) != d.ID {
		return &api.DecisionValidationError{Message: "审批目标已改变，请等待界面刷新"}
	}
	raw, _ := json.Marshal(a.Permission)
	var permission nativePermission
	_ = json.Unmarshal(raw, &permission)
	var choice *nativeOption
	for _, o := range permission.Options {
		if o.ID == d.Choice {
			x := o
			choice = &x
		}
	}
	if choice == nil || a.Target == nil || len(d.Answers) > 0 {
		return &api.DecisionValidationError{Message: "此审批选项不可用"}
	}
	path := "/sessions/" + idPath(ref.sid) + "/approvals/" + idPath(a.RequestId) + "/resolve"
	// The native request may still look pending after an uncertain write. A
	// different host operation ID must not bypass that original receipt.
	s.mu.Lock()
	for original, receipt := range s.state.Operations {
		if original != op && receipt.Path == path && receipt.Outcome == "unknown" {
			s.mu.Unlock()
			return errors.New("original approval decision is unresolved; reconcile its original operation")
		}
	}
	s.mu.Unlock()
	approved := strings.HasPrefix(choice.Kind, "allow")
	if head.SessionId != ref.sid {
		return &api.DecisionValidationError{Message: "审批会话已改变，请等待界面刷新"}
	}
	out, e := s.command(ctx, op, path, wire.ResolveApprovalRequest{OperationId: &op, SessionId: &ref.sid, ApprovalRequestId: a.RequestId, Target: *a.Target, OptionId: &choice.ID, Outcome: "selected", Approved: approved})
	if e != nil {
		return e
	}
	if !succeeded(out.Outcome) {
		return errors.New("审批决定尚未被接受")
	}
	return nil
}
func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

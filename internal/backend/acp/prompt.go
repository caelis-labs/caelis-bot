package acp

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
)

func (e *Engine) Submit(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
	if err := lockwait.Lock(ctx, &e.op); err != nil {
		return api.Receipt{ID: in.ID, Outcome: "rejected", Deferred: true}, err
	}
	defer e.op.Unlock()
	e.mu.Lock()
	s := e.resident
	if s == nil || e.closed || in.SystemOwner != "" && in.SystemOwner != e.owner(s) {
		e.mu.Unlock()
		return api.Receipt{ID: in.ID, Outcome: "rejected"}, errors.New("Original ACP conversation is unavailable.")
	}
	if in.NativeIngressFence != "" && (in.NativeIngressFence != e.epoch || e.reconnecting) {
		e.mu.Unlock()
		return api.Receipt{}, api.ErrRecoveryPending
	}
	fp := api.WorkFingerprint(struct {
		Input   api.Submission
		Offsets []int `json:",omitempty"`
		Source  api.SystemSource
		Files   []api.InputFile
	}{in, in.AttachmentOffsets, in.SystemSource, files})
	if in.HostNotice && in.SystemFingerprint != "" {
		fp = in.SystemFingerprint
	}
	for _, owner := range e.residents() {
		if old, ok := owner.Operations[in.ID]; ok {
			// A pre-upgrade operation has only an opaque wire hash. Reconcile by
			// source and ID without reconstructing its historical prompt.
			if old.Source != "" && old.Source == in.SystemSource && api.SameSystemIntent(old.Fingerprint, fp) {
				fp = old.Fingerprint
			}
			scope := e.owner(owner)
			pending := owner.receiptPendingLocked(in.ID)
			e.mu.Unlock()
			receipt, err := existingReceipt(in.ID, fp, old)
			receipt.ChatOwner = scope
			receipt.Pending = pending && err == nil
			return receipt, err
		}
	}
	if !e.canSend(s) {
		e.mu.Unlock()
		return api.Receipt{ID: in.ID, Outcome: "rejected", Deferred: true}, nil
	}
	c, tools := s.connection, s.connection.tools
	prepareContext := tools != nil && tools.PrepareContext != nil && !s.contextAttemptedLocked()
	e.mu.Unlock()
	if in.ID == "" || in.Text == "" && len(files) == 0 {
		return api.Receipt{ID: in.ID, Outcome: "rejected"}, errors.New("ACP input requires a request ID and content.")
	}
	text := in.ModelInputText()
	chunks, err := in.AttachmentText(len(files))
	if err != nil {
		return api.Receipt{ID: in.ID, Outcome: "rejected"}, err
	}
	prefix := ""
	var seed api.ContextSeed
	if tools != nil {
		e.consumeSeed(s, tools)
		if tools.PrepareTurn != nil {
			if err := tools.PrepareTurn(ctx); err != nil {
				return api.Receipt{ID: in.ID, Outcome: "rejected", Deferred: true}, err
			}
		}
		if prepareContext {
			var err error
			seed, err = tools.PrepareContext(api.WithContextSession(ctx, s.Session, s.RenewedBy))
			if err != nil {
				return api.Receipt{ID: in.ID, Outcome: "rejected", Deferred: true}, err
			}
		}
		prefix = seed.Text
		if !c.workspaceRulesOnce && c.promptInstructions != "" {
			prefix = c.promptInstructions + "\n\n" + prefix
		}
		if prefix != "" {
			prefix += "\n"
		}
	}
	if chunks != nil {
		chunks[0] = prefix + chunks[0]
	}
	blocks, err := promptContent(c, prefix+text, files, chunks)
	if err != nil {
		return api.Receipt{ID: in.ID, Outcome: "rejected"}, err
	}
	kind := "user"
	if in.HostNotice {
		kind = "hostNotice"
	}
	item := api.Item{ID: in.ID, RequestID: in.ID, Kind: kind, Text: in.Text, Quoted: in.Quoted}
	receipt, err := e.dispatch(ctx, s, c, in.ID, fp, "submit", in.SystemSource, in.OriginRequests, item, blocks, seed)
	e.mu.Lock()
	receipt.ChatOwner = e.owner(s)
	e.mu.Unlock()
	return receipt, err
}

// The logical session's submit receipts survive load/resume and upgrades.
// Even an empty seed belongs to the first accepted prompt. An unresolved
// attempt reserves that slot until its original receipt proves rejection.
// Rotation starts with a fresh journal. Caller holds engine.mu.
func (s *session) contextAttemptedLocked() bool {
	for _, op := range s.Operations {
		if op.Kind == "submit" && op.Outcome != "rejected" {
			return true
		}
	}
	return false
}

// A delivered or uncertain first prompt stays with its original ACP session.
// A definitively rejected prompt leaves the next authorized input eligible.
// Caller holds engine.mu.
func (s *session) workspaceRulesAttemptedLocked() bool {
	for _, op := range s.Operations {
		if op.WorkspaceRules && op.Outcome != "rejected" {
			return true
		}
	}
	return false
}

func existingReceipt(id, fp string, old operation) (api.Receipt, error) {
	if old.Fingerprint != fp {
		return api.Receipt{ID: id, Outcome: "rejected"}, errors.New("The same request ID has different input.")
	}
	return api.Receipt{ID: id, Outcome: old.Outcome}, nil
}

func promptContent(c *connection, text string, files []api.InputFile, ordered []string) ([]wire.ContentBlock, error) {
	var blocks []wire.ContentBlock
	if ordered == nil {
		blocks = append(blocks, wire.TextBlock(text))
	}
	for i, file := range files {
		if ordered != nil && strings.TrimSpace(ordered[i]) != "" {
			blocks = append(blocks, wire.TextBlock(ordered[i]))
		}
		if !filepath.IsAbs(file.Path) {
			return nil, errors.New("Invalid attachment path.")
		}
		block, err := inputBlock(c, file)
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, block)
	}
	if ordered != nil && strings.TrimSpace(ordered[len(files)]) != "" {
		blocks = append(blocks, wire.TextBlock(ordered[len(files)]))
	}
	return blocks, nil
}

func inputBlock(c *connection, file api.InputFile) (wire.ContentBlock, error) {
	f, err := os.Open(file.Path)
	if err != nil {
		return wire.ContentBlock{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxInputBytes {
		return wire.ContentBlock{}, errors.New("ACP attachment is unavailable or too large.")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxInputBytes+1))
	if err != nil || len(data) > maxInputBytes {
		return wire.ContentBlock{}, errors.New("ACP attachment is unavailable or too large.")
	}
	media, _, _ := mime.ParseMediaType(mime.TypeByExtension(strings.ToLower(filepath.Ext(file.Name))))
	if media == "" {
		media, _, _ = mime.ParseMediaType(http.DetectContentType(data))
	}
	caps := c.capabilities.PromptCapabilities
	switch {
	case imageExtension(media) != "":
		if !caps.Image || http.DetectContentType(data) != media {
			return wire.ContentBlock{}, errors.New("The current ACP agent cannot accept this image.")
		}
		return wire.ContentBlock{Image: &wire.ContentBlockImage{Type: "image", Data: base64.StdEncoding.EncodeToString(data), MimeType: media}}, nil
	case caps.Audio && strings.HasPrefix(media, "audio/"):
		return wire.ContentBlock{Audio: &wire.ContentBlockAudio{Type: "audio", Data: base64.StdEncoding.EncodeToString(data), MimeType: media}}, nil
	}
	uri := (&url.URL{Scheme: "file", Path: filepath.ToSlash(file.Path)}).String()
	if caps.EmbeddedContext {
		resource := wire.EmbeddedResourceResource{}
		if strings.HasPrefix(media, "text/") && utf8.Valid(data) {
			resource.TextResourceContents = &wire.TextResourceContents{Text: string(data), MimeType: &media, Uri: uri}
		} else {
			resource.BlobResourceContents = &wire.BlobResourceContents{Blob: base64.StdEncoding.EncodeToString(data), MimeType: &media, Uri: uri}
		}
		return wire.ContentBlock{Resource: &wire.ContentBlockResource{Type: "resource", Resource: resource}}, nil
	}
	return wire.ContentBlock{ResourceLink: &wire.ContentBlockResourceLink{Type: "resource_link", Name: file.Name, Uri: uri, MimeType: &media}}, nil
}

func (e *Engine) dispatch(ctx context.Context, s *session, c *connection, id, fp, kind string, source api.SystemSource, origins []string, item api.Item, blocks []wire.ContentBlock, seed api.ContextSeed) (api.Receipt, error) {
	rejected := api.Receipt{ID: id, Outcome: "rejected"}
	if ctx.Err() != nil {
		return rejected, ctx.Err()
	}
	if api.SystemDispatchExpired(ctx) {
		rejected.Deferred = true
		return rejected, api.ErrSystemDispatchExpired
	}
	if c.worker && c.usingV2() {
		return e.dispatchDraftWorker(ctx, s, c, id, fp, kind, item, blocks)
	}
	e.mu.Lock()
	if s.connection != c || s.active != nil || c.draftState == "busy" || e.closed {
		e.mu.Unlock()
		rejected.Deferred = true
		return rejected, nil
	}
	// The receipt and the encoded prompt share the admission lock. Prompt
	// preparation is local and the transport write happens after unlocking.
	workspaceRules := kind == "submit" && c.workspaceRulesOnce && c.promptInstructions != "" && !s.workspaceRulesAttemptedLocked()
	if workspaceRules {
		blocks = append([]wire.ContentBlock{wire.TextBlock(c.promptInstructions + "\n\n")}, blocks...)
	}
	req, err := c.preparePrompt(id, blocks)
	if err != nil {
		e.mu.Unlock()
		return rejected, err
	}
	defer func() {
		if err != nil {
			req.Abandon()
		}
	}()
	prev, wasLost := s.savedSession, s.lost
	t := &turn{id: string(c.id) + "/" + id, request: id, source: string(source), origins: origins, user: item, done: make(chan struct{}), cancelWritten: make(chan struct{}), draftDone: make(chan struct{})}
	var initialV1 *v1TurnPrompt
	if c.worker && c.v1SteerSupported {
		initialV1 = &v1TurnPrompt{request: id, initial: true, inflight: true}
		t.v1Prompts = []*v1TurnPrompt{initialV1}
	}
	t.seed = seed
	t.tools = c.tools
	s.active = t
	s.Turn, s.Phase, s.IdleConfirmed = t.id, "working", false
	s.StopResolution, s.StopConfirmed = "", false
	s.LastReceipt = api.Receipt{ID: id, Outcome: "unknown"}
	record := operation{Kind: kind, Fingerprint: fp, Outcome: "unknown", Source: source, Turn: t.id, WorkspaceRules: workspaceRules}
	s.Operations[id] = record
	if kind == "start" {
		s.StartRequest = id
	}
	if s.Task.ID != "" {
		// ACP v1 can stream tools for the entire turn before its prompt
		// response. Reserve the outgoing message's position with the intent.
		pending := item
		pending.TurnKey, pending.Status, pending.SeenAt = t.id, "pending", time.Now().UnixMicro()
		s.Items = append(s.Items, pending)
	}
	if s.Task.ID != "" {
		s.Task.Status, s.Task.Outcome, s.Task.Result = "running", "unknown", ""
		s.Task.Failure = nil
	}
	if err = s.save(); err != nil {
		delete(s.Operations, id)
		s.savedSession = prev
		s.active = nil
		e.mu.Unlock()
		return rejected, err
	}
	s.lost = false
	e.signal()
	e.mu.Unlock()
	if api.SystemDispatchExpired(ctx) {
		req.Abandon()
		e.mu.Lock()
		delete(s.Operations, id)
		s.savedSession, s.lost = prev, wasLost
		s.active = nil
		err = s.save()
		if err != nil {
			s.Operations[id] = record
		}
		e.signal()
		e.mu.Unlock()
		if err != nil {
			return api.Receipt{ID: id, Outcome: "unknown"}, err
		}
		rejected.Deferred = true
		return rejected, api.ErrSystemDispatchExpired
	}
	dispatchCtx := ctx
	if remaining, ok := api.SystemDispatchTimeLeft(ctx); ok {
		var cancel context.CancelFunc
		dispatchCtx, cancel = context.WithTimeout(ctx, remaining)
		defer cancel()
	}
	e.mu.Lock()
	// Worker updates are session scoped, even on a fresh session. Only
	// the prompt RPC can confirm an individual Worker input.
	t.stableFirstPrompt, c.freshStableSession = !c.worker && c.freshStableSession, false
	e.mu.Unlock()
	err = req.Dispatch(dispatchCtx, wire.DispatchOptions{Abort: func(error) error { return c.close() }})
	if err != nil {
		preWrite := req.Abandon() == wire.RequestSubmissionNotStarted
		if initialV1 != nil {
			e.settleV1Prompt(s, t, initialV1, "", err, preWrite)
		} else {
			e.settle(s, t, "", err, preWrite)
		}
		e.mu.Lock()
		out := api.Receipt{ID: id, Outcome: s.Operations[id].Outcome}
		e.mu.Unlock()
		return out, err
	}
	e.mu.Lock()
	if initialV1 != nil {
		initialV1.sent = true
		s.markV1PromptSentLocked(t, id)
	}
	finishSettlement := e.trackPromptSettlementLocked()
	e.signal()
	out := api.Receipt{ID: id, Outcome: s.Operations[id].Outcome, Pending: s.receiptPendingLocked(id)}
	e.mu.Unlock()
	go func() {
		reason, err := req.wait(e.life, c, t)
		if initialV1 != nil {
			e.settleV1Prompt(s, t, initialV1, reason, err, false)
		} else {
			e.settle(s, t, reason, err, false)
		}
		finishSettlement()
		if kind == "start" || kind == "send" {
			e.trimAfterWorkerTurn()
		}
	}()
	return out, nil
}

// Caller holds engine.mu. Pending is strictly a live in-flight observation on
// the active connection; persisted disk records always clear it on restart.
func (s *session) receiptPendingLocked(id string) bool {
	if id == "" || s.Operations[id].Outcome != "unknown" {
		return false
	}
	if s.recoveryInputs[id] {
		return true
	}
	if _, pending := s.draftPrompts[id]; pending {
		return true
	}
	if s.active == nil || s.connection == nil || s.connection.rpc == nil {
		return false
	}
	matched := s.active.hasPendingV1Prompt(id) ||
		s.active.request == id && s.LastReceipt.ID == id && s.LastReceipt.Outcome == "unknown"
	if !matched {
		return false
	}
	select {
	case <-s.connection.rpc.Done():
		return s.Task.ID != "" // Worker recovery and settlement own this transition.
	default:
		return true
	}
}

func (e *Engine) ReadSubmissionReceipt(id string) api.Receipt {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, s := range e.residents() {
		if op, ok := s.Operations[id]; ok && op.Kind == "submit" {
			return api.Receipt{ID: id, Outcome: op.Outcome, ChatOwner: e.owner(s), Pending: s.receiptPendingLocked(id)}
		}
	}
	return api.Receipt{}
}

func (e *Engine) accept(s *session, t *turn) {
	if s.Operations[t.request].Outcome == "accepted" {
		return
	}
	t.stableFirstPrompt = false
	if s.LastReceipt.ID == t.request {
		s.LastReceipt.Outcome = "accepted"
	}
	if t.seed.HandoffDigest != "" {
		s.PendingSeed = &t.seed
	}
	op := s.Operations[t.request]
	op.Outcome = "accepted"
	s.Operations[t.request] = op
	item := t.user
	item.TurnKey, item.Status, item.SeenAt = t.id, "completed", time.Now().UnixMicro()
	first := slices.IndexFunc(s.Items, func(i api.Item) bool { return i.TurnKey == t.id })
	switch {
	case first < 0:
		s.Items = append(s.Items, item)
	case s.Items[first].ID == item.ID && s.Items[first].Kind == "user" && (s.Items[first].Status == "pending" || s.Items[first].Status == "sent"):
		item.SeenAt = s.Items[first].SeenAt
		s.Items = slices.Clone(s.Items)
		s.Items[first] = item
	default:
		// Older records and other ACP paths can project output before the user
		// row. Keep the previous slice intact in case confirm rolls back.
		s.Items = slices.Insert(slices.Clone(s.Items), first, item)
	}
	owner := e.owner(s)
	if t.source == "" {
		s.Inputs = append(s.Inputs, api.InputSource{RuntimeOwner: owner, TurnKey: t.id, RequestID: t.request})
	}
	if api.SystemSource(t.source) == api.SystemWorkerResult {
		s.Reports = append(s.Reports, api.ReportSource{RuntimeOwner: owner, TurnKey: t.id, ReportID: t.request, Phase: "working"})
	}
	if scheduledInput(api.SystemSource(t.source)) {
		for _, id := range t.origins {
			s.Schedules = append(s.Schedules, api.ScheduledSource{RuntimeOwner: owner, TurnKey: t.id, RequestID: id, Phase: "working"})
		}
	}
	if s.Task.ID != "" {
		s.Task.Status, s.Task.Outcome = "running", "accepted"
		s.LastActivityAt = max(s.LastActivityAt, item.SeenAt/1000)
	}
}

// Keep a receipt unconfirmed if the native acceptance cannot be persisted.
func (e *Engine) confirm(s *session, t *turn) error {
	if s.Operations[t.request].Outcome == "accepted" {
		return nil
	}
	previous, operation, prevFirst := s.savedSession, s.Operations[t.request], t.stableFirstPrompt
	e.accept(s, t)
	if err := s.save(); err != nil {
		s.savedSession = previous
		s.Operations[t.request] = operation
		t.stableFirstPrompt = prevFirst
		return err
	}
	return nil
}

func (e *Engine) settle(s *session, t *turn, reason wire.StopReason, err error, preWrite bool) {
	e.mu.Lock()
	if s.active != t {
		e.mu.Unlock()
		return
	}
	e.settleLocked(s, t, reason, err, preWrite)
}

// Caller holds engine.mu. Releases it before finishing the tool connection.
func (e *Engine) settleLocked(s *session, t *turn, reason wire.StopReason, err error, preWrite bool) {
	defer close(t.done)
	// A cancellation can be confirmed before the agent emitted any evidence
	// that it inserted the user message.
	if err == nil && reason != "" && reason != wire.StopReasonCancelled {
		err = e.confirm(s, t)
	}
	priorOutcome := s.LastReceipt.Outcome
	if priorOutcome == "sent" {
		priorOutcome = "unknown"
	}
	switch {
	case err != nil:
		var rpc *wire.RequestError
		if unconfirmedV1Outcome(s.LastReceipt.Outcome) && (preWrite || errors.As(err, &rpc) && (rpc.Code == wire.NewInvalidParams(nil).Code || rpc.Code == wire.NewAuthRequired(nil).Code || rpc.Code == wire.NewMethodNotFound("").Code)) {
			s.LastReceipt.Outcome = "rejected"
			op := s.Operations[t.request]
			op.Outcome = "rejected"
			if rpc != nil && rpc.Code == wire.NewAuthRequired(nil).Code {
				op.Rejection = "worker_auth_required"
			}
			s.Operations[t.request] = op
			s.Phase = "failed"
		} else {
			if s.LastReceipt.Outcome == "sent" {
				s.LastReceipt.Outcome = "unknown"
				op := s.Operations[t.request]
				op.Outcome = "unknown"
				s.Operations[t.request] = op
			}
			s.Phase = "unknown"
			s.lost = true
		}
	case reason == "" || reason == unknownStopReason:
		if s.LastReceipt.Outcome == "sent" {
			s.LastReceipt.Outcome = "unknown"
			op := s.Operations[t.request]
			op.Outcome = "unknown"
			s.Operations[t.request] = op
		}
		s.Phase, s.IdleConfirmed = "unknown", true
	case reason == wire.StopReasonEndTurn:
		s.Phase = "completed"
	case reason == wire.StopReasonCancelled:
		if s.LastReceipt.Outcome == "sent" {
			s.LastReceipt.Outcome = "unknown"
			op := s.Operations[t.request]
			op.Outcome = "unknown"
			s.Operations[t.request] = op
		}
		s.Phase = "interrupted"
	default:
		s.Phase = "failed"
	}
	if s.LastReceipt.Outcome != "accepted" {
		// Session-scoped updates observed during an unconfirmed continuation
		// can belong to an earlier turn. Do not retain them as its result.
		s.finishUnconfirmedInput(t.id, t.request, s.LastReceipt.Outcome)
		s.Task.Result = ""
	}
	e.finishTurnLocked(s, t, reason, err, s.LastReceipt.Outcome)
	op := s.Operations[t.request]
	op.Terminal = s.Phase
	s.Operations[t.request] = op
	if saveErr := s.save(); saveErr != nil {
		s.LastReceipt.Outcome = priorOutcome
		op.Outcome, op.Rejection, op.Terminal = priorOutcome, "", ""
		s.Operations[t.request] = op
		s.Phase = "unknown"
		s.lost = true
		if s.Task.ID != "" {
			s.Task.Status, s.Task.Outcome = "unknown", priorOutcome
		}
		if priorOutcome == "unknown" {
			s.finishUnconfirmedInput(t.id, t.request, priorOutcome)
		}
	}
	e.signal()
	tools := t.tools
	e.mu.Unlock()
	e.consumeSeed(s, tools)
	if tools != nil && tools.FinishTurn != nil {
		tools.FinishTurn()
	}
}

// Caller holds engine.mu. The task outcome can differ from the last input.
func (e *Engine) finishTurnLocked(s *session, t *turn, reason wire.StopReason, err error, outcome string) {
	for i := range s.Items {
		if s.Items[i].TurnKey == t.id && s.Items[i].Status == "running" {
			s.Items[i].Status = s.Phase
		}
	}
	if s.Task.ID != "" && s.Phase == "completed" && outcome == "accepted" {
		markWorkerAnswer(s.Items, t.id)
	}
	for i := range s.Reports {
		if s.Reports[i].TurnKey == t.id {
			s.Reports[i].Phase = s.Phase
		}
	}
	for i := range s.Schedules {
		if s.Schedules[i].TurnKey == t.id {
			s.Schedules[i].Phase = s.Phase
		}
	}
	if t.stopRequest != "" && err == nil {
		op := s.Operations[t.stopRequest]
		switch {
		case reason == wire.StopReasonCancelled && t.stopSent:
			op.Outcome = "accepted"
			s.StopConfirmed = true
		case !t.stopSent:
			op.Outcome = "rejected"
		default:
			s.StopResolution = s.Phase
		}
		s.Operations[t.stopRequest] = op
	}
	// Keep pending continuous until the disconnect observer completes its
	// bounded recovery, even when this waiter retires the turn first.
	if c := s.connection; !e.closed && s.Phase == "unknown" && c != nil && c.worker && !c.usingV2() && c.rpc.Err() != nil {
		s.markRecoveringV1Inputs()
	}
	s.active = nil
	for id, v := range s.approvals {
		if v.turn != t {
			continue
		}
		if v.recordCard {
			v.card.Status = "sending"
		} else {
			delete(s.approvals, id)
		}
	}
	if s.Task.ID != "" {
		s.Task.Status, s.Task.Outcome = s.Phase, outcome
		if s.Phase != "unknown" {
			s.LastActivityAt = max(s.LastActivityAt, time.Now().UnixMilli())
		}
		if s.Phase == "failed" && reason != "" {
			s.Task.Failure = &api.TaskFailure{Code: string(reason)}
		}
	}
}

// Preserve the outgoing input and its stable history cursor. Session-scoped
// output collected before confirmation has no durable attribution to this turn.
func (s *session) finishUnconfirmedInput(turnID, requestID, outcome string) {
	if turnID == "" {
		return
	}
	// A caller may still hold the prior savedSession as a rollback checkpoint.
	s.Items = slices.DeleteFunc(slices.Clone(s.Items), func(item api.Item) bool {
		return item.TurnKey == turnID && !(item.ID == requestID && item.RequestID == requestID && item.Kind == "user" && item.Status != "completed")
	})
	for i := range s.Items {
		if item := &s.Items[i]; item.TurnKey == turnID {
			item.Status = outcome
		}
	}
}
func scheduledInput(source api.SystemSource) bool {
	return source.Scheduled()
}

func (e *Engine) SubmitSystem(ctx context.Context, in api.SystemMessage) (api.Receipt, error) {
	if !in.Valid() {
		return api.Receipt{ID: in.ID, Outcome: "rejected"}, errors.New("Unsupported ACP system activation.")
	}
	return e.Submit(ctx, in.NativeInput(), nil)
}
func (e *Engine) SystemReceipt(id string) api.Receipt {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, s := range e.residents() {
		if op, ok := s.Operations[id]; ok && op.Source != "" {
			return api.Receipt{ID: id, Outcome: op.Outcome}
		}
	}
	return api.Receipt{ID: id, Outcome: "unknown"}
}
func (e *Engine) Interrupt(ctx context.Context) error {
	if err := lockwait.Lock(ctx, &e.op); err != nil {
		return err
	}
	defer e.op.Unlock()
	return e.interrupt(ctx, e.resident, "")
}
func (e *Engine) interrupt(ctx context.Context, s *session, key string) error {
	e.mu.Lock()
	if s == nil || s.active == nil || s.connection == nil || key != "" && s.active.id != key {
		e.mu.Unlock()
		return errors.New("The original ACP turn is no longer active.")
	}
	t, c := s.active, s.connection
	if t.stopSent {
		e.mu.Unlock()
		return nil
	}
	// A failed notification write can still reach the peer. Do not replay it.
	t.stopSent = true
	e.signal()
	e.mu.Unlock()
	err := c.cancelPrompt(ctx)
	if err == nil {
		close(t.cancelWritten)
		if c.worker && c.usingV2() {
			e.mu.Lock()
			e.signal() // A later prompt can now be submitted during cancellation.
			e.mu.Unlock()
		}
	}
	return err
}

// Only a confirmed end_turn closes the contiguous answer after the last
// input or tool boundary. Never search past a tool for an earlier progress line.
// A proven rejection does not create a new input boundary.
func markWorkerAnswer(items []api.Item, turn string) {
	for i := len(items) - 1; i >= 0; i-- {
		item := &items[i]
		if item.TurnKey != turn {
			return
		}
		if item.Kind == "user" && item.Status == "rejected" {
			continue
		}
		if item.Kind != "assistant" || item.Status != "completed" || item.AsyncCallID != "" {
			return
		}
		if item.Text != "" || len(item.Artifacts) > 0 {
			item.WorkerPhase = "final_answer"
		}
	}
}

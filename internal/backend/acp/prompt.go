package acp

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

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
		Input  api.Submission
		Source api.SystemSource
		Files  []api.InputFile
	}{in, in.SystemSource, files})
	if old, ok := s.Operations[in.ID]; ok {
		e.mu.Unlock()
		return existingReceipt(in.ID, fp, old)
	}
	if e.state != "ready" || s.active != nil || s.connection == nil {
		e.mu.Unlock()
		return api.Receipt{ID: in.ID, Outcome: "rejected", Deferred: true}, nil
	}
	c, tools := s.connection, e.tools
	e.mu.Unlock()
	if in.ID == "" || in.Text == "" && len(files) == 0 {
		return api.Receipt{ID: in.ID, Outcome: "rejected"}, errors.New("ACP input requires a request ID and content.")
	}
	text := in.Text
	if in.ModelInputOverride != "" {
		text = in.ModelInputOverride
	}
	if in.Quoted != nil {
		text = in.ModelQuotePrefix() + text
	}
	if tools != nil {
		if tools.PrepareTurn != nil {
			if err := tools.PrepareTurn(ctx); err != nil {
				return api.Receipt{ID: in.ID, Outcome: "rejected", Deferred: true}, err
			}
		}
		var seed api.ContextSeed
		if tools.PrepareContext != nil {
			var err error
			seed, err = tools.PrepareContext(ctx)
			if err != nil {
				return api.Receipt{ID: in.ID, Outcome: "rejected", Deferred: true}, err
			}
		}
		instructions := ""
		if !c.systemPrompt {
			instructions = tools.Instructions + "\n" + tools.SkillInstructions + "\n"
		}
		text = instructions + tools.ResidentIdentityContext(in.ID) + seed.Text + "\n" + text
	}
	blocks, err := promptContent(c, text, files)
	if err != nil {
		return api.Receipt{ID: in.ID, Outcome: "rejected"}, err
	}
	kind := "user"
	if in.HostNotice {
		kind = "hostNotice"
	}
	item := api.Item{ID: in.ID, RequestID: in.ID, Kind: kind, Text: in.Text, Quoted: in.Quoted}
	return e.dispatch(ctx, s, c, in.ID, fp, "submit", in.SystemSource, in.OriginRequests, item, blocks)
}

func existingReceipt(id, fp string, old operation) (api.Receipt, error) {
	if old.Fingerprint != fp {
		return api.Receipt{ID: id, Outcome: "rejected"}, errors.New("The same request ID has different input.")
	}
	return api.Receipt{ID: id, Outcome: old.Outcome}, nil
}

func promptContent(c *connection, text string, files []api.InputFile) ([]wire.ContentBlock, error) {
	blocks := []wire.ContentBlock{wire.TextBlock(text)}
	for _, file := range files {
		if !filepath.IsAbs(file.Path) {
			return nil, errors.New("Invalid attachment path.")
		}
		mime := ""
		switch strings.ToLower(filepath.Ext(file.Path)) {
		case ".png":
			mime = "image/png"
		case ".jpg", ".jpeg":
			mime = "image/jpeg"
		case ".webp":
			mime = "image/webp"
		case ".gif":
			mime = "image/gif"
		}
		if mime != "" {
			if !c.capabilities.PromptCapabilities.Image {
				return nil, errors.New("The current ACP agent does not accept images.")
			}
			info, err := os.Stat(file.Path)
			if err != nil || info.Size() > 4<<20 {
				return nil, errors.New("ACP image is unavailable or too large.")
			}
			b, err := os.ReadFile(file.Path)
			if err != nil {
				return nil, err
			}
			blocks = append(blocks, wire.ContentBlock{Image: &wire.ContentBlockImage{Type: "image", Data: base64.StdEncoding.EncodeToString(b), MimeType: mime}})
		} else {
			blocks = append(blocks, wire.TextBlock(fmt.Sprintf("\nAttached file %q is available at %q. Use the native file tool if needed.", file.Name, file.Path)))
		}
	}
	return blocks, nil
}

func (e *Engine) dispatch(ctx context.Context, s *session, c *connection, id, fp, kind string, source api.SystemSource, origins []string, item api.Item, blocks []wire.ContentBlock) (api.Receipt, error) {
	rejected := api.Receipt{ID: id, Outcome: "rejected"}
	if ctx.Err() != nil {
		return rejected, ctx.Err()
	}
	if api.SystemDispatchExpired(ctx) {
		return rejected, api.ErrSystemDispatchExpired
	}
	req, err := wire.PrepareClientRequest[wire.PromptResponse](c.child.Connection, wire.AgentMethodSessionPrompt, wire.PromptRequest{SessionId: c.id, Prompt: blocks})
	if err != nil {
		return rejected, err
	}
	defer func() {
		if err != nil {
			req.Abandon()
		}
	}()
	e.mu.Lock()
	if s.connection != c || s.active != nil || e.closed {
		e.mu.Unlock()
		req.Abandon()
		rejected.Deferred = true
		return rejected, nil
	}
	prev := s.savedSession
	t := &turn{id: string(c.id) + "/" + id, request: id, source: string(source), origins: origins, user: item, done: make(chan struct{}), cancelPermission: make(chan struct{})}
	s.active = t
	s.Turn, s.Phase = t.id, "working"
	s.StopResolution, s.StopConfirmed = "", false
	s.LastReceipt = api.Receipt{ID: id, Outcome: "unknown"}
	s.Operations[id] = operation{Kind: kind, Fingerprint: fp, Outcome: "unknown"}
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
	e.signal()
	e.mu.Unlock()
	err = req.Dispatch(ctx, wire.DispatchOptions{Abort: func(error) error { return c.child.Close() }})
	if err != nil {
		preWrite := req.Abandon() == wire.RequestSubmissionNotStarted
		e.settle(s, t, "", err, preWrite)
		e.mu.Lock()
		out := s.LastReceipt
		e.mu.Unlock()
		return out, err
	}
	go func() {
		result, err := req.Wait(e.life)
		e.settle(s, t, result.StopReason, err, false)
	}()
	e.mu.Lock()
	out := s.LastReceipt
	e.mu.Unlock()
	return out, nil
}

func (e *Engine) accept(s *session, t *turn) {
	if s.LastReceipt.Outcome == "accepted" {
		return
	}
	s.LastReceipt.Outcome = "accepted"
	op := s.Operations[t.request]
	op.Outcome = "accepted"
	s.Operations[t.request] = op
	item := t.user
	item.TurnKey = t.id
	item.Status = "completed"
	item.SeenAt = time.Now().UnixMicro()
	s.Items = append(s.Items, item)
	owner := e.owner(s)
	if t.source == "" {
		s.Inputs = append(s.Inputs, api.InputSource{RuntimeOwner: owner, TurnKey: t.id, RequestID: t.request})
	}
	if api.SystemSource(t.source) == api.SystemWorkerResult {
		s.Reports = append(s.Reports, api.ReportSource{RuntimeOwner: owner, TurnKey: t.id, ReportID: t.request, Phase: "working"})
	}
	if api.SystemSource(t.source) == api.SystemReminder || api.SystemSource(t.source) == api.SystemCallback {
		for _, id := range t.origins {
			s.Schedules = append(s.Schedules, api.ScheduledSource{RuntimeOwner: owner, TurnKey: t.id, RequestID: id, Phase: "working"})
		}
	}
	if s.Task.ID != "" {
		s.Task.Status, s.Task.Outcome = "running", "accepted"
	}
}
func (e *Engine) settle(s *session, t *turn, reason wire.StopReason, err error, preWrite bool) {
	e.mu.Lock()
	if s.active != t {
		e.mu.Unlock()
		return
	}
	defer close(t.done)
	// A cancellation can be confirmed before the agent emitted any evidence
	// that it inserted the user message.
	if err == nil && reason != wire.StopReasonCancelled {
		e.accept(s, t)
	}
	switch {
	case err != nil:
		var rpc *wire.RequestError
		if s.LastReceipt.Outcome == "unknown" && (preWrite || errors.As(err, &rpc) && (rpc.Code == wire.NewInvalidParams(nil).Code || rpc.Code == wire.NewAuthRequired(nil).Code)) {
			s.LastReceipt.Outcome = "rejected"
			op := s.Operations[t.request]
			op.Outcome = "rejected"
			s.Operations[t.request] = op
			s.Phase = "failed"
		} else {
			s.Phase = "unknown"
			s.lost = true
		}
	case reason == wire.StopReasonEndTurn:
		s.Phase = "completed"
	case reason == wire.StopReasonCancelled:
		s.Phase = "interrupted"
	default:
		s.Phase = "failed"
	}
	for i := range s.Items {
		if s.Items[i].TurnKey == t.id && s.Items[i].Status == "running" {
			s.Items[i].Status = s.Phase
			if s.Items[i].Kind == "assistant" && s.Phase == "completed" {
				e.publishLinks(s, &s.Items[i])
			}
		}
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
	s.active = nil
	for id, v := range s.approvals {
		if v.turn == t {
			delete(s.approvals, id)
		}
	}
	if s.Task.ID != "" {
		s.Task.Status, s.Task.Outcome = s.Phase, s.LastReceipt.Outcome
		if s.Phase == "failed" && reason != "" {
			s.Task.Failure = &api.TaskFailure{Code: string(reason)}
		}
	}
	if saveErr := s.save(); saveErr != nil {
		s.Phase = "unknown"
		s.lost = true
		if s.Task.ID != "" {
			s.Task.Status = "unknown"
		}
	}
	e.signal()
	tools := e.tools
	resident := s == e.resident
	e.mu.Unlock()
	if resident && tools != nil && tools.FinishTurn != nil {
		tools.FinishTurn()
	}
}
func (e *Engine) SubmitSystem(ctx context.Context, in api.SystemMessage) (api.Receipt, error) {
	if !in.Valid() || len(in.Grants) > 0 {
		return api.Receipt{ID: in.ID, Outcome: "rejected"}, errors.New("Unsupported ACP system activation.")
	}
	return e.Submit(ctx, in.NativeInput(), nil)
}
func (e *Engine) SystemReceipt(id string) api.Receipt {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.resident != nil {
		if op, ok := e.resident.Operations[id]; ok {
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
	err := c.child.Connection.Cancel(ctx, wire.CancelNotification{SessionId: c.id})
	if err == nil {
		close(t.cancelPermission)
	}
	return err
}

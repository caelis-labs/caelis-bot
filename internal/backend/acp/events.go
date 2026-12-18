package acp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/elicitation"
)

func (c *connection) SessionUpdate(_ context.Context, in wire.SessionNotification) error {
	if c.session == nil {
		return nil
	}
	e, s := c.engine, c.session
	e.mu.Lock()
	var consume bool
	defer func() {
		e.mu.Unlock()
		if consume {
			e.consumeSeed(s, c.tools)
		}
	}()
	// Load can replay history before its response. Only a live, loaded owner
	// with an admitted turn may project output into this transcript.
	if s.connection != c || in.SessionId != c.id {
		return nil
	}
	u := in.Update
	if u.ConfigOptionUpdate != nil {
		c.configMu.Lock()
		c.config = u.ConfigOptionUpdate.ConfigOptions
		c.configMu.Unlock()
		e.signal()
		return nil
	}
	t := s.active
	if update := u.ToolCallUpdate; update != nil {
		if original := lateWorkerToolTurn(s, t, string(update.ToolCallId)); original != nil {
			e.updateWorkerTool(s, original, *update)
			e.signal()
			return s.save()
		}
	}
	if t == nil {
		return nil
	}
	switch {
	case u.UserMessageChunk != nil, u.AgentMessageChunk != nil, u.ToolCall != nil,
		u.ToolCallUpdate != nil, u.Plan != nil, u.AgentThoughtChunk != nil:
	default:
		return nil
	}
	t.activityObserved = true
	// V1 updates identify a session, not a prompt. A fresh session has no
	// earlier turn whose output can race its first prompt. On a reused or
	// loaded session, only this prompt's RPC response can prove acceptance.
	if t.stableFirstPrompt {
		if err := e.confirm(s, t); err != nil {
			return err
		}
		consume = s.PendingSeed != nil
	}
	switch {
	case u.AgentMessageChunk != nil:
		id := t.id + "/assistant"
		if native := u.AgentMessageChunk.MessageId; native != nil && *native != "" {
			id += "/" + string(*native)
		} else if s.Task.ID != "" && t.assistantSegment > 0 {
			id = t.id + "/assistant-segment/" + strconv.Itoa(t.assistantSegment)
		}
		e.appendContent(s, t, id, "assistant", u.AgentMessageChunk.Content, false)
	case u.ToolCall != nil:
		call := u.ToolCall
		e.updateTool(s, t, wire.SessionToolCallUpdate{ToolCallId: call.ToolCallId, Title: &call.Title, Kind: &call.Kind, Status: &call.Status, Locations: call.Locations, Content: call.Content})
	case u.ToolCallUpdate != nil:
		e.updateTool(s, t, *u.ToolCallUpdate)
	case u.Plan != nil && s.Task.ID != "":
		e.workerPlan(s, t, u.Plan.Entries)
	}
	e.signal()
	return nil
}

type interaction struct {
	readTool     *wire.ToolCallUpdate
	turn         *turn
	card         api.Approval
	form         *elicitation.Schema
	content      map[string]any
	answer       chan api.Decision
	writeStarted chan struct{}
	written      chan bool
	requestID    string
	selected     string
	recordCard   bool
}

// Stop admission and permission replies share the engine lock. A callback
// can still be waiting for the cancel write after this turn has been fenced.
func (s *session) canDecide(i *interaction) bool {
	if i == nil || i.answer == nil || s.active == nil || s.active != i.turn ||
		s.active.stopSent || s.active.stopRequest != "" || s.connection == nil || s.connection.rpc == nil {
		return false
	}
	select {
	case <-s.connection.rpc.Done():
		return false
	default:
		return true
	}
}

func publicApprovals(s *session) []api.Approval {
	out := slices.Clone(s.approvalHistory)
	for _, p := range s.approvals {
		if p.answer != nil || p.recordCard {
			card := p.card
			card.Available = new(s.canDecide(p))
			out = append(out, card)
		}
	}
	slices.SortFunc(out, func(a, b api.Approval) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func (c *connection) waitDecision(ctx context.Context, id wire.SessionId, i *interaction) (api.Decision, bool) {
	if c.session == nil || id != c.id {
		return api.Decision{}, false
	}
	if c.worker && c.usingV2() {
		select {
		case <-c.workerReady:
		case <-ctx.Done():
			return api.Decision{}, false
		}
	}
	e, s := c.engine, c.session
	target := ""
	if slices.IndexFunc(i.card.Choices, func(choice api.Choice) bool {
		return choice.Scope != "allow_once" && choice.Scope != "reject_once"
	}) == -1 {
		target = workerReadTarget(c.directory, i.readTool)
	}
	e.mu.Lock()
	awaitingForeground := func() bool {
		return s.connection == c && s.active == nil && (s.Task.Status == "sending" || c.workerResume)
	}
	if c.worker && c.usingV2() && awaitingForeground() {
		// Reverse RPC handlers and state notifications run independently, including on resume.
		// Wait for the original foreground before attaching the permission.
		wait, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		for awaitingForeground() && wait.Err() == nil {
			changed := e.changed
			e.mu.Unlock()
			select {
			case <-changed:
			case <-wait.Done():
			case <-c.rpc.Done():
				return api.Decision{}, false
			}
			e.mu.Lock()
		}
	}
	if s.connection != c || s.active == nil || s.active.stopSent || s.active.stopRequest != "" || c.worker && s.unknownDraftWorkerState() {
		e.mu.Unlock()
		return api.Decision{}, false
	}
	i.turn = s.active
	i.card.ID = e.options.Agent.ID + "-decision-" + rand.Text()
	i.card.Status, i.card.TurnKey = "pending", i.turn.id
	i.card.SeenAt = time.Now().UnixMicro()
	if s.Task.ID != "" {
		i.card.Owner, i.card.TaskID, i.card.TaskTitle = "task", s.Task.ID, s.Task.Title
		if target != "" {
			i.card.Sections = []api.ApprovalSection{{TitleKey: "chat.approvalDetails", Text: i.card.Details}}
			i.card.Action, i.card.Target, i.card.Details = "read", target, ""
			i.card.Title, i.card.TitleKey = target, "chat.approveAgentRead"
			i.card.ChannelDisclosure = &api.ApprovalDisclosure{Tool: "read"}
		}
	} else {
		i.card.Owner = "conversation"
	}
	if s.approvals == nil {
		s.approvals = map[string]*interaction{}
	}
	i.answer = make(chan api.Decision, 1)
	i.writeStarted = make(chan struct{})
	i.written = make(chan bool, 1)
	if err := wire.OnResponseWrite(ctx, func() { close(i.writeStarted) }, func(written bool) {
		e.mu.Lock()
		accepted := written && i.selected != ""
		if accepted && i.requestID != "" {
			op := s.Operations[i.requestID]
			op.Outcome = "accepted"
			s.Operations[i.requestID] = op
			if s.save() != nil {
				op.Outcome = "unknown"
				s.Operations[i.requestID] = op
				accepted = false
			}
		}
		if i.recordCard {
			delete(s.approvals, i.card.ID)
			s.retainPermissionResult(i.card, i.selected, written, accepted)
			e.signal()
		} else if c.v1SteerSupported {
			// Elicitation remains a steering barrier through the response write.
			delete(s.approvals, i.card.ID)
			e.signal()
		}
		e.mu.Unlock()
		i.written <- accepted
	}); err != nil {
		e.mu.Unlock()
		return api.Decision{}, false
	}
	answer := i.answer
	s.approvals[i.card.ID] = i
	i.turn.activityObserved = true
	if i.turn.stableFirstPrompt {
		_ = e.confirm(s, i.turn)
	}
	e.signal()
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if i.recordCard || c.v1SteerSupported {
			// The writer owns the terminal projection. The handler has returned,
			// so the original option is no longer actionable even on cancellation.
			i.answer = nil
			i.card.Status = "sending"
		} else {
			delete(s.approvals, i.card.ID)
		}
		e.signal()
	}()
	select {
	case <-ctx.Done():
		return api.Decision{}, false
	case <-i.turn.done:
		return api.Decision{}, false
	case <-i.turn.cancelPermission:
		return api.Decision{}, false
	case d := <-answer:
		e.mu.Lock()
		i.selected = d.Choice
		e.mu.Unlock()
		return d, true
	}
}

func (c *connection) requestPermission(ctx context.Context, in wire.RequestPermissionRequest, raw json.RawMessage) (wire.RequestPermissionResponse, error) {
	card, readTool, err := stablePermissionCard(in, raw, c.directory, c.engine.options.Agent.ID)
	if err != nil {
		return wire.RequestPermissionResponse{}, err
	}
	selected, ok := c.waitDecision(ctx, in.SessionId, &interaction{card: card, readTool: readTool, recordCard: true})
	if !ok {
		return wire.RequestPermissionResponse{Outcome: wire.NewRequestPermissionOutcomeCancelled()}, nil
	}
	return wire.RequestPermissionResponse{Outcome: wire.NewRequestPermissionOutcomeSelected(wire.PermissionOptionId(selected.Choice))}, nil
}

// Only a fully represented workspace file read reaches the resident approval service.
func workerReadTarget(workspace string, tool *wire.ToolCallUpdate) string {
	if workspace == "" || tool == nil || tool.Kind == nil || *tool.Kind != wire.ToolKindRead ||
		len(tool.Locations) != 1 || len(tool.Meta) != 0 || tool.RawInput != nil || tool.RawOutput != nil || len(tool.Content) != 0 {
		return ""
	}
	path := tool.Locations[0].Path
	relative, err := filepath.Rel(workspace, path)
	if err != nil || !filepath.IsAbs(path) || relative == "." || !filepath.IsLocal(relative) {
		return ""
	}
	// A symlink can lead to a credential or outside the declared workspace.
	// Keep those requests for direct review rather than obscuring their target.
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	actual, err := filepath.EvalSymlinks(path)
	root, rootErr := filepath.EvalSymlinks(workspace)
	if err != nil || rootErr != nil || filepath.Join(root, relative) != actual {
		return ""
	}
	return relative
}

func permissionChoice(id, label, scope string) api.Choice {
	choice := api.Choice{ID: id, Label: label, Scope: scope}
	switch scope {
	case "allow_once":
		choice.LabelKey = "chat.allowOnce"
	case "allow_always":
		choice.LabelKey = "chat.allowAlways"
	case "reject_once":
		choice.LabelKey = "chat.decline"
	case "reject_always":
		choice.LabelKey = "chat.declineAlways"
	}
	return choice
}

func (c *connection) CreateElicitation(ctx context.Context, in wire.CreateElicitationRequest) (wire.CreateElicitationResponse, error) {
	declined := wire.CreateElicitationResponse{Decline: &wire.CreateElicitationDecline{Action: "decline"}}
	raw, _ := wire.InboundParamsFromContext(ctx)
	session, i := elicitationRequest(in, raw, c.worker)
	if session == nil || i == nil {
		return declined, nil
	}
	i.recordCard = c.worker
	d, ok := c.waitDecision(ctx, *session, i)
	if !ok {
		return wire.CreateElicitationResponse{Cancel: &wire.CreateElicitationCancel{Action: "cancel"}}, nil
	}
	if d.Choice == "decline" {
		return declined, nil
	}
	return wire.CreateElicitationResponse{Accept: &wire.CreateElicitationAccept{Action: "accept", Content: i.content}}, nil
}

func (e *Engine) Decide(ctx context.Context, d api.Decision) error {
	return e.decide(ctx, d, nil)
}
func (e *Engine) decide(ctx context.Context, d api.Decision, work *api.WorkDecision) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	e.mu.Lock()
	var s *session
	if work != nil {
		s = e.workers[work.TaskID]
	} else {
		for _, owner := range e.residents() {
			if owner.approvals[d.ID] != nil {
				s = owner
				break
			}
		}
	}
	if s == nil {
		e.mu.Unlock()
		return api.DecisionValidationError{Message: "The original ACP session is unavailable."}
	}
	i, err := pendingDecision(s, d)
	if work != nil {
		if done, recordErr := s.recordDecision(*work, err); done || recordErr != nil {
			e.mu.Unlock()
			return recordErr
		}
		i.requestID = work.RequestID
	}
	if err != nil {
		e.mu.Unlock()
		return err
	}
	i.answer <- d
	i.answer = nil
	if i.recordCard {
		i.card.Status = "sending"
	}
	e.signal()
	disconnected := s.connection.rpc.Done()
	e.mu.Unlock()
	// The original callback now owns the response and its receipt. The active
	// Runtime can change while the peer drains this connection.
	api.ReleaseDecisionAdmission(ctx)
	turnDone := i.turn.done
wait:
	for {
		select {
		case written := <-i.written:
			if written {
				return nil
			}
			break wait
		case <-ctx.Done():
			break wait
		case <-disconnected:
			disconnected = nil
		case <-turnDone:
			turnDone = nil
		}
		select {
		case <-i.writeStarted:
			// A peer can finish its turn or close immediately after reading
			// the frame, before the writer settles the receipt. Once the
			// write has started, let that writer report its original outcome.
		default:
			break wait
		}
	}
	select {
	case written := <-i.written:
		if written {
			return nil
		}
	default:
	}
	return errors.New("Delivery of the original ACP response could not be confirmed.")
}

// Called under the engine lock before the answer leaves the pending card.
// Only the write callback can advance a dispatched decision to accepted.
func (s *session) recordDecision(in api.WorkDecision, validation error) (existing bool, err error) {
	fp := api.WorkFingerprint(in)
	if prior, ok := s.Operations[in.RequestID]; ok {
		switch {
		case prior.Kind != "decision" || prior.Fingerprint != fp:
			return true, api.DecisionValidationError{Message: "This request ID belongs to another operation."}
		case prior.Outcome == "accepted":
			return true, nil
		case prior.Outcome == "rejected":
			return true, api.DecisionValidationError{Message: "The original ACP decision was rejected."}
		default:
			return true, errors.New("Delivery of the original ACP response could not be confirmed.")
		}
	}
	outcome := "unknown"
	if validation != nil {
		outcome = "rejected"
	}
	s.Operations[in.RequestID] = operation{Kind: "decision", Fingerprint: fp, Outcome: outcome}
	if err := s.save(); err != nil {
		delete(s.Operations, in.RequestID)
		return false, err
	}
	return false, validation
}

func pendingDecision(s *session, d api.Decision) (*interaction, error) {
	i := s.approvals[d.ID]
	if !s.canDecide(i) {
		return nil, api.DecisionValidationError{Message: "The original ACP request is no longer pending."}
	}
	if !slices.ContainsFunc(i.card.Choices, func(choice api.Choice) bool { return choice.ID == d.Choice }) {
		return nil, api.DecisionValidationError{Message: "Choose an option from the original ACP request."}
	}
	if i.form != nil && d.Choice == "accept" {
		content, err := i.form.Answers(d.Answers)
		if err != nil {
			return nil, api.DecisionValidationError{Message: "Enter a valid answer for each required field."}
		}
		i.content = content
	} else if len(d.Answers) != 0 {
		return nil, api.DecisionValidationError{Message: "This ACP choice does not take answers."}
	}
	return i, nil
}

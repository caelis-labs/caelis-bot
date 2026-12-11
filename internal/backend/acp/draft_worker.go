package acp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"
	v2 "github.com/caelis-labs/acp-go-sdk/experimental/v2"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// A v2 prompt has its own insertion receipt. The foreground turn belongs to
// the session and can contain several inserted prompts, or no prompt at all.
type draftWorkerPrompt struct {
	connection *connection
}

type draftWorkerEcho struct {
	turn, after string
	seenAt      int64
}

func (e *Engine) dispatchDraftWorker(ctx context.Context, s *session, c *connection, id, fingerprint, kind string, item api.Item, blocks []wire.ContentBlock) (api.Receipt, error) {
	rejected := api.Receipt{ID: id, Outcome: "rejected"}
	e.mu.Lock()
	if e.closed || s.connection != c || kind == "send" && !s.canPromptWhileActive() {
		e.mu.Unlock()
		return rejected, rejectWork("owner_unavailable", "The original Worker cannot currently accept input.")
	}
	req, err := c.preparePrompt(id, blocks)
	if err != nil {
		e.mu.Unlock()
		return rejected, err
	}
	previous := s.savedSession
	item.TurnKey = string(c.id) + "/" + id
	item.Status, item.SeenAt = "pending", time.Now().UnixMicro()
	s.Items = append(s.Items, item)
	s.Operations[id] = operation{Kind: kind, Fingerprint: fingerprint, Turn: item.TurnKey, Outcome: "unknown"}
	s.LastReceipt = api.Receipt{ID: id, Outcome: "unknown"}
	if kind == "start" {
		s.StartRequest = id
	}
	if s.active == nil {
		s.Task.Status = "sending"
	}
	if err = s.save(); err != nil {
		delete(s.Operations, id)
		s.savedSession = previous
		e.mu.Unlock()
		req.Abandon()
		return rejected, err
	}
	if s.draftPrompts == nil {
		s.draftPrompts = map[string]*draftWorkerPrompt{}
	}
	p := &draftWorkerPrompt{connection: c}
	s.draftPrompts[id] = p
	e.signal()
	e.mu.Unlock()

	err = req.Dispatch(ctx, wire.DispatchOptions{Abort: func(error) error { return c.close() }})
	if err != nil {
		preWrite := req.Abandon() == wire.RequestSubmissionNotStarted
		e.finishDraftWorkerPrompt(s, id, p, preWrite)
		return api.Receipt{ID: id, Outcome: "unknown"}, err
	}
	finishSettlement := e.trackPromptSettlement()
	go func() {
		defer finishSettlement()
		_, _ = req.draft.Wait(e.life)
		e.finishDraftWorkerPrompt(s, id, p, false)
	}()
	return api.Receipt{ID: id, Outcome: "unknown", Pending: true}, nil
}

func (e *Engine) finishDraftWorkerPrompt(s *session, id string, p *draftWorkerPrompt, preWrite bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s.draftPrompts[id] != p {
		return
	}
	outcome := "unknown"
	if preWrite {
		outcome = "rejected"
	} else if !e.closed && s.connection == p.connection && s.Operations[id].Outcome == "unknown" {
		select {
		case <-p.connection.rpc.Done():
			s.markRecoveringInput(id)
		default:
		}
	}
	_ = e.recordDraftWorkerReceipt(s, id, outcome, "", draftWorkerEcho{}, "")
	delete(s.draftPrompts, id)
	e.signal()
	if s.active == nil && len(s.draftPrompts) == 0 && s.connection == p.connection && p.connection.draftState == "idle" {
		go e.trimAfterWorkerTurn()
	}
}

func (c *connection) observeDraftWorkerResponse(id string, reply wire.RPCResponse) error {
	e, s := c.engine, c.session
	e.mu.Lock()
	defer e.mu.Unlock()
	p := s.draftPrompts[id]
	if p == nil || p.connection != c {
		return nil
	}
	if reply.Error != nil {
		reason := "native_rejected"
		switch reply.Error.Code {
		case -32000:
			reason = "worker_auth_required"
		case -32002:
			reason = "owner_unavailable"
		case -32800:
			reason = "worker_send_cancelled"
		}
		return e.recordDraftWorkerReceipt(s, id, "rejected", "", draftWorkerEcho{}, reason)
	}
	var result v2.PromptResponse
	if err := json.Unmarshal(reply.Result, &result); err != nil {
		return err
	}
	if result.MessageId == "" {
		return errors.New("ACP prompt response omitted the inserted message ID")
	}
	// The response identifies the input. The echo only locates it in the
	// foreground timeline, and may arrive on either side of the response.
	return e.recordDraftWorkerReceipt(s, id, "accepted", result.MessageId, c.draftEchoes[result.MessageId], "")
}

func (e *Engine) recordDraftWorkerReceipt(s *session, id, outcome string, messageID v2.MessageId, echo draftWorkerEcho, rejection string) error {
	op := s.Operations[id]
	if op.Outcome != "unknown" {
		return nil
	}
	previous, previousOp := s.savedSession, op
	op.Outcome, op.MessageID, op.Rejection = outcome, messageID, rejection
	if echo.turn != "" {
		op.Turn = echo.turn
	}
	s.Operations[id] = op
	if s.LastReceipt.ID == id {
		s.LastReceipt.Outcome = outcome
	}
	for i := range s.Items {
		if item := s.Items[i]; item.ID == id && item.RequestID == id && item.Kind == "user" {
			item.Status, item.TurnKey = outcome, op.Turn
			if outcome == "accepted" {
				item.Status = "completed"
			}
			s.Items = slices.Clone(s.Items)
			s.Items[i] = item
			if echo.turn != "" {
				s.placeDraftWorkerRow(i, echo)
			}
			break
		}
	}
	if outcome == "accepted" && op.Turn == s.Turn {
		s.Task.Outcome = "accepted"
	}
	if s.active == nil && s.LastReceipt.ID == id && s.Task.Status == "sending" {
		switch {
		case outcome == "unknown":
			s.Task.Status = "unknown"
		case s.Phase == "idle" && outcome == "rejected" && op.Kind == "start":
			s.Phase, s.Task.Status, s.Task.Outcome = "failed", "failed", "rejected"
		case outcome == "accepted":
			// The aggregate state and matching echo can follow the response.
		default:
			s.Task.Status = s.Phase
		}
	}
	if err := s.save(); err != nil {
		s.savedSession, s.Operations[id] = previous, previousOp
		return err
	}
	e.signal()
	return nil
}

func (e *Engine) beginDraftWorkerTurn(s *session, resumed bool) *turn {
	if s.active != nil {
		return s.active
	}
	key := s.Turn
	if !resumed || key == "" {
		key = string(s.connection.id) + "/foreground/" + rand.Text()
	}
	s.Turn, s.Phase, s.IdleConfirmed, s.lost = key, "working", false, false
	s.Task.Status, s.Task.Outcome, s.Task.Result, s.Task.Failure = "running", "unknown", "", nil
	if resumed {
		for _, op := range s.Operations {
			if op.Turn == key && op.Outcome == "accepted" {
				s.Task.Outcome = "accepted"
				break
			}
		}
	}
	s.StopConfirmed, s.StopResolution = false, ""
	s.active = &turn{id: key, done: make(chan struct{}), cancelPermission: make(chan struct{})}
	return s.active
}

func (e *Engine) applyDraftWorkerState(s *session, state v2.StateUpdate, resumed bool) {
	if state.Running != nil || state.RequiresAction != nil {
		e.beginDraftWorkerTurn(s, resumed)
		if state.RequiresAction != nil {
			s.Task.Status = "awaiting_approval"
		} else {
			s.Task.Status = "running"
		}
		return
	}
	if state.Idle == nil {
		if state.Unknown != nil {
			s.Task.Status = "unknown"
		}
		return
	}
	s.IdleConfirmed, s.lost = true, false
	t := s.active
	// An idle resume snapshot can carry the last stop reason. It cannot
	// identify a completion that we missed while disconnected.
	if t == nil || resumed {
		return
	}
	reason, _ := draftIdle(state.Idle.IdleStateUpdate)
	switch reason {
	case wire.StopReasonEndTurn:
		s.Phase = "completed"
	case wire.StopReasonCancelled:
		s.Phase = "interrupted"
	case unknownStopReason, "":
		s.Phase = "unknown"
	default:
		s.Phase = "failed"
		s.Task.Failure = &api.TaskFailure{Code: string(reason)}
	}
	s.Task.Status = s.Phase
	s.LastActivityAt = max(s.LastActivityAt, time.Now().UnixMilli())
	for i := len(s.Items) - 1; i >= 0; i-- {
		item := &s.Items[i]
		if item.TurnKey == s.Turn && item.Status == "running" {
			item.Status = s.Phase
		}
	}
	if s.Phase == "completed" {
		for i := len(s.Items) - 1; i >= 0; i-- {
			item := &s.Items[i]
			if item.TurnKey == s.Turn && item.Kind == "assistant" && (item.Text != "" || len(item.Artifacts) != 0) {
				item.WorkerPhase = "final_answer"
				break
			}
		}
	}
	if t != nil {
		if t.stopRequest != "" {
			op := s.Operations[t.stopRequest]
			if reason == wire.StopReasonCancelled && t.stopSent {
				op.Outcome, s.StopConfirmed = "accepted", true
			} else if !t.stopSent {
				op.Outcome = "rejected"
			} else {
				s.StopResolution = s.Phase
			}
			s.Operations[t.stopRequest] = op
		}
		close(t.done)
		s.active = nil
	}
}

func (c *connection) projectDraftWorkerUpdate(s *session, u v2.SessionUpdate) error {
	e := c.engine
	switch {
	case u.StateUpdate != nil:
		wasActive := s.active != nil
		e.applyDraftWorkerState(s, u.StateUpdate.StateUpdate, c.workerResume)
		c.workerResume = false
		if wasActive && s.active == nil && len(s.draftPrompts) == 0 && c.draftState == "idle" {
			go e.trimAfterWorkerTurn()
		}
		if s.active != nil && (u.StateUpdate.StateUpdate.Running != nil || u.StateUpdate.StateUpdate.RequiresAction != nil) {
			for id, echo := range c.draftEchoes {
				if echo.turn == "" {
					echo.turn = s.active.id
					c.attachDraftWorkerEcho(s, id, echo)
				}
			}
		}
	case u.UserMessage != nil:
		c.placeDraftWorkerMessage(s, u.UserMessage.MessageId)
	case u.UserMessageChunk != nil:
		c.placeDraftWorkerMessage(s, u.UserMessageChunk.MessageId)
	case s.active != nil:
		t := s.active
		switch {
		case u.AgentMessage != nil && u.AgentMessage.ContentState() != v2.NullableFieldAbsent:
			c.projectDraftContent(s, t, draftContent{id: string(u.AgentMessage.MessageId), kind: "assistant", blocks: u.AgentMessage.Content, replace: true})
		case u.AgentMessageChunk != nil:
			c.projectDraftContent(s, t, draftContent{id: string(u.AgentMessageChunk.MessageId), kind: "assistant", blocks: []v2.ContentBlock{u.AgentMessageChunk.Content}})
		case u.ToolCallUpdate != nil:
			call := u.ToolCallUpdate
			c.projectDraftContent(s, t, draftContent{id: string(call.ToolCallId), kind: "tool", replace: call.ContentState() != v2.NullableFieldAbsent, tool: call})
		case u.ToolCallContentChunk != nil:
			call := u.ToolCallContentChunk
			c.projectDraftContent(s, t, draftContent{id: string(call.ToolCallId), kind: "tool", chunk: &call.Content})
		case u.TerminalUpdate != nil:
			c.projectDraftContent(s, t, draftContent{terminal: u.TerminalUpdate})
		case u.TerminalOutputChunk != nil:
			c.projectDraftContent(s, t, draftContent{terminalChunk: u.TerminalOutputChunk})
		default:
			return nil
		}
	default:
		return nil
	}
	e.signal()
	if u.StateUpdate != nil || u.UserMessage != nil || u.UserMessageChunk != nil {
		return s.save()
	}
	return nil
}

func (c *connection) placeDraftWorkerMessage(s *session, id v2.MessageId) {
	if _, exists := c.draftEchoes[id]; id == "" || exists {
		return
	}
	// The echo locates the inserted message. Only the matching RPC response
	// associates it with a Bot request, and only state updates begin work.
	if c.draftEchoes == nil {
		c.draftEchoes = map[v2.MessageId]draftWorkerEcho{}
	}
	echo := draftWorkerEcho{seenAt: time.Now().UnixMicro()}
	if s.active != nil {
		echo.turn = s.active.id
	}
	for i := len(s.Items) - 1; i >= 0; i-- {
		if item := s.Items[i]; item.Kind != "user" || item.Status == "completed" {
			echo.after = item.ID
			break
		}
	}
	c.attachDraftWorkerEcho(s, id, echo)
}

func (c *connection) attachDraftWorkerEcho(s *session, id v2.MessageId, echo draftWorkerEcho) {
	c.draftEchoes[id] = echo
	if echo.turn == "" {
		return
	}
	for request, op := range s.Operations {
		if op.MessageID != id {
			continue
		}
		op.Turn = echo.turn
		s.Operations[request] = op
		if echo.turn == s.Turn {
			s.Task.Outcome = "accepted"
		}
		for i := range s.Items {
			if s.Items[i].RequestID == request && s.Items[i].Kind == "user" {
				s.placeDraftWorkerRow(i, echo)
				break
			}
		}
		break
	}
}

func (s *session) placeDraftWorkerRow(index int, echo draftWorkerEcho) {
	item := s.Items[index]
	item.TurnKey, item.SeenAt = echo.turn, echo.seenAt
	items := slices.Delete(s.Items, index, index+1)
	position := 0
	if echo.after != "" {
		position = slices.IndexFunc(items, func(row api.Item) bool { return row.ID == echo.after }) + 1
	}
	// Two inputs can be echoed consecutively before either response arrives.
	// Preserve their observed order when each exact response is reconciled.
	for position < len(items) && items[position].SeenAt < echo.seenAt {
		position++
	}
	s.Items = slices.Insert(items, position, item)
}

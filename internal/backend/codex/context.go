package codex

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/contextseed"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
)

type dreamRecord struct {
	Thread string `json:"thread"`
}

func (s *Session) prepareContextLocked(ctx context.Context, id string, input []map[string]any) ([]map[string]any, error) {
	s.cleanupContextLocked()
	text, err := s.binding.Context.Prepare(ctx, s.opts.BotTools, id)
	if err != nil || text == "" {
		return input, err
	}
	if s.binding.ContextInputs == nil {
		s.binding.ContextInputs = map[string]int{}
	}
	s.binding.ContextInputs[id] += len(text)
	if len(input) > 0 && input[0]["type"] == "text" {
		input[0]["text"] = text + input[0]["text"].(string)
		return input, nil
	}
	return append([]map[string]any{{"type": "text", "text": text, "text_elements": []any{}}}, input...), nil
}

func (s *Session) cleanupContextLocked() {
	if p := s.binding.Context.Pending; p == nil || !p.Accepted {
		return
	}
	if s.save() != nil {
		return
	}
	if s.binding.Context.Cleanup(s.opts.BotTools) == nil {
		_ = s.save()
	}
}

func (s *Session) conversationLocked() api.ConversationState {
	desired := ""
	turnKey := ""
	if s.lastTurn != "" {
		turnKey = opaque(s.lastTurn)
	}
	if s.opts.BotTools != nil {
		desired = s.opts.BotTools.RuntimeVersion
	}
	usageEvidence := s.usageReason
	if usageEvidence == "" {
		usageEvidence = "no_live_usage_event"
	}
	view := api.ConversationState{CompletedTurns: s.binding.Completions.Count(s.binding.ThreadID),
		RuntimeVersion: s.binding.RuntimeVersion, DesiredRuntimeVersion: desired,
		Session: s.binding.ThreadID, Turn: s.lastTurn, TurnKey: turnKey, Status: s.runs[s.lastTurn],
		Observed:      s.bound && !s.loading && s.state.Connection == "ready" && !s.closed && !s.closing,
		Idle:          s.state.CanSend && s.opts.Execution.ApprovalMode != "read-only",
		Usage:         s.usage,
		UsageEvidence: usageEvidence,
	}
	if view.Session != "" {
		view.ChatOwner = opaque("codex", view.Session)
	}
	return view
}
func (s *Session) ConversationState() api.ConversationState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conversationLocked()
}
func (s *Session) DreamResult(id string) (api.Receipt, api.ConversationState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, exists := s.binding.Dreams[id]
	turn := s.binding.Scheduled[id]
	out := api.Receipt{ID: id, Outcome: "unknown"}
	if !exists {
		out.Outcome = "rejected"
	}
	if exists && turn != "" {
		out.Outcome = "accepted"
	}
	if s.binding.LastReceipt != nil && s.binding.LastReceipt.ID == id {
		out = *s.binding.LastReceipt
	}
	result := api.ConversationState{Session: d.Thread, Turn: turn, Status: s.runs[turn]}
	if result.Status == "completed" && !s.dreamRecapLocked(turn) {
		result.Status = "failed"
	}
	return out, result
}
func (s *Session) dreamRecapLocked(turn string) bool {
	for _, item := range s.state.Items {
		if item.TurnKey == opaque(turn) && item.Kind == "assistant" && strings.TrimSpace(item.Text) != "" {
			return true
		}
	}
	return false
}

// Interrupt exactly the maintenance turn, leaving workers and process ownership alone.
func (s *Session) CancelDream(ctx context.Context, id string) error {
	s.op.Lock()
	defer s.op.Unlock()
	ctx, cancel := s.operation(ctx, 15*time.Second)
	defer cancel()
	s.mu.Lock()
	d, exists := s.binding.Dreams[id]
	turn, c := s.binding.Scheduled[id], s.client
	if exists && turn != "" && terminal(s.runs[turn]) {
		s.mu.Unlock()
		return nil
	}
	if !exists || turn == "" || c == nil || d.Thread != s.binding.ThreadID || s.run != turn {
		s.mu.Unlock()
		return errors.New("整理请求尚未确认，请恢复连接核对")
	}
	s.mu.Unlock()
	if err := callDecode(ctx, c, "turn/interrupt", map[string]string{"threadId": d.Thread, "turnId": turn}, nil); err != nil {
		return err
	}
	for {
		s.mu.Lock()
		done, changed := terminal(s.runs[turn]), s.changed
		s.mu.Unlock()
		if done {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		case <-c.Done():
			return errors.New("整理停止结果尚未确认")
		}
	}
}

func (s *Session) RenewConversation(ctx context.Context, id, source string) error {
	return s.renewConversation(ctx, id, source, "", nil)
}

func (s *Session) RenewIdleConversation(ctx context.Context, id string, head api.ConversationState) error {
	return s.renewConversation(ctx, id, head.Session, "", &head.Turn)
}

func (s *Session) RenewAfterTool(ctx context.Context, invocation api.ToolInvocation) (string, error) {
	if invocation.Provider != "codex" || invocation.CallID == "" || invocation.Session == "" || invocation.Turn == "" {
		return "", errors.New("original Codex MCP invocation is unavailable")
	}
	if err := s.renewConversation(ctx, invocation.CallID, invocation.Session, invocation.Turn, nil); err != nil {
		return "", err
	}
	return s.ConversationState().Session, nil
}

func (s *Session) renewConversation(ctx context.Context, id, source, toolTurn string, idleTurn *string) error {
	if err := lockwait.Lock(ctx, &s.op); err != nil {
		return err
	}
	defer s.op.Unlock()
	if err := lockwait.Lock(ctx, &s.historyMu); err != nil {
		return err
	}
	defer s.historyMu.Unlock()
	ctx, cancel := s.operation(ctx, 30*time.Second)
	defer cancel()
	s.mu.Lock()
	if s.binding.RenewedBy == id {
		s.mu.Unlock()
		return nil
	}
	for _, receipt := range s.binding.DeferredToolRenewals {
		if receipt.CallID == id && receipt.Source == source && receipt.Turn == toolTurn {
			s.mu.Unlock()
			return api.ErrConversationRenewalDeferred
		}
	}
	// Reconcile the original create before current-Turn admission. Human input
	// can change lastTurn after a binding save failure without settling it.
	if pending := s.binding.ToolRenewal; toolTurn != "" && pending != nil {
		if pending.CallID != id || pending.Source != source || pending.Turn != toolTurn {
			s.mu.Unlock()
			return errors.Join(api.ErrConversationRenewalRejected, errors.New("another original tool renewal remains unresolved"))
		}
		if pending.NewThread == "" {
			s.mu.Unlock()
			return api.ErrConversationRenewalUnknown
		}
		if s.binding.ThreadID != source || s.lastTurn != toolTurn || terminal(s.runs[toolTurn]) && s.runs[toolTurn] != "interrupted" {
			s.mu.Unlock()
			return s.recordDeferredRenewal(id, api.ErrConversationRenewalDeferred)
		}
	}
	d, exists := s.binding.Dreams[id]
	turn := s.binding.Scheduled[id]
	if idleTurn != nil {
		turn = *idleTurn
	} else if toolTurn != "" {
		turn = toolTurn
	}
	journalCreate := toolTurn != "" || idleTurn != nil
	if (idleTurn == nil && toolTurn == "" && (!exists || d.Thread != source || s.runs[turn] != "completed")) ||
		(toolTurn != "" && s.runs[turn] != "interrupted") ||
		s.binding.ThreadID != source || s.lastTurn != turn || !s.state.CanSend || s.run != "" ||
		idleTurn != nil && !s.conversationLocked().Observed {
		terminalMismatch := toolTurn != "" && (s.binding.ThreadID != source || s.lastTurn != turn || terminal(s.runs[turn]) && s.runs[turn] != "interrupted")
		s.mu.Unlock()
		if terminalMismatch {
			return api.ErrConversationRenewalRejected
		}
		return errors.New("对话已有新活动，暂不能交接")
	}
	s.mu.Unlock()
	if err := s.checkRenewalGuard(ctx, id); err != nil {
		return err
	}
	s.mu.Lock()
	c := s.client
	var attempted toolRenewalRecord
	freshAttempt := false
	if journalCreate {
		if idleTurn != nil && s.binding.ToolRenewal != nil && s.binding.ToolRenewal.CallID != id &&
			s.binding.ToolRenewal.NewThread != "" {
			previous := s.binding.ToolRenewal.CallID
			s.mu.Unlock()
			if err := s.recordDeferredRenewal(previous, api.ErrConversationRenewalDeferred); !errors.Is(err, api.ErrConversationRenewalDeferred) {
				return err
			}
			s.mu.Lock()
		}
		if s.binding.ToolRenewal != nil {
			attempted = *s.binding.ToolRenewal
			if attempted.CallID != id || attempted.Source != source || attempted.Turn != turn {
				s.mu.Unlock()
				return errors.Join(api.ErrConversationRenewalRejected, errors.New("another original tool renewal remains unresolved"))
			}
		} else {
			freshAttempt = true
			attempted = toolRenewalRecord{CallID: id, Source: source, Turn: turn, Attempted: true}
			s.binding.ToolRenewal = &attempted
			if err := s.save(); err != nil {
				s.binding.ToolRenewal = nil
				s.mu.Unlock()
				return err
			}
		}
	}
	s.mu.Unlock()
	var response threadExecutionResponse
	if journalCreate && attempted.NewThread != "" {
		// A known create result is read back under its original ID, never
		// dispatched a second time after a crash or a lost save response.
		params := s.connectionParams()
		params["threadId"] = attempted.NewThread
		if err := callDecode(ctx, c, "thread/resume", params, &response); err != nil {
			return err
		}
	} else if journalCreate && !freshAttempt {
		// The persisted attempt may have been sent before this process began.
		// A new thread/start would create a second unknown native thread.
		return api.ErrConversationRenewalUnknown
	} else {
		// thread/start creates only an empty native thread. The original
		// binding remains authoritative until the new ID is durably saved.
		if err := callDecode(ctx, c, "thread/start", s.connectionParams(), &response); err != nil {
			if idleTurn != nil && definiteTaskRejection(err) {
				s.mu.Lock()
				if s.binding.ToolRenewal != nil && s.binding.ToolRenewal.CallID == id {
					prior := s.binding.ToolRenewal
					s.binding.ToolRenewal = nil
					if s.save() != nil {
						s.binding.ToolRenewal = prior
					}
				}
				s.mu.Unlock()
				return err
			}
			if journalCreate {
				return api.ErrConversationRenewalUnknown
			}
			return err
		}
		if journalCreate {
			if response.Thread.ID == "" || response.Thread.ID == source {
				return api.ErrConversationRenewalUnknown
			}
			s.mu.Lock()
			if s.binding.ToolRenewal != nil && s.binding.ToolRenewal.CallID == id {
				s.binding.ToolRenewal.NewThread = response.Thread.ID
				if err := s.save(); err != nil {
					s.mu.Unlock()
					return err
				}
			}
			s.mu.Unlock()
		}
	}
	if response.Thread.ID == "" || response.Thread.ID == source {
		return ErrProtocol
	}
	if err := s.checkRenewalGuard(ctx, id); err != nil {
		return err
	}
	s.mu.Lock()
	if s.binding.ThreadID != source || s.lastTurn != turn || s.run != "" || !s.state.CanSend ||
		(idleTurn == nil && toolTurn == "" && s.runs[turn] != "completed") || (toolTurn != "" && s.runs[turn] != "interrupted") {
		s.mu.Unlock()
		return errors.New("原对话已有新活动，交接未切换")
	}
	err := api.CommitRenewal(ctx, response.Thread.ID, func() error {
		old := s.binding
		if old.LastReceipt != nil {
			s.binding.LastReceiptOwner = s.receiptOwnerLocked()
		}
		s.binding.ThreadID, s.binding.RenewedBy = response.Thread.ID, id
		if journalCreate {
			s.binding.ToolRenewal = nil
		}
		if s.opts.BotTools != nil {
			s.binding.RuntimeVersion = s.opts.BotTools.RuntimeVersion
		}
		s.binding.PastThreads = append(append([]string{}, old.PastThreads...), source)
		s.binding.Context, s.binding.Unsubmitted = contextseed.State{}, true
		s.binding.CompletionHistoryChecked = true
		if err := s.save(); err != nil {
			s.binding = old
			return err
		}
		// Usage totals and freshness belong to the native thread, not the retained
		// chat history. Reset only after the new binding is durably authoritative.
		s.usage, s.usageTurn, s.usageTotal = api.ContextUsage{}, "", 0
		s.usageReason = "new_session"
		s.residentExecution = *response.execution()
		s.lastTurn, s.run = "", ""
		s.state.Phase, s.state.Message = "idle", ""
		s.update()
		return nil
	})
	s.mu.Unlock()
	return s.recordDeferredRenewal(id, err)
}

func (s *Session) checkRenewalGuard(ctx context.Context, id string) error {
	return s.recordDeferredRenewal(id, api.CheckRenewalGuard(ctx))
}

func (s *Session) recordDeferredRenewal(id string, err error) error {
	if !errors.Is(err, api.ErrConversationRenewalDeferred) {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pending := s.binding.ToolRenewal
	if pending == nil || pending.CallID != id {
		return err
	}
	if pending.NewThread == "" {
		return api.ErrConversationRenewalUnknown
	}
	// A known, unused destination is retained in this native journal. It must
	// neither be adopted after a correction nor block a later, distinct Dream.
	old := s.binding.DeferredToolRenewals
	s.binding.DeferredToolRenewals = append(append([]toolRenewalRecord{}, old...), *pending)
	s.binding.ToolRenewal = nil
	if saveErr := s.save(); saveErr != nil {
		s.binding.ToolRenewal, s.binding.DeferredToolRenewals = pending, old
		return saveErr
	}
	return err
}

var _ api.ConversationRuntime = (*Session)(nil)

// Resume may prove a previously used thread has no rollout. A thread/start
// has no replay key, so journal intent before dispatch and only ever resume a
// known target. Pending input and decisions stay with their original owner.
func (s *Session) restoreMissingThread(ctx context.Context, c *Client, source string) (threadExecutionResponse, error) {
	var response threadExecutionResponse
	s.mu.Lock()
	if s.binding.ThreadID != source || s.binding.Pending != nil || len(s.binding.PendingApprovalIDs) != 0 ||
		s.binding.LastReceipt != nil && s.binding.LastReceipt.Outcome == "unknown" || s.binding.ToolRenewal != nil {
		s.mu.Unlock()
		return response, api.ErrConversationRenewalDeferred
	}
	prior := s.binding.Restore
	if prior != nil {
		s.mu.Unlock()
		if prior.Source != source || prior.NewThread == "" {
			return response, api.ErrConversationRenewalUnknown
		}
		params := s.connectionParams()
		params["threadId"] = prior.NewThread
		params["excludeTurns"] = true
		if err := callDecode(ctx, c, "thread/resume", params, &response); err != nil {
			return response, err
		}
		if response.Thread.ID != prior.NewThread {
			return response, ErrProtocol
		}
		return response, nil
	}
	s.binding.Restore = &toolRenewalRecord{CallID: "restore-" + opaque(source), Source: source, Attempted: true}
	err := s.save()
	s.mu.Unlock()
	if err != nil {
		return response, err
	}
	err = callDecode(ctx, c, "thread/start", s.connectionParams(), &response)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		if definiteTaskRejection(err) {
			s.binding.Restore = nil
			err = errors.Join(err, s.save())
		}
		return response, err
	}
	if response.Thread.ID == "" || response.Thread.ID == source || slices.Contains(s.binding.PastThreads, response.Thread.ID) {
		return response, ErrProtocol
	}
	s.binding.Restore.NewThread = response.Thread.ID
	return response, s.save()
}

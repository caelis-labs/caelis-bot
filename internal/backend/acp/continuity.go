package acp

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
)

type renewal struct {
	Source, Turn, Destination, Outcome string
}

func (e *Engine) archivePath(id string) string {
	return filepath.Join(e.options.Directory, "acp-resident-history", api.WorkFingerprint(id)+".json")
}

func (e *Engine) readPast(current *session) ([]*session, error) {
	dir := filepath.Dir(e.archivePath(""))
	files, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var past []*session
	for _, file := range files {
		if file.IsDir() || filepath.Ext(file.Name()) != ".json" {
			continue
		}
		saved, err := readSession(filepath.Join(dir, file.Name()))
		if err != nil {
			return nil, err
		}
		// An archive may have been saved just before an interrupted adoption.
		// The primary binding remains authoritative for that same session.
		if saved.Session != "" && saved.Session != current.Session {
			past = append(past, saved)
		}
	}
	return past, nil
}

// Call with e.mu held.
func (e *Engine) residents() []*session {
	all := append([]*session(nil), e.past...)
	if e.resident != nil {
		all = append(all, e.resident)
	}
	return all
}

func (e *Engine) ConversationState() api.ConversationState {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.resident
	if s == nil {
		return api.ConversationState{}
	}
	return api.ConversationState{Session: s.Session, ChatOwner: e.owner(s), Turn: s.Turn, TurnKey: s.Turn, Status: s.Phase,
		Observed: e.state == "ready" && s.connection != nil, Idle: e.canSend(s)}
}

func (e *Engine) canSend(s *session) bool {
	if e.state != "ready" || s.active != nil || s.connection == nil || s.connection.draftState == "busy" {
		return false
	}
	select {
	case <-s.connection.rpc.Done():
		// A turn can settle before the disconnect observer detaches the peer.
		return false
	default:
		return true
	}
}

func (e *Engine) RenewAfterTool(ctx context.Context, call api.ToolInvocation) (string, error) {
	if call.Provider != e.options.Agent.ID || call.CallID == "" || call.Session == "" || call.Turn == "" {
		return "", api.ErrConversationRenewalRejected
	}
	if err := lockwait.Lock(ctx, &e.op); err != nil {
		return "", err
	}
	defer e.op.Unlock()
	return e.rotate(ctx, call.CallID, call.Session, call.Turn, legacyRotation)
}

type rotationMode int

const (
	legacyRotation rotationMode = iota
	restoreRotation
	dailyRotation
)

func (e *Engine) RenewIdleConversation(ctx context.Context, id string, head api.ConversationState) error {
	if id == "" || head.Session == "" || !head.Observed || !head.Idle {
		return api.ErrConversationRenewalRejected
	}
	if err := lockwait.Lock(ctx, &e.op); err != nil {
		return err
	}
	defer e.op.Unlock()
	_, err := e.rotate(ctx, id, head.Session, head.Turn, dailyRotation)
	return err
}

// Called with e.mu held, both before native creation and at adoption.
func (e *Engine) canRotate(s *session, turn string) bool {
	return e.resident == s && !e.closed && !e.reconnecting && e.canSend(s) &&
		s.Turn == turn && s.Phase != "unknown" && s.LastReceipt.Outcome != "unknown" &&
		len(s.approvals) == 0 && s.PendingSeed == nil
}

// rotate shares native admission with submit, but keeps the retired connection
// alive for its in-flight updates and decisions. The native create gets one
// durable intent before any request. A restart can only read that original
// outcome, since ACP new-session has no standard idempotency key.
func (e *Engine) rotate(ctx context.Context, id, source, turn string, mode rotationMode) (string, error) {
	e.mu.Lock()
	for _, s := range e.residents() {
		if old, ok := s.Renewals[id]; ok {
			if old.Source != source || old.Turn != turn {
				e.mu.Unlock()
				return "", api.ErrConversationRenewalRejected
			}
			e.mu.Unlock()
			switch old.Outcome {
			case "accepted":
				return old.Destination, nil
			case "rejected":
				return "", api.ErrConversationRenewalRejected
			case "deferred":
				return "", api.ErrConversationRenewalDeferred
			default:
				return "", api.ErrConversationRenewalUnknown
			}
		}
	}
	s := e.resident
	if e.closed || s == nil || s.Session != source || mode == dailyRotation && !e.canRotate(s, turn) || mode == legacyRotation &&
		(s.connection == nil || s.Turn != turn || (s.active == nil && s.Phase != "completed")) {
		e.mu.Unlock()
		return "", api.ErrConversationRenewalRejected
	}
	if mode == dailyRotation {
		for _, entry := range s.Renewals {
			if entry.Source == source && entry.Outcome == "unknown" {
				e.mu.Unlock()
				return "", api.ErrConversationRenewalUnknown
			}
		}
	}
	e.mu.Unlock()
	if err := api.CheckRenewalGuard(ctx); err != nil {
		return "", err
	}
	// A failed initialize or local setup cannot have created a session.
	// Reserve the original identity only at the session/new boundary, before
	// either protocol can lose a response or the process can terminate.
	record := renewal{Source: source, Turn: turn, Outcome: "unknown"}
	dispatched := false
	beforeCreate := func() error {
		if err := api.CheckRenewalGuard(ctx); err != nil {
			return err
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.closed || e.resident != s || mode == dailyRotation && !e.canRotate(s, turn) {
			return api.ErrConversationRenewalDeferred
		}
		if s.Renewals == nil {
			s.Renewals = map[string]renewal{}
		}
		s.Renewals[id] = record
		if err := s.save(); err != nil {
			delete(s.Renewals, id)
			return err
		}
		dispatched = true
		return nil
	}
	fresh := &session{path: s.path, savedSession: savedSession{Version: 1, Phase: "idle", RenewedBy: id, Operations: map[string]operation{}}}
	c, err := e.launchSession(ctx, fresh, s.Workspace, "", true, beforeCreate)
	if err != nil {
		if !dispatched {
			return "", errors.Join(api.ErrConversationRenewalDeferred, err)
		}
		if rpcErrorCode(err, -32602) || rpcErrorCode(err, -32601) || rpcErrorCode(err, -32000) {
			return "", e.finishRenewal(s, id, record, "rejected", api.ErrConversationRenewalRejected)
		}
		return "", errors.Join(api.ErrConversationRenewalUnknown, err)
	}
	adopted := false
	defer func() {
		if !adopted {
			_ = c.close()
		}
	}()
	actual, err := c.selectExecution(ctx, api.WorkModel(e.options.Execution))
	if err != nil {
		return "", e.finishRenewal(s, id, record, "rejected", api.ErrConversationRenewalRejected)
	}
	fresh.Session, fresh.Workspace, fresh.Execution = string(c.id), s.Workspace, actual
	if mode == restoreRotation {
		fresh.Items = []api.Item{{
			ID: "acp-context-" + api.WorkFingerprint(fresh.Session), Kind: "controlNotice", Status: "completed",
			Text:   "Earlier messages are saved. New messages will use a fresh context.",
			SeenAt: time.Now().UnixMicro(),
		}}
	}
	if err := api.CheckRenewalGuard(ctx); err != nil {
		return "", e.finishRenewal(s, id, record, "deferred", err)
	}
	err = api.CommitRenewal(ctx, fresh.Session, func() error {
		e.mu.Lock()
		defer e.mu.Unlock()
		if fresh.Session == "" || fresh.Session == source || mode == dailyRotation && !e.canRotate(s, turn) {
			return api.ErrConversationRenewalDeferred
		}
		record.Destination, record.Outcome = fresh.Session, "accepted"
		archive := e.archivePath(s.Session)
		s.Renewals[id] = record
		if err := localstate.EnsurePrivateDirectory(filepath.Dir(archive)); err != nil {
			return err
		}
		if err := localstate.WriteConfirmed(archive, s.savedSession); err != nil {
			return err
		}
		// The new primary is the commit marker. An archive of the still-current
		// session is ignored if the process stops before the marker is durable.
		fresh.Renewals = map[string]renewal{id: record}
		if err := fresh.save(); err != nil {
			return err
		}
		s.path = archive
		fresh.connection = c
		e.past = append(e.past, s)
		e.resident, e.state, e.issue = fresh, "ready", ""
		// A daily switch stays inside the healthy ingress generation. Bound
		// replies still carry their original SystemOwner.
		if mode != dailyRotation {
			e.epoch = rand.Text()
		}
		e.signal()
		adopted = true
		return nil
	})
	if adopted {
		go e.observeConnection(fresh, c, true)
		go e.closeRetiredWhenIdle(s)
		return fresh.Session, err
	}
	if errors.Is(err, api.ErrConversationRenewalDeferred) {
		return "", e.finishRenewal(s, id, record, "deferred", err)
	}
	return "", e.finishRenewal(s, id, record, "unknown", errors.Join(api.ErrConversationRenewalUnknown, err))
}

func (e *Engine) finishRenewal(s *session, id string, record renewal, outcome string, cause error) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	record.Outcome = outcome
	s.Renewals[id] = record
	if err := s.save(); err != nil {
		record.Outcome = "unknown"
		s.Renewals[id] = record
		return errors.Join(api.ErrConversationRenewalUnknown, err)
	}
	return cause
}

// Record the single shutdown owner until Engine.Close can join it. The
// retired connection is detached before closing RPC, so the disconnect
// observer cannot force-kill a child exiting on EOF before Cmd.Wait reaps it.
type residentRetirement struct {
	done   chan struct{}
	cancel context.CancelFunc
	err    error // published by closing done
}

func (r *residentRetirement) wait(ctx context.Context) error {
	// A shorter caller deadline must still force cleanup and join the SDK waiter.
	stop := context.AfterFunc(ctx, r.cancel)
	defer stop()
	<-r.done
	return r.err
}

func (e *Engine) closeRetiredWhenIdle(s *session) {
	e.mu.Lock()
	if active := s.active; active != nil {
		e.mu.Unlock()
		<-active.done
		e.mu.Lock()
	}
	if e.closed || s.connection == nil {
		// Engine.Close or the disconnect observer already owns this child.
		e.mu.Unlock()
		return
	}
	c := s.connection
	s.connection = nil
	// Use the idle Worker shutdown budget. Engine.Close cancels e.life before
	// joining children, which would otherwise force a concurrent normal exit.
	ctx, cancel := context.WithTimeout(context.Background(), idleAgentShutdownTimeout)
	r := &residentRetirement{done: make(chan struct{}), cancel: cancel}
	s.retirement = r
	e.signal()
	e.mu.Unlock()

	defer cancel()
	r.err = c.shutdown(ctx)
	close(r.done)
}

func (e *Engine) consumeSeed(s *session, tools *api.ToolConnection) {
	if tools == nil || tools.ConsumeContext == nil {
		return
	}
	e.mu.Lock()
	pending := s.PendingSeed
	if pending != nil && s.save() != nil {
		pending = nil
	}
	e.mu.Unlock()
	if pending == nil || tools.ConsumeContext(*pending) != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if s.PendingSeed == pending {
		s.PendingSeed = nil
		if s.save() != nil {
			s.PendingSeed = pending
		}
	}
}

package codex

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

const (
	workerReadLifetime = 10 * time.Minute
	workerReadLimit    = 64
)

type workerReadObservation struct {
	task                   *taskRecord
	client                 *Client
	epoch                  uint64
	id, owner, thread, run string
	firstUnread, key       string
	state                  nativeThreadReadState
	previous               workerread.Proof
}

// Hold only completed deliveries, never message text, partial chunks or
// notification-only evidence. This cache survives transport reconnects only.
type workerReadDelivery struct {
	id, owner, thread, first, run string
	proof                         workerread.Proof
	expires                       time.Time
	revision                      string
	attempted, notified           uint64
	rejected                      bool // retain proof for a later delivery, never retry a refusal
}

func (s *Session) captureWorkerReadState(ctx context.Context, id string, task *taskRecord, client *Client, epoch uint64, raw json.RawMessage) {
	read := workerread.FromContext(ctx)
	if read == nil || task.Run == "" || task.Thread == s.binding.ThreadID || task.Owner != s.workOwnerLocked() {
		return
	}
	state, unread := unreadTurnState(raw)
	first := task.Run
	if unread {
		first = state.FirstUnread.TurnID
	} else {
		// A valid explicit null may precede publication. Older peers, a
		// malformed sidecar and a manual threadStart mark give no authority.
		var position struct {
			First json.RawMessage `json:"firstUnread"`
		}
		if state.Revision == "" || json.Unmarshal(raw, &position) != nil || string(position.First) != "null" {
			return
		}
	}
	obs := workerReadObservation{task: task, client: client, epoch: epoch, id: id, owner: task.Owner, thread: task.Thread, run: task.Run,
		firstUnread: first, state: state,
		key: opaque(task.Owner, s.binding.OwnerEndpoint, id, task.Thread, strconv.FormatUint(epoch, 10), state.Revision)}
	if prior := s.workerReads[task.Thread]; prior != nil && prior.id == id && prior.owner == task.Owner && time.Now().Before(prior.expires) {
		obs.previous = prior.proof
	}
	read.Snapshot = obs
}

func (s *Session) confirmWorkerRead(obs workerReadObservation, proof workerread.Proof) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.binding.Tasks[obs.id] != obs.task || s.closed || s.closing {
		return
	}
	d := &workerReadDelivery{id: obs.id, owner: obs.owner, thread: obs.thread, first: obs.firstUnread, run: obs.run,
		proof: proof, expires: time.Now().Add(workerReadLifetime)}
	if !s.ownsWorkerReadLocked(d) {
		return
	}
	if s.workerReads == nil {
		s.workerReads = make(map[string]*workerReadDelivery)
	}
	// A backlog of already-read threads must not block a new delivery.
	if len(s.workerReads) >= workerReadLimit && s.workerReads[d.thread] == nil {
		var oldest *workerReadDelivery
		for _, old := range s.workerReads {
			if oldest == nil || old.expires.Before(oldest.expires) {
				oldest = old
			}
		}
		delete(s.workerReads, oldest.thread)
	}
	s.workerReads[d.thread] = d
	if obs.state.FirstUnread != nil {
		d.revision = obs.state.Revision
		if s.client == obs.client && s.epoch == obs.epoch {
			s.sendWorkerReadLocked(d, obs.state)
			return
		}
	}
	// A read-state change may already have arrived before the MCP write.
	s.checkWorkerReadLocked(d)
}

func (s *Session) ownsWorkerReadLocked(d *workerReadDelivery) bool {
	t := s.binding.Tasks[d.id]
	return t != nil && t.Thread == d.thread && t.Thread != s.binding.ThreadID && !s.binding.LostOwnerTasks[d.id] &&
		t.Owner == d.owner && d.owner == s.workOwnerLocked() && t.Run == d.run && t.Pending == "" && time.Now().Before(d.expires)
}

func (s *Session) workerReadChangedLocked(thread string, raw json.RawMessage) {
	d := s.workerReads[thread]
	if d == nil {
		return
	}
	state, ok := unreadTurnState(raw)
	if !ok {
		if state.FirstUnread != nil && state.FirstUnread.Type == "threadStart" {
			delete(s.workerReads, thread)
		}
		return
	}
	if d.revision == "" && state.FirstUnread.TurnID == d.first && d.notified != s.epoch {
		d.notified = s.epoch
		s.checkWorkerReadLocked(d)
	}
}

// Terminal Workers are normally skipped on reconnect. Recheck only the
// original deliveries that could not be settled, without resuming a thread.
func (s *Session) recoverWorkerReadsLocked() {
	for thread, d := range s.workerReads {
		if !time.Now().Before(d.expires) {
			delete(s.workerReads, thread)
		} else if !d.rejected {
			s.checkWorkerReadLocked(d)
		}
	}
}

func (s *Session) checkWorkerReadLocked(d *workerReadDelivery) {
	if !s.ownsWorkerReadLocked(d) || s.client == nil || s.state.Connection != "ready" || s.closed || s.closing {
		return
	}
	c, epoch := s.client, s.epoch
	go func() {
		ctx, cancel := context.WithTimeout(s.life, 2*time.Second)
		defer cancel()
		thread, err := readThreadState(ctx, c, d.thread)
		if err != nil || len(thread.Turns) != 1 || thread.Turns[0].ID != d.run || thread.Turns[0].Status != "completed" {
			return
		}
		state, ok := unreadTurnState(thread.readState)
		if !ok || state.FirstUnread.TurnID != d.first {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.client == c && s.epoch == epoch && s.workerReads[d.thread] == d && (d.revision == "" || state.Revision == d.revision) {
			s.sendWorkerReadLocked(d, state)
		}
	}()
}

func (s *Session) sendWorkerReadLocked(d *workerReadDelivery, state nativeThreadReadState) {
	c, epoch := s.client, s.epoch
	if c == nil || s.state.Connection != "ready" || d.attempted == epoch || !s.ownsWorkerReadLocked(d) {
		return
	}
	d.revision, d.attempted = state.Revision, epoch
	go func() {
		ctx, cancel := context.WithTimeout(s.life, time.Second)
		defer cancel()
		s.mu.Lock()
		same := s.client == c && s.epoch == epoch && !s.closed && !s.closing && s.workerReads[d.thread] == d && s.ownsWorkerReadLocked(d)
		s.mu.Unlock()
		if !same {
			return
		}
		err := state.markRead(ctx, c, d.thread)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.workerReads[d.thread] != d || s.epoch != epoch {
			return
		}
		var refusal *NativeError
		switch {
		case err == nil:
			if d.first == d.run || !s.ownsWorkerReadLocked(d) {
				delete(s.workerReads, d.thread)
				return
			}
			// The acknowledged revision started at an earlier turn. The
			// delivered continuation may not have been published as unread
			// yet. Keep its original proof and deadline, but never reuse the
			// earlier revision or let its in-flight checks act on this one.
			next := &workerReadDelivery{id: d.id, owner: d.owner, thread: d.thread,
				first: d.run, run: d.run, proof: d.proof, expires: d.expires}
			s.workerReads[d.thread] = next
			s.checkWorkerReadLocked(next) // notification may have raced the reply
		case errors.As(err, &refusal):
			// A conflict may be the next turn arriving. Only a new, complete
			// read can establish authority for its revision and unread range.
			d.rejected = true
		}
	}()
}

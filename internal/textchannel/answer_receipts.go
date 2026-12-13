package textchannel

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

const (
	answerNotSubmitted = "本地记录不可用，回答未提交；请重试。"
	answerUnconfirmed  = "回答投递结果待核对，不会自动重发。"
	answerScopeExpired = "这次提交的卡片已失效，请刷新后重新作答。"
)

// A claim write can outlive its caller. Keep its completion attached to the
// exact in-memory fence until a later checkpoint accounts for the outcome.
type pendingAnswerAdmission struct {
	before                         asyncQuestion
	replyID, operationID, replyKey string
	failure                        *localstate.WriteError
	resolved, rejected             bool
}

// The Store lock owns both the observation and any use of its result.
func (a *pendingAnswerAdmission) poll() bool {
	if !a.resolved {
		select {
		case completion := <-a.failure.Completion:
			var failure *localstate.WriteError
			a.rejected = errors.As(completion.Err, &failure) && failure.Stage == "rename" && !failure.MayHavePublished
			a.resolved = true
		default:
		}
	}
	return a.resolved
}

func (s *Store) resolveAnswerAdmissionLocked() error {
	admission := s.pendingAnswerAdmission
	if admission == nil {
		return nil
	}
	if !admission.poll() {
		return admission.failure
	}
	if !admission.rejected {
		return nil
	}
	s.recordReplyLocked(admission.replyKey, answerNotSubmitted)
	before := admission.before
	q := s.state.AsyncQuestions[before.ShortID]
	if q.State != "unknown" || q.Fingerprint != before.Fingerprint || q.ReplyID != admission.replyID || q.OperationID != admission.operationID {
		return nil
	}

	// The original writer definitively left the prior checkpoint in place
	// and this attempt never entered the Runtime. Respect later card closures.
	q = s.rejectedAsyncLocked(q)
	if q.State == "" {
		q.Title, q.Options, q.Presentation, q.TaskTitle = before.Title, before.Options, before.Presentation, before.TaskTitle
	}
	s.state.AsyncQuestions[before.ShortID] = q
	key := asyncKey(q)
	delete(s.state.AsyncReceipts, key)
	if q.State == "" {
		delete(s.state.AsyncClosed, key)
	} else {
		s.state.AsyncClosed[key] = q
	}
	s.revision++
	return nil
}

func answerReceiptKey(requestID string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(requestID)))
}

// ReadQuestionReceipt reads only the outcome for the original card generation
// and answer attempt. It has no submission path and works for compacted receipts.
func (s *Store) ReadQuestionReceipt(shortID, binding, receiptKey string) string {
	if shortID == "" || binding == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	q := s.state.AsyncQuestions[shortID]
	if q.Fingerprint == binding {
		return readAnswerOutcome(q, receiptKey)
	}
	for _, records := range []map[string]asyncQuestion{s.state.AsyncReceipts, s.state.AsyncClosed} {
		for _, q := range records {
			if q.ShortID == shortID && q.Fingerprint == binding {
				return readAnswerOutcome(q, receiptKey)
			}
		}
	}
	return ""
}

func readAnswerOutcome(q asyncQuestion, key string) string {
	if q.ReplyID != "" && (key == "" || key == answerReceiptKey(q.ReplyID)) {
		return q.State
	}
	if q.RejectedReplyID != "" && (key == "" || key == answerReceiptKey(q.RejectedReplyID)) {
		return "rejected"
	}
	return ""
}

// ReserveWorkerFinish excludes new claims until the finish receipt and card
// cleanup are complete. A claim writer may already hold mu. Never wait for it
// under the task operation lock, or hold mu while calling the task manager.
func (s *Store) ReserveWorkerFinish(work string) func() {
	if !s.mu.TryLock() {
		return nil
	}
	defer s.mu.Unlock()
	_ = s.resolveAnswerAdmissionLocked()
	if s.finishingWorkers[work] {
		return nil
	}
	for _, q := range s.state.AsyncQuestions {
		if q.WorkID == work && (q.State == "unknown" || q.State == "dispatching") {
			return nil
		}
	}
	if s.finishingWorkers == nil {
		s.finishingWorkers = make(map[string]bool)
	}
	s.finishingWorkers[work] = true
	return func() {
		s.mu.Lock()
		delete(s.finishingWorkers, work)
		s.mu.Unlock()
	}
}

type AsyncAnswerReceipt struct{ WorkID, OperationID string }

func (s *Store) AsyncAnswerReceipts() []AsyncAnswerReceipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.resolveAnswerAdmissionLocked()
	out := []AsyncAnswerReceipt{}
	for _, q := range s.state.AsyncReceipts {
		if q.State == "unknown" && q.WorkID != "" && q.OperationID != "" {
			out = append(out, AsyncAnswerReceipt{q.WorkID, q.OperationID})
		}
	}
	return out
}

// Exact original-owner proof settles delivery, never re-sends an answer. A
// definitive rejection restores pending only while the original source is valid;
// its exact text must be re-observed before a subsequent answer can be sent.
func (s *Store) SettleAsyncOperation(work, operation, outcome string) error {
	if outcome != "accepted" && outcome != "rejected" {
		return nil
	}
	s.mu.Lock()
	_ = s.resolveAnswerAdmissionLocked()
	var replies []struct{ request, binding, outcome string }
	observer := s.onQuestionReplyOutcome
	committed := false
	defer func() {
		s.mu.Unlock()
		if committed && observer != nil {
			for _, reply := range replies {
				observer(reply.request, reply.binding, reply.outcome)
			}
		}
	}()
	previous := s.state
	s.state = cloneMaintenanceState(s.state)
	changed := false
	for id, q := range s.state.AsyncQuestions {
		if q.WorkID != work || q.OperationID != operation || q.State != "unknown" {
			continue
		}
		replies = append(replies, struct{ request, binding, outcome string }{q.ReplyID, q.Fingerprint, outcome})
		if outcome == "accepted" {
			q.State = "answered"
			q.ClosedAt = time.Now().Unix()
		} else {
			q = s.rejectedAsyncLocked(q)
		}
		s.state.AsyncQuestions[id] = q
		if q.State != "" {
			s.state.AsyncClosed[asyncKey(q)] = q
		}
		changed = true
	}
	if changed {
		if err := s.save(); err != nil {
			s.state = previous
			return err
		}
	}
	committed = true
	return nil
}

func (s *Store) migrateAnswerReceipt(q asyncQuestion) asyncQuestion {
	if q.OperationID != "" || q.WorkID == "" || q.ReplyID == "" {
		return q
	}
	found := ""
	for key := range s.state.Replies {
		parts := strings.SplitN(key, "\x00", 3)
		if len(parts) != 3 || parts[2] != q.ReplyID {
			continue
		}
		candidate := WorkerAnswerRequestID(Inbound{Channel: parts[0], Conversation: parts[1], ID: parts[2]}, q.WorkID, q.ItemID)
		if found != "" && found != candidate {
			return q
		}
		found = candidate
	}
	q.OperationID = found
	return q
}

// Rejection proves no answer effect, but cannot undo a prior local task/owner
// closure. All three receipt paths use the same presentation boundary.
func (s *Store) rejectedAsyncLocked(q asyncQuestion) asyncQuestion {
	q.RejectedReplyID = q.ReplyID
	q.State, q.ReplyID, q.OperationID = "", "", ""
	switch {
	case q.ClosedAt > 0 && q.Reason != "":
		q.State = "expired"
		if q.Reason == "owner_replaced" || q.Reason == "question_replaced" {
			q.State = "superseded"
		}
	case s.state.AsyncRetired[q.Fingerprint] || s.state.AsyncActive[q.ItemID] != q.Fingerprint:
		q.State, q.Reason, q.ClosedAt = "superseded", "question_replaced", time.Now().Unix()
	case asyncExpired(q):
		q.State, q.Reason, q.ClosedAt = "expired", "deadline", time.Now().Unix()
	}
	return q
}

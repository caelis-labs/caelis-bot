package textchannel

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

const asyncQuestionMaxAge = 24 * time.Hour

// WorkerQuestionClosure binds terminal state to the observed generation.
// A completed turn alone does not close its unanswered fields.
func WorkerQuestionClosure(w api.WorkState) string {
	switch {
	case w.StopRequested || w.Task.Status == "cancelled" || w.Task.Status == "canceled":
		return "task_cancelled"
	case w.Task.Status == "failed":
		return "task_ended"
	case w.TaskEnded:
		return "task_completed"
	}
	return ""
}

func asyncKey(q asyncQuestion) string { return fmt.Sprintf("%s:%d", q.Fingerprint, q.Index) }
func asyncDeadline(q asyncQuestion) int64 {
	if q.ExpiresAt != 0 {
		return q.ExpiresAt
	}
	return q.IssuedAt + int64(asyncQuestionMaxAge/time.Second)
}
func asyncExpired(q asyncQuestion) bool {
	deadline := asyncDeadline(q)
	return deadline > 0 && time.Now().Unix() >= deadline
}
func closedAsync(state string) bool {
	return state == "dismissed" || state == "expired" || state == "superseded"
}
func questionReceiptKey(q asyncQuestion) string {
	if q.State != "unknown" || q.ReplyID == "" {
		return ""
	}
	return answerReceiptKey(q.ReplyID)
}
func asyncButtonProjection(id string, q asyncQuestion) AsyncButtonQuestion {
	return AsyncButtonQuestion{
		Index: q.Index, ShortID: id, Fingerprint: q.Fingerprint, Title: q.Title, Options: append([]string(nil), q.Options...),
		State: q.State, TaskTitle: q.TaskTitle, WorkerSource: q.WorkID != "", ReceiptKey: questionReceiptKey(q), Reason: q.Reason, ExpiresAt: asyncDeadline(q),
		RejectedReplyID: q.RejectedReplyID, Presentation: q.Presentation, Presented: q.Presented,
	}
}
func (s *Store) questionCard(q AsyncButtonQuestion) api.QuestionCard {
	card := api.QuestionCard{AnswerScope: s.answerScope, RejectedReplyID: q.RejectedReplyID, ShortID: q.ShortID,
		Binding: q.Fingerprint, Title: q.Title, Options: q.Options, State: q.State,
		TaskTitle: q.TaskTitle, WorkerSource: q.WorkerSource, ReceiptKey: q.ReceiptKey, ExpiresAt: q.ExpiresAt, Reason: q.Reason}
	if q.Presentation != nil && validateQuestionPresentation(*q.Presentation, q.Title, q.Options) == nil {
		card.Title, card.Context, card.Options = q.Presentation.Title, q.Presentation.Context, append([]string(nil), q.Presentation.Options...)
	}
	return card
}

// WorkerPendingInputTasks identifies tasks still waiting for a user answer.
func (s *Store) WorkerPendingInputTasks() map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]bool{}
	for _, q := range s.state.AsyncQuestions {
		if q.WorkID != "" && q.State == "" && s.openWorkerQuestion(q) {
			out[q.WorkID] = true
		}
	}
	return out
}

func (s *Store) openWorkerQuestion(q asyncQuestion) bool {
	return !asyncExpired(q) && s.state.AsyncActive[q.ItemID] == q.Fingerprint
}

// WorkerQuestionCards projects the Worker transcript, including terminal
// states. Decision admission and the active drawer filter on lifecycle state.
func (s *Store) WorkerQuestionCards(workID string) []api.QuestionCard {
	if workID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.resolveAnswerAdmissionLocked()
	var cards []api.QuestionCard
	seen := make(map[string]bool)
	add := func(id string, q asyncQuestion) {
		seen[asyncKey(q)] = true
		cards = append(cards, s.questionCard(asyncButtonProjection(id, q)))
	}
	for id, q := range s.state.AsyncQuestions {
		if q.WorkID == workID && (q.State != "" || s.openWorkerQuestion(q)) {
			add(id, q)
		}
	}
	for key, q := range s.state.AsyncClosed {
		if q.WorkID == workID && !seen[key] && (q.State == "answered" || closedAsync(q.State)) {
			add(q.ShortID, q)
		}
	}
	sort.Slice(cards, func(i, j int) bool {
		if cards[i].ShortID != cards[j].ShortID {
			return cards[i].ShortID < cards[j].ShortID
		}
		return cards[i].Binding < cards[j].Binding
	})
	return cards
}

func (s *Store) activeChatQuestionLocked(q asyncQuestion, now int64) bool {
	if (q.WorkID != "" && !q.Presented) || s.state.AsyncActive[q.ItemID] != q.Fingerprint {
		return false
	}
	card := api.QuestionCard{State: q.State, Reason: q.Reason, ExpiresAt: asyncDeadline(q)}
	return card.InInteractionQueue(now)
}

// ChatQuestionsIdle is called under task and backend admission during a
// scheduled restart. Never wait on an answer writer while holding those locks.
func (s *Store) ChatQuestionsIdle() bool {
	if !s.mu.TryLock() {
		return false
	}
	defer s.mu.Unlock()
	if s.resolveAnswerAdmissionLocked() != nil {
		return false
	}
	now := time.Now().Unix()
	for _, q := range s.state.AsyncQuestions {
		if s.activeChatQuestionLocked(q, now) {
			return false
		}
	}
	return true
}

// ActiveChatQuestions includes original requests even when their transcript
// page is unloaded. A Worker question joins this surface only after present.
func (s *Store) ActiveChatQuestions() []api.QuestionCard {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.resolveAnswerAdmissionLocked()
	type entry struct {
		id string
		q  asyncQuestion
	}
	var live []entry
	now := time.Now().Unix()
	for id, q := range s.state.AsyncQuestions {
		if s.activeChatQuestionLocked(q, now) {
			live = append(live, entry{id, q})
		}
	}
	sort.Slice(live, func(i, j int) bool {
		if live[i].q.IssuedAt != live[j].q.IssuedAt {
			return live[i].q.IssuedAt < live[j].q.IssuedAt
		}
		if live[i].q.Fingerprint == live[j].q.Fingerprint {
			return live[i].q.Index < live[j].q.Index
		}
		return live[i].id < live[j].id
	})
	out := make([]api.QuestionCard, 0, len(live))
	for _, e := range live {
		q := e.q
		out = append(out, s.questionCard(asyncButtonProjection(e.id, q)))
	}
	return out
}

func (s *Store) closeAsyncLocked(id string, q asyncQuestion, state, reason string) {
	q.State, q.Reason, q.ClosedAt = state, reason, time.Now().Unix()
	s.state.AsyncQuestions[id] = q
	s.state.AsyncClosed[asyncKey(q)] = q
}

// ReconcileAsync also runs on the host clock: offline and idle questions expire.
// Missing bounded history and an unobserved Worker are never terminal evidence.
func (s *Store) ReconcileAsync(snapshot api.Snapshot, work []api.WorkState) error {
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
	changed := s.compactClosedQuestionCopies()
	if admission := s.pendingAnswerAdmission; admission != nil && admission.rejected {
		changed = true
	}
	// Every terminal observation is scoped to its original question identities.
	// A delayed failure/cancel is no more current than a delayed explicit finish.
	// Hash each observed item once, not once per pending question.
	workerClosures := map[string]string{}
	for _, w := range work {
		reason := WorkerQuestionClosure(w)
		if reason != "" {
			for _, item := range w.AsyncQuestions {
				workerClosures[asyncFingerprint(item, w.Runtime, w.Task.ID)] = reason
			}
		}
	}
	for id, q := range s.state.AsyncQuestions {
		original := snapshot
		if q.WorkID == "" && s.residentSnapshot != nil && snapshot.RuntimeOwner != q.Owner {
			// During startup the original resident may still be attaching.
			original, _ = s.residentSnapshot(q.Owner)
		}
		if q.State == "unknown" && q.WorkID == "" && original.RuntimeOwner == q.Owner && original.LastReceipt.ID == q.ReplyID {
			if original.LastReceipt.Outcome == "accepted" || original.LastReceipt.Outcome == "rejected" {
				replies = append(replies, struct{ request, binding, outcome string }{q.ReplyID, q.Fingerprint, original.LastReceipt.Outcome})
			}
			if original.LastReceipt.Outcome == "accepted" {
				q.State = "answered"
				q.ClosedAt = time.Now().Unix()
				s.state.AsyncClosed[asyncKey(q)] = q
				changed = true
			} else if original.LastReceipt.Outcome == "rejected" {
				q = s.rejectedAsyncLocked(q)
				if q.State != "" {
					s.state.AsyncClosed[asyncKey(q)] = q
				}
				changed = true
			}
			s.state.AsyncQuestions[id] = q
		}
		if q.State != "" && q.State != "unknown" && q.State != "dispatching" {
			continue
		}
		state, reason := "", ""
		if asyncExpired(q) {
			state, reason = "expired", "deadline"
		}
		if q.WorkID == "" && original.RuntimeOwner != "" && original.RuntimeOwner != q.Owner && (original.Connection == "ready" || original.Connection == "connected") {
			state, reason = "superseded", "owner_replaced"
		}
		for _, w := range work {
			if q.WorkID == "" || w.Task.ID != q.WorkID || w.Runtime != q.Owner {
				continue
			}
			if q.State == "" && q.TaskTitle != w.Task.Title {
				q.TaskTitle = w.Task.Title
				s.state.AsyncQuestions[id] = q
				changed = true
			}
		}
		if closure := workerClosures[q.Fingerprint]; q.WorkID != "" && closure != "" {
			state, reason = "expired", closure
		}
		if state != "" {
			if q.State == "unknown" || q.State == "dispatching" {
				if q.ClosedAt == 0 {
					q.Reason, q.ClosedAt = reason, time.Now().Unix()
					s.state.AsyncQuestions[id] = q
					changed = true
				}
			} else {
				s.closeAsyncLocked(id, q, state, reason)
				changed = true
			}
		}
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

// ProjectQuestions always resolves cached IM cards against the durable ledger.
// An old cache or reused Q number cannot revive a pending control.
func (s *Store) ProjectQuestions(items []api.Item) ([]api.Item, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.resolveAnswerAdmissionLocked()
	result := append([]api.Item(nil), items...)
	for i, item := range result {
		if reply := item.QuestionReply; reply != nil {
			q, ok := s.state.AsyncQuestions[reply.ShortID]
			if ok && q.Fingerprint == reply.Binding && q.ReplyID == item.RequestID {
				copy := *reply
				switch q.State {
				case "answered":
					copy.Outcome = "accepted"
				case "dispatching":
					copy.Outcome = "sending"
				case "unknown":
					copy.Outcome = "unknown"
				}
				item.QuestionReply, item.Status = &copy, copy.Outcome
				result[i] = item
			}
		}
		if len(item.QuestionCards) == 0 {
			continue
		}
		item.QuestionCards = append([]api.QuestionCard(nil), item.QuestionCards...)
		for n, card := range item.QuestionCards {
			card.AnswerScope = s.answerScope
			q, ok := s.state.AsyncQuestions[card.ShortID]
			if !ok || q.Fingerprint != card.Binding || q.ItemID != item.ID {
				ok = false
				for _, old := range s.state.AsyncClosed {
					if old.ItemID == item.ID && old.Fingerprint == card.Binding && old.ShortID == card.ShortID {
						q, ok = old, true
						break
					}
				}
			}
			if ok {
				card.WorkerSource = q.WorkID != ""
				card.ReceiptKey = questionReceiptKey(q)
				card.State, card.Reason, card.ExpiresAt, card.RejectedReplyID = q.State, q.Reason, asyncDeadline(q), q.RejectedReplyID
				if q.TaskTitle != "" {
					card.TaskTitle = q.TaskTitle
				}
				// The IM card already holds its original display. A compact
				// terminal tombstone updates lifecycle only, never erases it.
				if q.Title != "" {
					card.Title, card.Context, card.Options = q.Title, "", append([]string(nil), q.Options...)
				}
				if q.Presentation != nil && validateQuestionPresentation(*q.Presentation, q.Title, q.Options) == nil {
					card.Title, card.Context, card.Options = q.Presentation.Title, q.Presentation.Context, append([]string(nil), q.Presentation.Options...)
				}
			} else {
				card.State, card.Reason = "expired", "reference_retired"
			}
			item.QuestionCards[n] = card
		}
		result[i] = item
	}
	return result, s.revision + uint64(len(s.state.ReplyOrder))
}

// Dismiss never dispatches an answer, approval, or a new Worker turn.
func (s *Store) DismissQuestion(_ context.Context, requestID, id, binding string) string {
	if requestID == "" || binding == "" {
		return "问题暂不可用。"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	q, ok := s.state.AsyncQuestions[id]
	if !ok || q.Fingerprint != binding {
		return "这条问题卡片已失效，请使用最新卡片。"
	}
	if q.State == "answered" {
		return "回答已提交，不会撤回答案。"
	}
	if q.State == "unknown" || q.State == "dispatching" {
		return "回答投递结果待核对，不能撤回或重复提交。"
	}
	if closedAsync(q.State) {
		return "问题已关闭，未提供答案。"
	}
	state, reason := "dismissed", "user_dismissed"
	if asyncExpired(q) {
		state, reason = "expired", "deadline"
	}
	s.closeAsyncLocked(id, q, state, reason)
	if err := s.save(); err != nil {
		s.state.AsyncQuestions[id] = q
		delete(s.state.AsyncClosed, asyncKey(q))
		return "本地记录不可用，问题未关闭；请重试。"
	}
	return "问题已关闭，未提供答案。"
}

func (s *Store) PresentWorkerQuestion(id string, presentation *api.QuestionPresentation, chatOwner string) (api.Item, error) {
	return s.PresentBoundWorkerQuestion(id, "", presentation, chatOwner)
}

func (s *Store) PresentBoundWorkerQuestion(id, binding string, presentation *api.QuestionPresentation, chatOwner string) (api.Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q, ok := s.state.AsyncQuestions[id]
	if !ok || binding != "" && q.Fingerprint != binding || q.WorkID == "" || q.State != "" || asyncExpired(q) || s.state.AsyncActive[q.ItemID] != q.Fingerprint {
		return api.Item{}, fmt.Errorf("original Worker question is no longer pending")
	}
	if presentation != nil {
		if err := validateQuestionPresentation(*presentation, q.Title, q.Options); err != nil {
			return api.Item{}, err
		}
		// Re-presentation cannot silently relabel choices a user may already be reading.
		if q.Presented && (q.Presentation == nil || q.Presentation.Title != presentation.Title || q.Presentation.Context != presentation.Context || !slices.Equal(q.Presentation.Options, presentation.Options)) {
			return api.Item{}, fmt.Errorf("question already presented with different wording")
		}
	}
	old := q
	if presentation != nil {
		value := *presentation
		value.Options = append([]string(nil), presentation.Options...)
		q.Presentation = &value
	}
	if !q.Presented {
		// Sibling fields share one published IM item. The first presentation
		// fixes its conversation, including local-only pre-upgrade items.
		for _, entry := range s.asyncQuestionsLocked(q.ItemID, q.Fingerprint) {
			if entry.Question.Presented {
				chatOwner = entry.Question.PresentationOwner
				break
			}
		}
		q.PresentationOwner = chatOwner
	}
	q.Presented = true
	s.state.AsyncQuestions[id] = q
	if err := s.save(); err != nil {
		s.state.AsyncQuestions[id] = old
		return api.Item{}, err
	}
	item := api.Item{ID: q.ItemID, ChatOwner: q.PresentationOwner, TurnKey: q.TurnKey, Kind: "assistant", Status: "completed", Text: s.asyncCardTextForLocked(q.ItemID, q.Fingerprint, true)}
	for _, entry := range s.asyncQuestionsLocked(q.ItemID, q.Fingerprint) {
		field := entry.Question
		if field.Presented {
			item.QuestionCards = append(item.QuestionCards, s.questionCard(asyncButtonProjection(entry.ID, field)))
		}
	}
	return item, nil
}
func (s *Store) PresentedQuestion(itemID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, q := range s.state.AsyncQuestions {
		if q.ItemID == itemID && q.Presented {
			return true
		}
	}
	return false
}

// PendingQuestionClosures is a retired compatibility read. Closing a temporary
// interaction never sends model input or queues a notification to a Worker.
func (s *Store) PendingQuestionClosures() []api.QuestionClosure { return nil }

// A presentation may split the original title into a heading and following
// context, but it cannot rewrite, remove or reorder a single semantic byte.
// Options are the native answers themselves, never model-authored aliases.
func validateQuestionPresentation(p api.QuestionPresentation, title string, options []string) error {
	if p.Title == "" || !strings.HasPrefix(title, p.Title) || strings.TrimSpace(strings.TrimPrefix(title, p.Title)) != p.Context {
		return fmt.Errorf("presentation must preserve the exact original question: title followed by context; request a new concise question at source instead of paraphrasing")
	}
	if !slices.Equal(p.Options, options) {
		return fmt.Errorf("presentation options must exactly equal the original answers in order; aliases cannot represent user consent")
	}
	return nil
}

// Terminal display data belongs to the IM transcript, not the control ledger.
// Uncertain dispatches retain only exact original bindings/receipts, never prose.
const asyncHistoryLimit = 4096

func compactQuestion(q asyncQuestion) asyncQuestion {
	q.Title, q.Options, q.Presentation, q.TaskTitle = "", nil, nil, ""
	return q
}
func (s *Store) compactClosedQuestionCopies() bool {
	changed := false
	if s.state.AsyncReceipts == nil {
		s.state.AsyncReceipts = map[string]asyncQuestion{}
	}
	for id, q := range s.state.AsyncQuestions {
		if q.State != "unknown" && q.State != "dispatching" {
			if _, ok := s.state.AsyncReceipts[asyncKey(q)]; ok {
				delete(s.state.AsyncReceipts, asyncKey(q))
				changed = true
			}
		}
		if q.State == "" {
			continue
		}
		compact := compactQuestion(q)
		if q.State == "unknown" || q.State == "dispatching" {
			s.state.AsyncReceipts[asyncKey(q)] = compact
		}
		if q.Title != "" || len(q.Options) != 0 || q.Presentation != nil || q.TaskTitle != "" {
			s.state.AsyncQuestions[id] = compact
			changed = true
		}
	}
	for key, q := range s.state.AsyncClosed {
		if q.State == "unknown" || q.State == "dispatching" {
			s.state.AsyncReceipts[key] = compactQuestion(q)
			delete(s.state.AsyncClosed, key)
			changed = true
			continue
		}
		if asyncExpired(q) {
			delete(s.state.AsyncClosed, key)
			changed = true
			continue
		}
		if q.Title != "" || len(q.Options) != 0 || q.Presentation != nil || q.TaskTitle != "" {
			s.state.AsyncClosed[key] = compactQuestion(q)
			changed = true
		}
	}
	referenced := map[string]string{}
	for _, records := range []map[string]asyncQuestion{s.state.AsyncQuestions, s.state.AsyncClosed} {
		for _, q := range records {
			referenced[q.ItemID] = q.Fingerprint
		}
	}
	for id := range s.state.AsyncActive {
		if _, ok := referenced[id]; !ok {
			delete(s.state.AsyncActive, id)
			changed = true
		}
	}
	needed := map[string]bool{}
	for _, records := range []map[string]asyncQuestion{s.state.AsyncQuestions, s.state.AsyncClosed} {
		for _, q := range records {
			if current := s.state.AsyncActive[q.ItemID]; current != "" && current != q.Fingerprint {
				needed[q.Fingerprint] = true
			}
		}
	}
	for fp := range s.state.AsyncRetired {
		if !needed[fp] {
			delete(s.state.AsyncRetired, fp)
			changed = true
		}
	}
	return changed
}

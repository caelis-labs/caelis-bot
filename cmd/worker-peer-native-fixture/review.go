//go:build workerpeere2e

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// This scripted resident uses the same private wakeup and scoped MCP as a
// real resident. Only an exact reply in a later chat turn can send a decision.
type fixtureReview struct {
	task, id string
	original api.Approval
	reply    string
}

const (
	answerQuestion = "For Synthetic original CSV, choose Fixture A."
	allowRule      = "For Synthetic original CSV, approve the proposed echo synthetic-only execution policy rule."
)

var approvalNotice = regexp.MustCompile(`Pending Worker approval (worker-approval:[\w-]+) \(task ([\w-]+)\)`)

func (s *nativeServer) reviewInput(thread, text string) *fixtureReview {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.state.Threads[thread]
	if t.reviewTask == "" || t.reviewTask != t.LastTask {
		return nil
	}
	if pending := t.pendingReview; pending != nil {
		if text != pending.reply {
			return nil
		}
		t.pendingReview = nil // Consume the reply even if the next read or decision fails.
		return pending
	}
	if notice := approvalNotice.FindStringSubmatch(text); notice != nil && notice[2] == t.reviewTask {
		return &fixtureReview{task: notice[2], id: notice[1]}
	}
	return nil
}

func fixtureOffer(card api.Approval) (prompt, reply, choice string) {
	if card.Owner != "task" || card.TaskTitle != "Synthetic original CSV" || card.Status != "pending" ||
		card.HistoryOnly || card.Available != nil && !*card.Available || card.URL != "" {
		return "", "", ""
	}
	if len(card.Questions) == 1 && len(card.Choices) == 1 && card.Choices[0].ID == "answer" {
		q := card.Questions[0]
		if q.ID == "fixture-answer" && q.Type == "select" && !q.Secret && len(q.Options) == 2 &&
			q.Options[0].ID == "Fixture A" && q.Options[1].ID == "Fixture B" {
			return "For Synthetic original CSV, should I choose Fixture A or Fixture B?", answerQuestion, "answer"
		}
	}
	if card.Action == "echo synthetic-only" && len(card.Questions) == 0 && len(card.Sections) == 0 {
		for _, offered := range card.Choices {
			var rule any
			if offered.ID != "" && offered.Scope == "rule" && json.Unmarshal([]byte(offered.Details), &rule) == nil &&
				string(raw(rule)) == `{"acceptWithExecpolicyAmendment":{"execpolicy_amendment":["echo","synthetic-only"]}}` {
				return "For Synthetic original CSV, may I approve the proposed echo synthetic-only execution policy rule?", allowRule, offered.ID
			}
		}
	}
	return "", "", ""
}

func (s *nativeServer) reviewApproval(ctx context.Context, c *botMCP, thread, turn string, review *fixtureReview) (bool, error) {
	call := func(step string, request map[string]any) (map[string]any, error) {
		return s.callBot(ctx, c, thread, turn, step, "interactions", map[string]any{"request": request})
	}
	read := map[string]any{"type": "read", "kind": "approval", "id": review.id}
	original, err := call("read-original", read)
	if err != nil {
		return false, err
	}
	var card api.Approval
	if original["taskId"] != review.task || json.Unmarshal(raw(original["data"]), &card) != nil || card.ID != review.id {
		return false, errors.New("unexpected original approval identity")
	}
	prompt, reply, choice := fixtureOffer(card)
	if choice == "" {
		return false, errors.New("unexpected native offer for original CSV")
	}
	if review.reply == "" {
		review.original, review.reply = card, reply
		s.mu.Lock()
		s.state.Threads[thread].pendingReview = review
		s.mu.Unlock()
		s.completeTurn(thread, turn, "completed", prompt)
		return false, nil
	}
	if review.reply != reply || !reflect.DeepEqual(review.original, card) {
		return false, errors.New("original Worker approval changed before user reply")
	}
	decision := map[string]any{"type": "decide", "approval": review.id, "choice": choice}
	if choice == "answer" {
		decision["answers"] = map[string][]string{card.Questions[0].ID: {"Fixture A"}}
	}
	result, err := call("decide-original", decision)
	if err != nil && !reflect.DeepEqual(result["next"], map[string]any{"tool": "interactions", "request": read}) {
		return false, err
	}
	for attempt := 0; ; attempt++ {
		var receipt api.Approval
		if json.Unmarshal(raw(result["data"]), &receipt) != nil || receipt.ID != review.id {
			return false, errors.New("original decision receipt identity changed")
		}
		if result["ok"] == true && (receipt.Status == "sent" || receipt.Status == "resolved") {
			if receipt.Status == "resolved" && (receipt.Resolution == nil || receipt.Resolution.ChoiceID != choice) {
				return false, errors.New("unexpected recorded native decision")
			}
			break
		}
		if attempt >= 3 || result["outcome"] == "rejected" {
			return false, errors.New("original native decision unconfirmed")
		}
		select {
		case <-time.After(150 * time.Millisecond):
		case <-ctx.Done():
			return false, ctx.Err()
		}
		result, err = call(fmt.Sprintf("check-original-%d", attempt), read)
		if err != nil || result["taskId"] != review.task {
			return false, errors.New("cannot reconcile original decision")
		}
	}
	if choice == "answer" {
		s.completeTurn(thread, turn, "completed", "I sent your answer for Synthetic original CSV.")
		return false, nil
	}
	return true, nil
}

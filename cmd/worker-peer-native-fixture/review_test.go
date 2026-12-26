//go:build workerpeere2e

package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestFixtureRequiresExactOriginalTaskAndUserReply(t *testing.T) {
	thread := &nativeThread{LastTask: "task", reviewTask: "task"}
	s := &nativeServer{state: nativeState{Threads: map[string]*nativeThread{"resident": thread}}}
	for _, text := range []string{allowRule, "Pending Worker approval worker-approval:ref (task other)"} {
		if s.reviewInput("resident", text) != nil {
			t.Fatal("unsolicited or unrelated input initiated a review")
		}
	}
	review := s.reviewInput("resident", "Pending Worker approval worker-approval:ref (task task)")
	if review == nil || review.id != "worker-approval:ref" || review.task != "task" {
		t.Fatal("original notice not recognized")
	}
	review.reply, thread.pendingReview = allowRule, review
	for _, text := range []string{"Yes", answerQuestion, "Quote: " + allowRule} {
		if s.reviewInput("resident", text) != nil {
			t.Fatal("wrong scope accepted")
		}
	}
	if s.reviewInput("resident", allowRule) != review || s.reviewInput("resident", allowRule) != nil {
		t.Fatal("reply was lost or consumed twice")
	}
}

func TestFixtureGenericAcceptCannotAnswerOrApproveRule(t *testing.T) {
	s, err := openNative(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	s.state.Threads["thread"] = &nativeThread{Turns: []nativeTurn{{ID: "turn", Status: "inProgress"}}}
	for _, method := range []string{"item/tool/requestUserInput", "item/commandExecution/requestApproval"} {
		p := &pending{ID: "original", Method: method, Thread: "thread", Turn: "turn"}
		s.state.Pending[p.ID] = p
		s.answer(nativeMessage{ID: raw(p.ID), Result: raw(map[string]string{"action": "accept"})})
		if p.Action != "" || s.state.Effects["native-reply:"+p.ID] != 0 {
			t.Fatalf("generic acceptance resolved %s", method)
		}
	}
}

func TestFixtureRechecksOriginalRuleAndNeverRepeatsDecision(t *testing.T) {
	card := api.Approval{ID: "ref", Status: "pending", Owner: "task", TaskTitle: "Synthetic original CSV", Action: "echo synthetic-only",
		Choices: []api.Choice{{ID: "opaque-rule", Scope: "rule", Details: `{"acceptWithExecpolicyAmendment":{"execpolicy_amendment":["echo","synthetic-only"]}}`}}}
	for _, mode := range []string{"confirmed", "foreign-task", "changed", "wrong-choice"} {
		t.Run(mode, func(t *testing.T) {
			s := &nativeServer{}
			review := &fixtureReview{task: "task", id: card.ID, original: card, reply: allowRule}
			task, next, choice := review.task, card, card.Choices[0].ID
			if mode == "foreign-task" {
				task = "other"
			}
			if mode == "changed" {
				next.Target = "different directory"
			}
			if mode == "wrong-choice" {
				choice = "decline"
			}
			var calls, replies bytes.Buffer
			respond := func(step string, data map[string]any) {
				t.Helper()
				if err := json.NewEncoder(&replies).Encode(map[string]any{"id": "fixture-call-turn-" + step, "result": map[string]any{"structuredContent": data}}); err != nil {
					t.Fatal(err)
				}
			}
			respond("read-original", map[string]any{"ok": true, "taskId": task, "data": next})
			respond("decide-original", map[string]any{"ok": false, "outcome": "pending", "data": next,
				"next": map[string]any{"tool": "interactions", "request": map[string]string{"type": "read", "kind": "approval", "id": card.ID}}})
			next.Status, next.Resolution = "resolved", &api.ApprovalResolution{ChoiceID: choice}
			respond("check-original-0", map[string]any{"ok": true, "taskId": task, "data": next})
			c := &botMCP{encode: json.NewEncoder(&calls), output: json.NewDecoder(&replies)}
			verify, err := s.reviewApproval(t.Context(), c, "thread", "turn", review)
			if verify != (mode == "confirmed") || (err == nil) != verify {
				t.Fatal("unexpected decision", verify, err)
			}
			wantCalls, wantDecisions := 1, 0
			if mode == "confirmed" || mode == "wrong-choice" {
				wantCalls, wantDecisions = 3, 1
			}
			if bytes.Count(calls.Bytes(), []byte("\n")) != wantCalls || bytes.Count(calls.Bytes(), []byte(`"type":"decide"`)) != wantDecisions {
				t.Fatal("unexpected decision or replay", calls.String())
			}
		})
	}
}

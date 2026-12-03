package textchannel

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

func TestCardAnswerReplayAcrossProcess(t *testing.T) {
	for _, tc := range []struct {
		name              string
		feedbackSaveFails bool
	}{
		{name: "rejected projection before checkpoint"},
		{name: "returned rejection with denied checkpoint", feedbackSaveFails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			s, err := Open(root, nil)
			if err != nil {
				t.Fatal(err)
			}
			card, err := s.AsyncWorkCard(lifecycleQuestion(), "owner", "work")
			if err != nil {
				t.Fatal(err)
			}
			binding := card.QuestionCards[0].Binding
			original := card.QuestionCards[0].AnswerScope + ".original"
			if err := s.RecordOrigin(original, Origin{Channel: "desktop", Conversation: "local"}); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(s.path)
			if err != nil {
				t.Fatal(err)
			}
			completion := make(chan localstate.WriteCompletion, 1)
			s.writeAdmission = func(string, any) error {
				return &localstate.WriteError{Stage: "rename", Err: context.DeadlineExceeded, MayHavePublished: true, Completion: completion}
			}
			s.write = func(string, any) error {
				return &localstate.WriteError{Stage: "queue", Err: context.DeadlineExceeded}
			}
			s.SetAsyncWorkAnswerer(func(context.Context, Inbound, string, string, string, string) (api.Receipt, error) {
				t.Fatal("unconfirmed claim dispatched")
				return api.Receipt{}, nil
			})
			answer := func() string {
				return s.HandleDesktopQuestion(t.Context(), original, "Q1", binding, "1", api.Snapshot{})
			}
			if got := answer(); got != answerUnconfirmed {
				t.Fatalf("feedback before proof = %q", got)
			}
			denied := &localstate.WriteError{Stage: "rename", Err: os.ErrPermission}
			completion <- localstate.WriteCompletion{Err: denied}
			projected, _ := s.ProjectQuestions([]api.Item{card})
			if q := projected[0].QuestionCards[0]; q.State != "" || q.RejectedReplyID != original {
				t.Fatalf("live projection did not use the known rejection: %+v", q)
			}
			if tc.feedbackSaveFails {
				var attempted bool
				s.write = func(string, any) error {
					attempted = true
					return denied
				}
				if got := answer(); got != answerNotSubmitted || !attempted {
					t.Fatalf("feedback after refused checkpoint = %q, save attempted=%v", got, attempted)
				}
			}
			after, err := os.ReadFile(s.path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("expected the old checkpoint without the rejection")
			}

			// The restarted process sees only the existing ledger and the wire
			// request, with no way to observe the prior writer's completion.
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCardAnswerFreshProcess$", "-test.v")
			cmd.Env = append(os.Environ(), "CAELIS_CARD_ANSWER_TEST_ROOT="+root, "CAELIS_CARD_ANSWER_TEST_ORIGINAL="+original)
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("fresh process: %v\n%s", err, output)
			}
			t.Logf("live rejection %q, unchanged checkpoint; child:\n%s", original, output)
		})
	}
}

func TestCardAnswerFreshProcess(t *testing.T) {
	root := os.Getenv("CAELIS_CARD_ANSWER_TEST_ROOT")
	if root == "" {
		return
	}
	original := os.Getenv("CAELIS_CARD_ANSWER_TEST_ORIGINAL")
	s, err := Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	q := s.state.AsyncQuestions["Q1"]
	item := lifecycleQuestion()
	item.QuestionCards = []api.QuestionCard{{ShortID: "Q1", Binding: q.Fingerprint}}
	items, _ := s.ProjectQuestions([]api.Item{item})
	card := items[0].QuestionCards[0]
	if card.State != "" || card.RejectedReplyID != "" || card.AnswerScope == "" || strings.HasPrefix(original, card.AnswerScope+".") {
		t.Fatalf("new process card = %+v", card)
	}
	var calls []string
	runtime := func(_ context.Context, in Inbound, _, _, _, _ string) (api.Receipt, error) {
		calls = append(calls, in.ID)
		return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
	}
	s.SetAsyncWorkAnswerer(runtime)
	answer := func(id string) string {
		return s.HandleDesktopQuestion(t.Context(), id, card.ShortID, card.Binding, "1", api.Snapshot{})
	}
	if replay := answer(original); replay != answerScopeExpired || len(calls) != 0 {
		t.Fatalf("cold replay = %q, native=%v", replay, calls)
	}
	if legacy := answer("legacy-unscoped"); legacy != answerScopeExpired || len(calls) != 0 {
		t.Fatalf("unscoped replay = %q, native=%v", legacy, calls)
	}
	retry := card.AnswerScope + ".user-retry"
	if fresh := answer(retry); !strings.Contains(fresh, "回答已提交") {
		t.Fatalf("explicit retry = %q", fresh)
	}
	s, err = Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.SetAsyncWorkAnswerer(runtime)
	if replay := answer(retry); !strings.Contains(replay, "回答已提交") {
		t.Fatalf("accepted receipt replay = %q", replay)
	}
	if fresh := answer(s.answerScope + ".after-accepted"); !strings.Contains(fresh, "回答已提交") || !slices.Equal(calls, []string{retry}) {
		t.Fatalf("accepted claim did not fence fresh input: %q, native=%v", fresh, calls)
	}
	t.Logf("cold replay refused, accepted receipt replayed, native=%v", calls)
}

package textchannel

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

func TestAnswerFeedbackUsesCompletedClaimWrite(t *testing.T) {
	rejected := &localstate.WriteError{Stage: "rename", Err: os.ErrPermission}
	unconfirmed := &localstate.WriteError{Stage: "rename", Err: os.ErrInvalid, MayHavePublished: true}
	for _, test := range []struct {
		name                string
		outcome             error
		holdThroughFeedback bool
		duplicateFirst      bool
		wantState           string
	}{
		{name: "rejection while feedback is queued", outcome: rejected},
		{name: "rejection after feedback deadline", outcome: rejected, holdThroughFeedback: true},
		{name: "rejection while same ID feedback is queued", outcome: rejected, duplicateFirst: true},
		{name: "late replacement", wantState: "unknown"},
		{name: "unconfirmed replacement", outcome: unconfirmed, wantState: "unknown"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			synctest.Test(t, func(t *testing.T) {
				s, err := Open(root, nil)
				if err != nil {
					t.Fatal(err)
				}
				item := lifecycleQuestion()
				card, err := s.AsyncWorkCard(item, "owner", "work")
				if err != nil {
					t.Fatal(err)
				}
				binding := card.QuestionCards[0].Binding
				origin := Origin{Channel: "desktop", Conversation: "local"}
				original := s.answerScope + ".original-input"
				if err := s.RecordOrigin(original, origin); err != nil {
					t.Fatal(err)
				}
				var sibling api.Item
				otherRoute := Inbound{Channel: "telegram", Conversation: "sibling", ID: original, Text: "/answer Q2 1"}
				if test.duplicateFirst {
					siblingItem := lifecycleQuestion()
					siblingItem.ID = "sibling"
					sibling, err = s.AsyncWorkCard(siblingItem, "owner", "other-work")
					if err != nil {
						t.Fatal(err)
					}
					s.SetAsyncWorkAnswerer(func(context.Context, Inbound, string, string, string, string) (api.Receipt, error) {
						return api.Receipt{Outcome: "unknown"}, nil
					})
					if got := s.Handle(t.Context(), otherRoute, api.Snapshot{}); got != answerUnconfirmed {
						t.Fatalf("sibling feedback = %q", got)
					}
				}
				calls := make(chan string, 8)
				answer := func(_ context.Context, in Inbound, work, owner, itemID, _ string) (api.Receipt, error) {
					calls <- in.ID
					return api.Receipt{ID: WorkerAnswerRequestID(in, work, itemID), Outcome: "accepted"}, nil
				}
				s.SetAsyncWorkAnswerer(answer)

				entered, release, queued := make(chan struct{}), make(chan struct{}), make(chan struct{})
				writerDone := make(chan error, 1)
				completion := make(chan localstate.WriteCompletion, 1)
				s.writeAdmission = func(path string, value any) error {
					go func() {
						// Model the original writer reporting its result while it
						// still owns the gate on this ledger path.
						writerDone <- localstate.Write(path, localstate.PrepareWrite(func() (any, error) {
							close(entered)
							<-release
							completion <- localstate.WriteCompletion{Err: test.outcome}
							return value, test.outcome
						}))
					}()
					<-entered
					return &localstate.WriteError{Stage: "rename", Err: context.DeadlineExceeded, MayHavePublished: true, Completion: completion}
				}
				firstWrite := sync.OnceFunc(func() { close(queued) })
				s.write = func(path string, value any) error {
					firstWrite()
					return localstate.Write(path, value)
				}
				observed, releaseObserver := make(chan struct{}), make(chan struct{})
				duplicate := make(chan string, 1)
				if test.duplicateFirst {
					observe := sync.OnceFunc(func() {
						close(observed)
						<-releaseObserver
					})
					s.SetAsyncUpdateObserver(func(api.Item) { observe() })
				}
				feedback := make(chan string, 1)
				go func() {
					feedback <- s.HandleDesktopQuestion(t.Context(), original, "Q1", binding, "1", api.Snapshot{})
				}()
				if test.duplicateFirst {
					<-observed
					go func() {
						duplicate <- s.HandleDesktopQuestion(t.Context(), original, "Q1", binding, "1", api.Snapshot{})
					}()
				}
				<-queued
				synctest.Wait()
				var got string
				var revision uint64
				if test.holdThroughFeedback {
					got = <-feedback
					revision = s.Revision()
				}
				close(release)
				if test.duplicateFirst {
					replayed := <-duplicate
					close(releaseObserver)
					if replayed != answerNotSubmitted {
						t.Errorf("same-ID feedback = %q, want %q", replayed, answerNotSubmitted)
					}
				}
				if !test.holdThroughFeedback {
					got = <-feedback
				}
				if err := <-writerDone; test.outcome == nil && err != nil {
					t.Fatal(err)
				}
				wantFeedback := answerUnconfirmed
				if test.wantState == "" && !test.holdThroughFeedback {
					wantFeedback = answerNotSubmitted
				}
				if got != wantFeedback || len(calls) != 0 {
					t.Fatalf("feedback=%q, want %q, native calls=%d", got, wantFeedback, len(calls))
				}
				if test.holdThroughFeedback {
					if s.Revision() <= revision || len(s.AsyncAnswerReceipts()) != 0 {
						t.Fatal("the running Store did not clear the provisional receipt")
					}
					projected, _ := s.ProjectQuestions([]api.Item{card})
					if current := projected[0].QuestionCards[0]; current.State != "" || current.RejectedReplyID != original {
						t.Fatalf("late rejection did not unlock the original UI request: %+v", current)
					}
					if err := s.ReconcileAsync(api.Snapshot{}, nil); err != nil {
						t.Fatal(err)
					}
				}
				reopened, err := Open(root, nil)
				if err != nil {
					t.Fatal(err)
				}
				q := reopened.state.AsyncQuestions["Q1"]
				if q.State != test.wantState || q.Fingerprint != binding {
					t.Fatalf("reopen state=%q, want %q, binding=%q", q.State, test.wantState, q.Fingerprint)
				}
				if test.wantState == "unknown" {
					op := WorkerAnswerRequestID(Inbound{Channel: origin.Channel, Conversation: origin.Conversation, ID: original}, "work", item.ID)
					want := []AsyncAnswerReceipt{{WorkID: "work", OperationID: op}}
					if q.ReplyID != original || !slices.Equal(reopened.AsyncAnswerReceipts(), want) {
						t.Fatal("reopen lost the original receipt")
					}
				} else {
					if q.RejectedReplyID != original {
						t.Fatalf("reopen rejected reply ID = %q, want %q", q.RejectedReplyID, original)
					}
					if got := reopened.HandleDesktopQuestion(t.Context(), original, "Q1", binding, "1", api.Snapshot{}); got != answerNotSubmitted {
						t.Fatalf("original feedback after reopen = %q", got)
					}
					if len(calls) != 0 {
						t.Fatal("original request reached Runtime after reopen")
					}
				}
				if test.duplicateFirst {
					projected, _ := reopened.ProjectQuestions([]api.Item{sibling})
					if q := projected[0].QuestionCards[0]; q.State != "unknown" || q.RejectedReplyID != "" {
						t.Fatalf("another route's uncertain question was released: %+v", q)
					}
					op := WorkerAnswerRequestID(otherRoute, "other-work", sibling.ID)
					want := []AsyncAnswerReceipt{{WorkID: "other-work", OperationID: op}}
					if !slices.Equal(reopened.AsyncAnswerReceipts(), want) || reopened.Handle(t.Context(), otherRoute, api.Snapshot{}) != answerUnconfirmed {
						t.Fatal("another route's receipt with the same message ID changed")
					}
				}
				reopened.SetAsyncWorkAnswerer(answer)
				var retries sync.WaitGroup
				for _, id := range []string{"retry", "retry", "competitor"} {
					retries.Go(func() {
						reopened.HandleDesktopQuestion(t.Context(), reopened.answerScope+"."+id, "Q1", binding, "2", api.Snapshot{})
					})
				}
				retries.Wait()
				if test.wantState == "unknown" {
					if len(calls) != 0 {
						t.Fatal("an uncertain original reached Runtime again")
					}
				} else if len(calls) != 1 || !slices.Contains([]string{reopened.answerScope + ".retry", reopened.answerScope + ".competitor"}, <-calls) {
					t.Fatal("exactly one fresh retry should reach Runtime")
				}
				reopened, err = Open(root, nil)
				if err != nil {
					t.Fatal(err)
				}
				reopened.SetAsyncWorkAnswerer(answer)
				reopened.HandleDesktopQuestion(t.Context(), reopened.answerScope+".after-second-reopen", "Q1", binding, "2", api.Snapshot{})
				if len(calls) != 0 {
					t.Fatal("an already fenced answer reached Runtime after another reopen")
				}
			})
		})
	}
}

func TestUnconfirmedAnswerClaimReplacementRetainsOriginalFence(t *testing.T) {
	root := t.TempDir()
	s, err := Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	item := lifecycleQuestion()
	card, err := s.AsyncWorkCard(item, "owner", "work")
	if err != nil {
		t.Fatal(err)
	}
	binding := card.QuestionCards[0].Binding
	origin := Origin{Channel: "desktop", Conversation: "local"}
	original := s.answerScope + ".original-input"
	competing := s.answerScope + ".competing-input"
	for _, id := range []string{original, competing} {
		if err := s.RecordOrigin(id, origin); err != nil {
			t.Fatal(err)
		}
	}
	s.writeAdmission = func(path string, value any) error {
		if err := localstate.WriteConfirmed(path, value); err != nil {
			t.Fatal(err)
		}
		return &localstate.WriteError{Stage: "rename", Err: context.DeadlineExceeded, MayHavePublished: true}
	}
	s.write = func(string, any) error {
		return &localstate.WriteError{Stage: "queue", Err: context.DeadlineExceeded}
	}
	answer := func(context.Context, Inbound, string, string, string, string) (api.Receipt, error) {
		t.Fatal("unconfirmed claim reached the Runtime")
		return api.Receipt{}, nil
	}
	snapshot := api.Snapshot{}
	s.SetAsyncWorkAnswerer(answer)
	if feedback := s.HandleDesktopQuestion(t.Context(), original, "Q1", binding, "1", snapshot); !strings.Contains(feedback, "待核对") {
		t.Fatal("unconfirmed replacement advertised a retry", feedback)
	}
	operation := WorkerAnswerRequestID(Inbound{Channel: origin.Channel, Conversation: origin.Conversation, ID: original}, "work", item.ID)
	want := []AsyncAnswerReceipt{{WorkID: "work", OperationID: operation}}
	if !slices.Equal(s.AsyncAnswerReceipts(), want) {
		t.Fatal("live Store lost the original operation")
	}
	s.HandleDesktopQuestion(t.Context(), competing, "Q1", binding, "2", snapshot)
	s, err = Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	q := s.state.AsyncQuestions["Q1"]
	if q.State != "unknown" || q.ReplyID != original || q.Fingerprint != binding || !slices.Equal(s.AsyncAnswerReceipts(), want) {
		t.Fatal("reopen lost the original uncertainty", q.State, q.ReplyID)
	}
	s.SetAsyncWorkAnswerer(answer)
	for _, id := range []string{original, s.answerScope + ".competing-input"} {
		if feedback := s.HandleDesktopQuestion(t.Context(), id, "Q1", binding, "2", snapshot); !strings.Contains(feedback, "待核对") {
			t.Fatal("unconfirmed replacement lost its fence", feedback)
		}
	}
}

func TestAnswerSaveFailureRetainsOriginalReceiptAcrossRestart(t *testing.T) {
	for _, worker := range []bool{false, true} {
		for _, outcome := range []string{"accepted", "rejected"} {
			name := outcome + "/resident"
			if worker {
				name = outcome + "/worker"
			}
			t.Run(name, func(t *testing.T) {
				root := t.TempDir()
				s, err := Open(root, nil)
				if err != nil {
					t.Fatal(err)
				}
				item := lifecycleQuestion()
				var card api.Item
				if worker {
					card, err = s.AsyncWorkCard(item, "owner", "work")
				} else {
					card, err = s.AsyncCard(item, "owner")
				}
				if err != nil {
					t.Fatal(err)
				}
				calls := 0
				// The original dispatch claim remains writable. Only the post-answer save
				// fails, using a real invalid replacement target rather than a fake result.
				blocked := filepath.Join(t.TempDir(), "file")
				if err := os.WriteFile(blocked, []byte("block parent directory"), 0600); err != nil {
					t.Fatal(err)
				}
				answer := func(in Inbound) (api.Receipt, error) {
					calls++
					s.mu.Lock()
					s.path = filepath.Join(blocked, "ledger")
					s.mu.Unlock()
					return api.Receipt{ID: in.ID, Outcome: outcome}, nil
				}
				s.SetAsyncAnswerer(func(_ context.Context, in Inbound, _ string) (api.Receipt, error) { return answer(in) })
				s.SetAsyncWorkAnswerer(func(_ context.Context, in Inbound, work, owner, id, _ string) (api.Receipt, error) {
					if work != "work" || owner != "owner" || id != item.ID {
						t.Fatal("changed native target")
					}
					return answer(in)
				})
				snapshot := api.Snapshot{RuntimeOwner: "owner", Connection: "ready"}
				_ = s.HandleDesktopQuestion(t.Context(), s.answerScope+".original-input", "Q1", card.QuestionCards[0].Binding, "1", snapshot)
				original := s.state.AsyncQuestions["Q1"]
				failure := localstate.DescribeFailure(s.lastSaveError)
				if calls != 1 || original.State != "unknown" || original.ReplyID != s.answerScope+".original-input" || original.CallID != item.AsyncCallID || s.lastSaveError == nil {
					t.Fatalf("lost uncertain original: calls=%d state=%s save=%+v", calls, original.State, failure)
				}
				if worker && original.OperationID == "" {
					t.Fatal("missing original Worker operation")
				}
				s, err = Open(root, nil)
				if err != nil {
					t.Fatal(err)
				}
				restored := s.state.AsyncQuestions["Q1"]
				if restored.State != "unknown" || restored.ReplyID != original.ReplyID || restored.OperationID != original.OperationID || restored.Fingerprint != original.Fingerprint || restored.Owner != original.Owner || restored.CallID != original.CallID {
					t.Fatal("restart lost original uncertain identity")
				}
				s.SetAsyncAnswerer(func(context.Context, Inbound, string) (api.Receipt, error) {
					t.Fatal("replayed resident answer")
					return api.Receipt{}, nil
				})
				s.SetAsyncWorkAnswerer(func(context.Context, Inbound, string, string, string, string) (api.Receipt, error) {
					t.Fatal("replayed Worker answer")
					return api.Receipt{}, nil
				})
				_ = s.HandleDesktopQuestion(t.Context(), s.answerScope+".competing-input", "Q1", card.QuestionCards[0].Binding, "2", snapshot)
				if worker {
					err = s.SettleAsyncOperation("work", "unrelated-operation", outcome)
				} else {
					snapshot.LastReceipt = api.Receipt{ID: "unrelated-input", Outcome: outcome}
					err = s.ReconcileAsync(snapshot, nil)
				}
				if err != nil || s.state.AsyncQuestions["Q1"].State != "unknown" {
					t.Fatal("unrelated receipt settled uncertainty", err)
				}
				if worker {
					err = s.SettleAsyncOperation("work", original.OperationID, outcome)
				} else {
					snapshot.LastReceipt.ID = original.ReplyID
					err = s.ReconcileAsync(snapshot, nil)
				}
				if err != nil {
					t.Fatal(err)
				}
				s, err = Open(filepath.Dir(s.path), nil)
				if err != nil {
					t.Fatal(err)
				}
				want := ""
				if outcome == "accepted" {
					want = "answered"
				}
				if s.state.AsyncQuestions["Q1"].State != want || len(s.state.AsyncReceipts) != 0 || calls != 1 {
					t.Fatal("original receipt did not durably settle once")
				}
			})
		}
	}
}

func TestWorkerFinishExcludesAnswerClaimUntilWriteSettles(t *testing.T) {
	s, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	item := lifecycleQuestion()
	if _, err := s.AsyncWorkCard(item, "owner", "work"); err != nil {
		t.Fatal(err)
	}
	s.SetAsyncWorkAnswerer(func(context.Context, Inbound, string, string, string, string) (api.Receipt, error) {
		t.Error("uncommitted answer reached the Worker")
		return api.Receipt{Outcome: "unknown"}, nil
	})
	entered, release := make(chan struct{}), make(chan struct{})
	completion := make(chan localstate.WriteCompletion, 1)
	s.writeAdmission = func(string, any) error {
		close(entered)
		<-release
		return &localstate.WriteError{Stage: "rename", Err: context.DeadlineExceeded, MayHavePublished: true, Completion: completion}
	}
	done := make(chan string, 1)
	in := Inbound{Channel: "telegram", Conversation: "fixture", ID: "first", Text: "/answer Q1 1"}
	go func() { done <- s.Handle(t.Context(), in, api.Snapshot{}) }()
	<-entered
	if s.ReserveWorkerFinish("work") != nil {
		t.Error("claim write allowed finish")
	}
	close(release)
	if <-done != answerUnconfirmed || s.ReserveWorkerFinish("work") != nil {
		t.Fatal("late replacement outcome was treated as settled")
	}
	if releaseOther := s.ReserveWorkerFinish("other"); releaseOther == nil {
		t.Fatal("different task blocked")
	} else {
		releaseOther()
	}
	completion <- localstate.WriteCompletion{Err: &localstate.WriteError{Stage: "rename", Err: os.ErrPermission}}
	finish := s.ReserveWorkerFinish("work")
	if finish == nil {
		t.Fatal("proved rejection still blocked finish")
	}
	in.ID = "second"
	s.Handle(t.Context(), in, api.Snapshot{})
	finish()
	if q := s.AsyncButtonQuestions(item.ID)[0]; q.State != "" || q.Reason != "" || len(s.AsyncAnswerReceipts()) != 0 {
		t.Fatal("reservation changed answer or lost rejection")
	}
	if retry := s.ReserveWorkerFinish("work"); retry == nil {
		t.Fatal("finish reservation not released")
	} else {
		retry()
	}
}

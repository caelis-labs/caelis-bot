package backend

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestDesktopControlCommandBypassesOrdinarySubmitGate(t *testing.T) {
	s := NewService(snapshotEngine{}, nil, nil, nil, nil)
	if err := s.ConfigureDraft(filepath.Join(t.TempDir(), "draft.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveDraft(api.Draft{Text: "/answer Q1 2"}); err != nil {
		t.Fatal(err)
	}
	before := s.Draft().Revision
	s.restarting = true
	called := 0
	s.SetCommandHandler(func(_ context.Context, in api.Submission) (api.Receipt, bool, error) {
		if in.Text != "/answer Q1 2" {
			return api.Receipt{}, false, nil
		}
		called++
		if in.ID != "desktop-command" || in.Text != "/answer Q1 2" {
			t.Fatalf("command changed: %+v", in)
		}
		return api.Receipt{ID: in.ID, Outcome: "accepted", Message: "决定已提交"}, true, nil
	})
	receipt, err := s.Submit(t.Context(), api.Submission{ID: "desktop-command", Text: "/answer Q1 2"})
	if err != nil || receipt.Outcome != "accepted" || called != 1 {
		t.Fatalf("command blocked by ordinary submission gate: %+v %v", receipt, err)
	}
	if draft := s.Draft(); draft.Text != "" || draft.Revision <= before || draft.Notice != "" {
		t.Fatalf("accepted command left desktop draft unsettled: %+v", draft)
	}
	receipt, err = s.Submit(t.Context(), api.Submission{ID: "ordinary-input", Text: "hello"})
	if err != nil || receipt.ID != "ordinary-input" || receipt.Outcome != "rejected" {
		t.Fatalf("ordinary input did not retain its refusal from the restart gate: %+v %v", receipt, err)
	}
}

func TestDesktopQuestionActionUsesControlWithoutTouchingDraft(t *testing.T) {
	s := NewService(snapshotEngine{}, nil, nil, nil, nil)
	if err := s.ConfigureDraft(filepath.Join(t.TempDir(), "draft.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveDraft(api.Draft{Text: "unsent ordinary message"}); err != nil {
		t.Fatal(err)
	}
	s.restarting = true
	calls := 0
	s.SetQuestionAnswerer(func(_ context.Context, shortID, binding, answer, requestID string) string {
		calls++
		if shortID != "Q7" || binding != "original-generation" || answer != "2" || requestID != "desktop-q7" {
			t.Fatalf("changed answer identity: %s %s %s %s", shortID, binding, answer, requestID)
		}
		return "回答已提交，等待后续回复。"
	})
	if got := s.AnswerQuestion(t.Context(), "Q7", "original-generation", "2", "desktop-q7"); got != "回答已提交，等待后续回复。" || calls != 1 {
		t.Fatalf("%q, calls=%d", got, calls)
	}
	if got := s.Draft().Text; got != "unsent ordinary message" {
		t.Fatalf("question action consumed the unsent draft: %q", got)
	}
}

func TestQuotedExplicitControlCommandUsesOnlyCurrentBody(t *testing.T) {
	s := NewService(snapshotEngine{}, nil, nil, nil, nil)
	if err := s.ConfigureDraft(filepath.Join(t.TempDir(), "draft.json")); err != nil {
		t.Fatal(err)
	}
	quote := &api.QuotedMessage{Role: "assistant", Text: "/approve A1 2"}
	if _, err := s.SaveDraft(api.Draft{Text: "/answer Q1 2", Quoted: quote}); err != nil {
		t.Fatal(err)
	}
	s.restarting = true
	called := 0
	s.SetCommandHandler(func(_ context.Context, in api.Submission) (api.Receipt, bool, error) {
		called++
		if in.Text != "/answer Q1 2" || in.Quoted == nil || in.Quoted.Text != quote.Text {
			t.Fatalf("command lost current body or quote: %+v", in)
		}
		return api.Receipt{ID: in.ID, Outcome: "accepted"}, true, nil
	})
	receipt, err := s.Submit(t.Context(), api.Submission{ID: "quoted-command", Text: "/answer Q1 2", Quoted: quote})
	if err != nil || receipt.Outcome != "accepted" || called != 1 || s.Draft().Quoted != nil {
		t.Fatalf("explicit command did not settle: %+v %v %d", receipt, err, called)
	}
}

package telegram

import (
	"errors"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestReviewStaleSetupConfirmation(t *testing.T) {
	b, fixture := testBridge(t, Host{})
	stageCandidate := func(id int, nativeID int64, name string) Status {
		t.Helper()
		status, err := b.Connect(t.Context(), "", false)
		if err != nil {
			t.Fatal(err)
		}
		link, err := url.Parse(status.PairURL)
		if err != nil || link.Query().Get("start") == "" {
			t.Fatal("fixture link missing payload")
		}
		update := message(id, nativeID, nativeID, "/start "+link.Query().Get("start"))
		update.Message.From.FirstName = name
		b.input(t.Context(), fixture, update)
		return b.Status()
	}
	shown := stageCandidate(1, 20, "Fixture Owner")
	current := stageCandidate(2, 30, "Fixture Owner")
	if shown.Candidate != current.Candidate || shown.ConfirmationID == "" || current.ConfirmationID == "" || shown.ConfirmationID == current.ConfirmationID {
		t.Fatal("display-identical candidates must have distinct confirmation identities")
	}
	for _, stale := range []string{"", shown.ConfirmationID, shown.Candidate} {
		result, err := b.Confirm(stale)
		var rejection *api.ActionRejectedError
		if !errors.As(err, &rejection) || rejection.Code != "channel_pairing_changed" || result.Paired || result.ConfirmationID != current.ConfirmationID {
			t.Fatal("stale or missing confirmation changed the current candidate or pairing")
		}
	}
	fresh := b.Status()
	if result, err := b.Confirm(fresh.ConfirmationID); err != nil || !result.Paired || result.ConfirmationID != "" {
		t.Fatal("fresh explicitly confirmed candidate did not pair")
	}
	reopened, err := Open(filepath.Dir(b.path), Host{})
	if err != nil || reopened.state.ChatID != 30 || reopened.state.UserID != 30 {
		t.Fatal("fresh confirmation persisted the wrong native candidate")
	}
}

package weixin

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/secretstore"
)

func TestReviewStaleSetupConfirmation(t *testing.T) {
	root := t.TempDir()
	b, err := Open(root, Host{Snapshot: func() api.Snapshot { return api.Snapshot{} }})
	if err != nil {
		t.Fatal(err)
	}
	saves := 0
	b.secrets = secretstore.Functions{
		SaveFunc: func(string, string) error { saves++; return nil },
		LoadFunc: func(string) (string, error) { return "", secretstore.ErrUnavailable },
	}
	stageCandidate := func(owner string) Status {
		t.Helper()
		fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"status":"confirmed","ilink_bot_id":"fixture-bot","ilink_user_id":%q,"bot_token":"synthetic","baseurl":"https://ilinkai.weixin.qq.com"}`, owner)
		}))
		defer fake.Close()
		b.pairGeneration++
		b.candidate = nil
		b.expires = time.Now().Add(time.Minute)
		b.pollPair(t.Context(), &protocol{client: fake.Client(), base: fake.URL}, "fake-qr", nil, b.pairGeneration)
		status := b.Status()
		if status.Phase != "confirm" || status.Paired {
			t.Fatalf("candidate did not wait for desktop: %#v", status)
		}
		return status
	}
	shown := stageCandidate("same-alfa@im.wechat")
	current := stageCandidate("same-brav@im.wechat")
	if shown.Owner != current.Owner || shown.ConfirmationID == "" || current.ConfirmationID == "" || shown.ConfirmationID == current.ConfirmationID {
		t.Fatal("masked display-identical candidates must have distinct confirmation identities")
	}
	// A fresh QR for the same native account also requires a fresh confirmation.
	renewed := stageCandidate("same-brav@im.wechat")
	if renewed.ConfirmationID == current.ConfirmationID {
		t.Fatal("confirmation identity survived a fresh QR generation")
	}
	for _, stale := range []string{"", shown.ConfirmationID, current.ConfirmationID, current.Owner} {
		result, err := b.Confirm(stale)
		var rejection *api.ActionRejectedError
		if !errors.As(err, &rejection) || rejection.Code != "channel_pairing_changed" || result.Paired || saves != 0 || result.ConfirmationID != renewed.ConfirmationID {
			t.Fatal("stale or missing confirmation changed the candidate, credentials, or pairing")
		}
	}
	b.expires = time.Now().Add(-time.Minute)
	if expired := b.Status(); expired.Phase != "expired" || expired.ConfirmationID != "" {
		t.Fatal("expired QR still exposes confirmation")
	}
	if _, err := b.Confirm(renewed.ConfirmationID); err == nil || saves != 0 {
		t.Fatal("expired QR wrote credentials")
	}
	stageCandidate("same-brav@im.wechat")
	if result, err := b.Confirm(b.Status().ConfirmationID); err != nil || !result.Paired || result.ConfirmationID != "" || saves != 1 {
		t.Fatal("fresh explicitly confirmed candidate did not pair")
	}
	reopened, err := Open(root, Host{})
	if err != nil || reopened.state.OwnerID != "same-brav@im.wechat" || reopened.state.BotID != "fixture-bot" {
		t.Fatal("fresh confirmation persisted the wrong native candidate")
	}
}

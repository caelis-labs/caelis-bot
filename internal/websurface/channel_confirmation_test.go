package websurface

import (
	"errors"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestChannelConfirmationRequiresDisplayedIdentity(t *testing.T) {
	s := testServer(t)
	c := pairClient(t, s)
	d := s.services.Surface

	telegramStatus, telegramErr := d.ConfirmTelegram("fixture-old-telegram")
	weixinStatus, weixinErr := d.ConfirmWeixinPairing("fixture-old-weixin")
	for _, err := range []error{telegramErr, weixinErr} {
		var rejection *api.ActionRejectedError
		if !errors.As(err, &rejection) || rejection.Code != "channel_pairing_changed" {
			t.Fatal("native bridge did not forward the explicit confirmation")
		}
	}
	if telegramStatus.Paired || weixinStatus.Paired {
		t.Fatal("native bridge paired an unobserved account")
	}

	for _, channel := range []string{"telegram", "weixin"} {
		path := "/api/v1/channels/confirm-" + channel
		if channel == "weixin" {
			path += "-pairing"
		}
		body := map[string]any{"id": "fixture-confirm-" + channel, "args": []string{"fixture-old-" + channel}}
		rejectedResponse(t, c.request(path, body), "channel_pairing_changed")
		receipt := operationResponse(t, s, c, body["id"].(string))
		if receipt["detail"] != "channel_pairing_changed" || receipt["state"] != "complete" {
			t.Fatal("Web lost the original refusal")
		}

		// An old renderer's argument-free request must fail closed.
		body = map[string]any{"id": "fixture-legacy-confirm-" + channel, "args": []string{}}
		if response := c.request(path, body); response.Code != 409 {
			t.Fatal("Web allowed confirmation without the displayed identity")
		}
	}
}

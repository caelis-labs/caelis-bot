package telegram

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tg "github.com/mymmrac/telego"
)

// Synthetic direct and durable-ingress coverage of the unauthenticated reply boundary.
func TestUnpairedStartHonors429Cooldown(t *testing.T) {
	for _, text := range []string{"/start", "/start SYNTHETIC_review"} {
		t.Run(text, func(t *testing.T) {
			b, f := testBridge(t, Host{})
			b.state.Enabled, b.state.Bot = true, "fixture_caelis_bot"
			b.nonce, b.expires = "SYNTHETIC_review", time.Now().Add(time.Minute)
			f.sendErr = &transportError{issue: "rate_limited", code: 429, retry: 30}
			for i := 1; i <= 12; i++ {
				if !b.input(t.Context(), f, message(i, 10, 20, text)) {
					t.Fatal("update was not consumed")
				}
			}
			if f.sends != 1 {
				t.Fatalf("ordinary unauthenticated /start attempted %d sends despite the first send returning HTTP 429 retry_after=30; expected cooldown", f.sends)
			}
			if text != "/start" && (b.Status().Candidate == "" || b.Status().Paired) {
				t.Fatal("acknowledgement failure changed candidate authorization")
			}
		})
	}
}

func TestPairingFeedbackBudgetsBoundBurstsAndRecover(t *testing.T) {
	var p pairingFeedbackBudget
	now := time.Now()
	if !p.allow(10, now) {
		t.Fatal("first hint refused")
	}
	for i := range 1000 {
		if p.allow(int64(i+1), now) {
			t.Fatal("aggregate burst budget bypassed")
		}
	}
	if p.allow(10, now.Add(pairingFeedbackChatInterval-time.Nanosecond)) {
		t.Fatal("same chat bypassed cooldown")
	}
	if !p.allow(11, now.Add(pairingFeedbackInterval)) || !p.allow(10, now.Add(pairingFeedbackChatInterval)) {
		t.Fatal("aggregate or per-chat budget did not recover")
	}
	// Saturate with live slots without using an unbounded map or evicting a
	// stranger's cooldown. Slot expiry alone makes capacity available again.
	p = pairingFeedbackBudget{}
	for i := range p.chats {
		p.chats[i].id, p.chats[i].until = int64(i+1), now.Add(time.Minute)
	}
	if p.allow(99, now) || p.allow(1, now) || !p.allow(99, now.Add(time.Minute)) {
		t.Fatal("full table evicted a live slot or failed to recover")
	}
}

func TestStartBurstsConsumeUpdatesWithoutReplayingHints(t *testing.T) {
	b, f := testBridge(t, Host{})
	for i := range 1000 {
		if !b.input(t.Context(), f, message(i+1, int64(i+10), int64(i+20), "/start SYNTHETIC_wrong")) {
			t.Fatal("suppressed update retained for retry")
		}
	}
	if f.sends != 1 || len(b.state.Inputs) != 0 || len(b.state.Messages) != 0 || b.candidate != nil {
		t.Fatal("untrusted burst sent repeatedly, persisted output state or bound a candidate")
	}
	if strings.Contains(f.texts[0], "SYNTHETIC_") {
		t.Fatal("guidance disclosed a pairing payload")
	}
}

func TestPairingFeedbackSharesOutputCooldownAndRecoversWithoutReplay(t *testing.T) {
	for _, source := range []string{"pairing", "normal-output"} {
		t.Run(source, func(t *testing.T) {
			b, f := testBridge(t, Host{})
			f.sendErr = &transportError{issue: "rate_limited", code: 429, retry: 30}
			if source == "pairing" {
				b.input(t.Context(), f, message(1, 10, 20, "/start"))
			} else {
				b.sendText(t.Context(), f, "normal", 10, "ordinary output", nil)
			}
			b.mu.Lock()
			until := b.retryUntil
			b.mu.Unlock()
			if time.Until(until) < 29*time.Second {
				t.Fatal("server retry_after was not retained")
			}
			b.input(t.Context(), f, message(2, 99, 88, "/start"))
			b.sendText(t.Context(), f, "later", 10, "later output", nil)
			if f.sends != 1 {
				t.Fatal("pairing and ordinary output did not share cooldown")
			}
			b.mu.Lock()
			// A concurrent shorter rejection must not shorten server cooldown.
			b.outputRateLimitedLocked(&transportError{code: 429, retry: 1})
			if b.retryUntil.Before(until) {
				t.Fatal("shorter rejection shortened cooldown")
			}
			b.retryUntil = time.Now().Add(-time.Second)
			// Advance the aggregate admission clock as well, as it expires
			// before the 30-second server cooldown in production.
			b.pairingFeedback.next = time.Now().Add(-time.Second)
			b.mu.Unlock()
			f.sendErr = nil
			// Only a new update produces a new hint; suppressed updates never
			// enter an outbox to be replayed when the cooldown expires.
			b.input(t.Context(), f, message(3, 99, 88, "/start"))
			if f.sends != 2 {
				t.Fatal("fresh update could not send after cooldown")
			}
		})
	}
}

func TestValidPairCandidateSurvivesFeedbackThrottle(t *testing.T) {
	for _, throttle := range []string{"per-chat", "aggregate", "server"} {
		t.Run(throttle, func(t *testing.T) {
			b, f := testBridge(t, Host{})
			b.state.Enabled, b.state.Bot = true, "fixture_caelis_bot"
			b.nonce, b.expires = "SYNTHETIC_current", time.Now().Add(time.Minute)
			switch throttle {
			case "per-chat":
				b.input(t.Context(), f, message(1, 10, 20, "/start"))
				b.pairingFeedback.next = time.Time{}
			case "aggregate":
				b.input(t.Context(), f, message(1, 99, 88, "/start"))
			case "server":
				b.retryUntil = time.Now().Add(time.Minute)
			}
			before := f.sends
			b.input(t.Context(), f, message(2, 10, 20, "/start "+b.nonce))
			if f.sends != before || b.Status().Candidate == "" || b.Status().Paired {
				t.Fatal("throttled feedback prevented candidate binding or auto-authorized it")
			}
			b.input(t.Context(), f, message(3, 99, 88, "/start "+b.nonce))
			if b.candidate.From.ID != 20 {
				t.Fatal("throttle allowed another account to replace candidate")
			}
			if s, err := b.Confirm(b.Status().ConfirmationID); err != nil || !s.Paired || s.PairURL != "" {
				t.Fatal("throttled candidate could not be explicitly confirmed")
			}
		})
	}
}

type slowPairingFeedbackClient struct {
	*fakeClient
	started chan struct{}
	result  chan error
}

func (f slowPairingFeedbackClient) Send(ctx context.Context, chat int64, body outgoingText, keys *tg.InlineKeyboardMarkup) (int, error) {
	_, _ = f.fakeClient.Send(ctx, chat, body, keys)
	select {
	case f.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	select {
	case f.result <- ctx.Err():
	default:
	}
	return 0, ctx.Err()
}

func pollPairingBurst(t *testing.T, b *Bridge, f *fakeClient) {
	t.Helper()
	if _, err := b.Connect(t.Context(), "", false); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	nonce := b.nonce
	b.mu.Unlock()
	updates := make([]tg.Update, 12, 13)
	for i := range updates {
		updates[i] = message(i+1, int64(i+100), int64(i+200), "/start")
	}
	updates = append(updates, message(13, 10, 20, "/start "+nonce))
	f.updates <- updates
}

func assertPairingBurst(t *testing.T, b *Bridge, f *fakeClient, offset int) {
	t.Helper()
	synctest.Wait()
	b.mu.Lock()
	gotOffset, queued := b.state.Offset, len(b.state.Ingress)
	candidate := b.candidate
	b.mu.Unlock()
	if gotOffset != offset || queued != 0 {
		t.Fatalf("pairing ingress did not drain: offset %d (want %d), queued %d", gotOffset, offset, queued)
	}
	f.mu.Lock()
	sends := f.sends
	f.mu.Unlock()
	if sends != 1 || candidate == nil || candidate.From.ID != 20 || b.Status().Paired {
		t.Fatalf("pairing changed original authority or sent again: attempts=%d, candidate=%t, paired=%t", sends, candidate != nil, b.Status().Paired)
	}
}

func TestPollingSlowStartFeedbackCannotHoldCandidateBehindBurst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, f := testBridge(t, Host{})
		// Test polling and dispatch on the virtual clock. The synthetic pair
		// link integration test exercises the real on-disk bridge separately.
		b.path = ""
		hint := slowPairingFeedbackClient{
			fakeClient: f,
			started:    make(chan struct{}, 1),
			result:     make(chan error, 1),
		}
		b.newClient = func(string) (client, error) { return hint, nil }
		pollPairingBurst(t, b, f)
		deadline := time.Now().Add(4 * time.Second)
		select {
		case <-hint.started:
		case <-time.After(time.Second):
			t.Fatal("first pairing hint never reached Telegram")
		}
		time.Sleep(time.Second - time.Nanosecond)
		synctest.Wait()
		select {
		case err := <-hint.result:
			t.Fatalf("hint left the transport before its deadline: %v", err)
		default:
		}
		b.mu.Lock()
		offset, queued, candidate := b.state.Offset, len(b.state.Ingress), b.candidate
		b.mu.Unlock()
		if offset != 14 || queued != 13 || candidate != nil {
			t.Fatalf("polling must checkpoint while serial control is waiting on the first hint: offset=%d, queued=%d, candidate=%t", offset, queued, candidate != nil)
		}

		time.Sleep(time.Nanosecond)
		synctest.Wait()
		select {
		case err := <-hint.result:
			if err != context.DeadlineExceeded {
				t.Fatalf("pairing transport ended with %v", err)
			}
		default:
			t.Fatal("pairing hint outlived its one-second deadline")
		}
		time.Sleep(time.Until(deadline))
		assertPairingBurst(t, b, f, 14)
		if s, err := b.Confirm(b.Status().ConfirmationID); err != nil || !s.Paired {
			t.Fatal("slow-feedback candidate could not be explicitly confirmed")
		}
	})
}

func TestPollingUnpairedStartHonors429Cooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, f := testBridge(t, Host{})
		b.path = "" // Keep the cooldown proof independent of filesystem latency.
		f.sendErr = &transportError{issue: "rate_limited", code: 429, retry: 30}
		pollPairingBurst(t, b, f)
		time.Sleep(5 * time.Second)
		assertPairingBurst(t, b, f, 14)

		// Use a fresh sender after the aggregate hint budget recovers. Only
		// the server cooldown should suppress this ordinary Start now.
		b.mu.Lock()
		next, retryUntil := b.pairingFeedback.next, b.retryUntil
		b.mu.Unlock()
		time.Sleep(time.Until(next))
		if !time.Now().Before(retryUntil) {
			t.Fatal("server cooldown expired with the aggregate hint budget")
		}
		f.updates <- []tg.Update{message(14, 50, 60, "/start")}
		time.Sleep(time.Second)
		assertPairingBurst(t, b, f, 15)
		if s, err := b.Confirm(b.Status().ConfirmationID); err != nil || !s.Paired {
			t.Fatal("candidate received during cooldown could not be explicitly confirmed")
		}
	})
}

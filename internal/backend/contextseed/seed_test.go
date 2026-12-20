package contextseed

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestUnknownDeliveryRetainsPendingUntilAccepted(t *testing.T) {
	reads := 0
	c := &api.ToolConnection{PrepareContext: func(context.Context) (api.ContextSeed, error) {
		reads++
		return api.ContextSeed{Text: "memory seed"}, nil
	}}
	s := State{}
	if _, err := s.Prepare(t.Context(), c, "first"); err != nil {
		t.Fatal(err)
	}
	s.Resolve("first", "unknown")
	if s.Injected || s.Pending == nil {
		t.Fatal("settled before acceptance")
	}
	bytes, _ := json.Marshal(s)
	var restored State
	if err := json.Unmarshal(bytes, &restored); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.Prepare(t.Context(), c, "other"); err == nil {
		t.Fatal("replaced unknown delivery")
	}
	if _, err := restored.Prepare(t.Context(), c, "first"); err != nil || reads != 1 {
		t.Fatal("reread uncertain payload", err)
	}
	restored.Resolve("first", "accepted")
	if !restored.Injected || restored.Pending != nil {
		t.Fatal("accepted seed not cleared", restored)
	}
	if text, err := restored.Prepare(t.Context(), c, "next"); text != "" || err != nil {
		t.Fatal("repeated session injection")
	}
}

func TestUnreadableSeedDoesNotMarkNewContextInjected(t *testing.T) {
	readable := false
	reads := 0
	c := &api.ToolConnection{PrepareContext: func(context.Context) (api.ContextSeed, error) {
		reads++
		if !readable {
			return api.ContextSeed{}, errors.New("required memory unavailable")
		}
		return api.ContextSeed{Text: "identity; MEMORY.md"}, nil
	}}
	s := State{}
	if text, err := s.Prepare(t.Context(), c, "original-input"); err == nil || text != "" || s.Pending != nil || s.Injected {
		t.Fatal("failed seed was frozen or consumed", s)
	}
	readable = true
	text, err := s.Prepare(t.Context(), c, "original-input")
	if err != nil || text == "" {
		t.Fatal(err)
	}
	readable = false
	if retry, err := s.Prepare(t.Context(), c, "original-input"); err != nil || retry != text || reads != 2 {
		t.Fatal("unknown original input reread changed memory", err, reads)
	}
	s.Resolve("original-input", "accepted")
	if text, err := s.Prepare(t.Context(), c, "later-input"); text != "" || err != nil || reads != 2 {
		t.Fatal("accepted seed was injected twice", err, reads)
	}
}

func TestLegacyInjectedPendingWithHandoffDigestDoesNotBlock(t *testing.T) {
	raw := []byte(`{"injected":true,"pending":{"id":"old","seed":{"text":"legacy handoff","handoffDigest":"abc"},"accepted":true}}`)
	var s State
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	called := false
	c := &api.ToolConnection{PrepareContext: func(context.Context) (api.ContextSeed, error) {
		called = true
		return api.ContextSeed{Text: "should not read"}, nil
	}}
	if text, err := s.Prepare(t.Context(), c, "next"); err != nil || text != "" || called {
		t.Fatalf("legacy state blocked or re-injected: text=%q err=%v called=%v", text, err, called)
	}
}

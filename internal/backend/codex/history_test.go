package codex

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestReconnectReadsOnlyLatestHumanSummary(t *testing.T) {
	s, f := sessionPair(t, "")
	f.mu.Lock()
	f.history = []nativeTurn{{ID: "old", Status: "completed", Items: []nativeItem{{ID: "tool", Type: "mcpToolCall", Result: raw(map[string]string{"image": "native-only"})}}}, {ID: "latest", Status: "completed", Items: []nativeItem{{ID: "user", Type: "userMessage", Content: []nativeInput{{Type: "text", Text: "recent topic"}}}, {ID: "reply", Type: "agentMessage", Text: "recent answer"}}}}
	peer := f.peer
	f.mu.Unlock()
	peer.Close()
	awaitState(t, s, func(v api.Snapshot) bool { return v.Connection == "offline" })
	if err := s.Connect(testContext(t)); err != nil {
		t.Fatal(err)
	}
	v := s.Snapshot()
	if len(v.Items) != 2 || v.Items[0].Text != "recent topic" || v.HasEarlier || !v.CanSend {
		t.Fatal(v)
	}
	f.mu.Lock()
	calls := len(f.pageCalls)
	excluded := f.resumeExcluded
	f.mu.Unlock()
	if !excluded {
		t.Fatal("resume hydrated history")
	}
	if err := s.LoadEarlier(testContext(t)); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.pageCalls) != calls {
		t.Fatal("older IM requested native history")
	}
}

func TestOptionalRecentSyncFailureDoesNotBlockConnection(t *testing.T) {
	s, f := sessionPair(t, "")
	f.mu.Lock()
	f.failPage = true
	peer := f.peer
	f.mu.Unlock()
	peer.Close()
	awaitState(t, s, func(v api.Snapshot) bool { return v.Connection == "offline" })
	if err := s.Connect(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if v := s.Snapshot(); v.Connection != "ready" || !v.CanSend {
		t.Fatal("display error blocked control", v)
	}
	s.mu.Lock()
	retry := s.residentSyncNeeded
	s.mu.Unlock()
	if !retry {
		t.Fatal("optional sync not scheduled for retry")
	}
}

func TestMessageWebLinkSurvivesHistoryProjection(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "result.txt"), []byte("result"), 0600); err != nil {
		t.Fatal(err)
	}
	s := &Session{opts: SessionOptions{Directory: dir}}
	s.resetProjection()
	text := "[网站](https://example.com/help) and [结果](result.txt)"
	s.applyItem(s.binding.ThreadID, "turn", nativeItem{ID: "reply", Type: "agentMessage", Text: text}, true)
	got := s.state.Items[0]
	if got.Text != "[网站](https://example.com/help) and 结果" || got.ChatText != text || len(got.Links) != 1 || got.Links[0].File.Name != "result.txt" || len(got.Artifacts) != 1 {
		t.Fatal("web link became a local result", got)
	}
}

func TestMissingLinkedFileIsNotPresentedAsArtifact(t *testing.T) {
	s := &Session{opts: SessionOptions{Directory: t.TempDir()}}
	s.resetProjection()
	s.applyItem(s.binding.ThreadID, "turn", nativeItem{ID: "reply", Type: "agentMessage", Text: "See [missing](missing.txt)"}, true)
	got := s.state.Items[0]
	if got.Text != "See missing" || got.ChatText != "See [missing](missing.txt)" || len(got.Links) != 1 || got.Links[0].File.ID != "" || len(got.Artifacts) != 0 {
		t.Fatal(got)
	}
}

func TestMissingNativeThreadRebuildRequiresExactEvidenceAndNoPendingInput(t *testing.T) {
	for _, state := range []string{"empty", "legacy", "submitted", "unknown", "other-error"} {
		t.Run(state, func(t *testing.T) {
			s, f := sessionPair(t, "early-terminal")
			if state == "submitted" {
				sendSynthetic(t, s, "already-submitted")
			}
			s.mu.Lock()
			if state == "legacy" {
				s.binding.Unsubmitted = false
			}
			if state == "unknown" {
				s.binding.Pending = &pendingSubmission{ID: "unknown-send"}
			}
			if err := s.save(); err != nil {
				t.Fatal(err)
			}
			s.mu.Unlock()
			starts := 0
			f.mu.Lock()
			f.handle = func(m wireMessage) (any, bool) {
				switch m.Method {
				case "thread/turns/list":
					return &NativeError{Code: -32600, Message: "thread not loaded: thread-native"}, true
				case "thread/resume":
					message := "no rollout found for thread id thread-native"
					if state == "other-error" {
						message = "unrelated failure"
					}
					return &NativeError{Code: -32600, Message: message}, true
				case "thread/start":
					starts++
					return map[string]any{"thread": nativeThread{ID: "replacement"}}, true
				}
				return nil, false
			}
			peer := f.peer
			f.mu.Unlock()
			peer.Close()
			awaitState(t, s, func(v api.Snapshot) bool { return v.Connection == "offline" })
			err := s.Connect(testContext(t))
			if state == "empty" || state == "submitted" || state == "legacy" {
				if err != nil || starts != 1 || !s.Snapshot().CanSend {
					t.Fatal("connection not recovered", err)
				}
				s.mu.Lock()
				defer s.mu.Unlock()
				if len(s.binding.PastThreads) != 1 || s.binding.PastThreads[0] != "thread-native" || s.binding.ThreadID != "replacement" || state == "submitted" && s.receiptOwnerLocked() != opaque("codex", "thread-native") {
					t.Fatal("lost original binding or receipt owner")
				}
			} else if err == nil || starts != 0 {
				t.Fatal("replaced a binding without proof", state, err)
			}
		})
	}
}

func TestResidentUpgradeUsesBoundedMetadata(t *testing.T) {
	for _, mode := range []string{"threshold", "interrupted", "foreground", "bounded"} {
		t.Run(mode, func(t *testing.T) {
			s, f := sessionPair(t, "early-terminal")
			s.mu.Lock()
			s.binding.Unsubmitted = false
			err := s.save()
			s.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			// Stop the previous host before the upgrade. Dropping its pipe
			// alone would leave it free to reconnect and take the fixture's
			// response channel while the new host awaits the history page.
			if err := s.Close(testContext(t)); err != nil {
				t.Fatal(err)
			}
			hold := make(chan wireMessage, 1)
			f.mu.Lock()
			if mode == "foreground" {
				f.holdMetadata = hold
			}
			for i := range 550 {
				status := "completed"
				if mode == "interrupted" && i >= 150 && i%2 == 0 || mode == "bounded" && i < 549 {
					status = "interrupted"
				}
				f.history = append(f.history, nativeTurn{ID: fmt.Sprintf("before-%d", i), Status: status})
			}
			f.handle = func(m wireMessage) (any, bool) {
				switch m.Method {
				case "thread/read":
					return map[string]any{"thread": nativeThread{ID: "thread-native"}}, true
				case "thread/start":
					return map[string]any{"thread": nativeThread{ID: "next-resident"}, "model": "native-default"}, true
				}
				return nil, false
			}
			f.mu.Unlock()
			fresh := NewSession(s.opts)
			fresh.start = s.start
			defer fresh.Close(t.Context())
			if err := fresh.Connect(testContext(t)); err != nil {
				t.Fatal(err)
			}
			if mode == "foreground" {
				var page wireMessage
				select {
				case page = <-hold:
				case <-testContext(t).Done():
					t.Fatal("no metadata request")
				}
				var params struct {
					ThreadID, ItemsView string
					Limit               int
				}
				if json.Unmarshal(page.Params, &params) != nil || params.ItemsView != "notLoaded" || params.ThreadID != "thread-native" || params.Limit != 100 {
					t.Fatal("unexpected history read", params)
				}
				// The fixture cannot respond until native admission has completed.
				if got := sendSynthetic(t, fresh, "first-foreground"); got.Outcome != "accepted" {
					t.Fatal(got)
				}
				awaitState(t, fresh, func(v api.Snapshot) bool {
					head := fresh.ConversationState()
					return v.Phase == "completed" && head.Turn == "run-native" && head.CompletedTurns == 2
				})
				f.emit(wireMessage{ID: page.ID, Result: raw(turnPage{Data: []nativeTurn{{ID: "before-549", Status: "completed"}, {ID: "before-548", Status: "completed"}, {ID: "before-548", Status: "completed"}}})})
				awaitState(t, fresh, func(api.Snapshot) bool { return fresh.ConversationState().CompletedTurns == 3 })
				if head := fresh.ConversationState(); head.Turn != "run-native" {
					t.Fatal("history replaced the live head", head.Turn)
				}
				return
			}
			if mode == "bounded" {
				awaitState(t, fresh, func(api.Snapshot) bool {
					fresh.mu.Lock()
					defer fresh.mu.Unlock()
					return fresh.binding.CompletionHistoryChecked
				})
				f.mu.Lock()
				pages := len(f.pageCalls)
				f.mu.Unlock()
				if pages != 5 || fresh.ConversationState().CompletedTurns != 1 {
					t.Fatal("failed turns counted or scan exceeded four metadata pages", pages)
				}
				return
			}
			awaitState(t, fresh, func(api.Snapshot) bool { return fresh.ConversationState().CompletedTurns == 200 })
			head := fresh.ConversationState()
			f.mu.Lock()
			pages := len(f.pageCalls)
			f.mu.Unlock()
			want := 3 // latest display summary and two pages of identities
			if mode == "interrupted" {
				want = 5
			}
			if pages != want || head.Turn != "before-549" || !head.Idle {
				t.Fatal(pages, head.Turn, head.Idle)
			}
			if err := fresh.RenewIdleConversation(t.Context(), "new-day", head); err != nil {
				t.Fatal(err)
			}
			if next := fresh.ConversationState(); next.Session != "next-resident" || next.CompletedTurns != 0 {
				t.Fatal(next.Session, next.CompletedTurns)
			}
		})
	}
}

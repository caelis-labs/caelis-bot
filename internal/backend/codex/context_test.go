package codex

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/chatlog"
)

func TestContextAcceptanceAndIdleRenewalRetainChat(t *testing.T) {
	s, f := sessionPair(t, "normal")
	s.opts.BotTools = &api.ToolConnection{RuntimeVersion: "new-version", PrepareContext: func(context.Context) (api.ContextSeed, error) {
		return api.ContextSeed{Text: "MEMORY.md: fixture\n"}, nil
	}}
	var starts atomic.Int32
	f.mu.Lock()
	f.handle = func(m wireMessage) (any, bool) {
		switch m.Method {
		case "thread/start":
			if strings.Contains(string(m.Params), "thread-native") || strings.Contains(string(m.Params), "tool_search_output") {
				t.Error("fresh thread request copied old thread or search history")
			}
			starts.Add(1)
			return map[string]any{"thread": nativeThread{ID: "next-thread"}, "model": "native-default"}, true
		case "turn/start":
			var p struct {
				Thread string        `json:"threadId"`
				ID     string        `json:"clientUserMessageId"`
				Input  []nativeInput `json:"input"`
			}
			json.Unmarshal(m.Params, &p)
			if p.ID == "first-user" {
				if len(p.Input) != 1 || p.Input[0].Text != "MEMORY.md: fixture\nhello" {
					t.Error("context missing")
				}
			} else if p.ID == "second-user" && (len(p.Input) != 1 || p.Input[0].Text != "hello") {
				t.Error("same thread added context to subsequent input")
			}
			return map[string]any{"turn": nativeTurn{ID: p.ID + "-turn", Status: "completed", Items: []nativeItem{{ID: "input", Type: "userMessage", ClientID: p.ID, Content: p.Input}, {ID: "reply", Type: "agentMessage", Phase: "final_answer", Text: "Completed; no pending work."}}}}, true
		}
		return nil, false
	}
	f.mu.Unlock()
	for _, id := range []string{"first-user", "second-user"} {
		r, err := s.Submit(t.Context(), api.Submission{ID: id, Text: "hello"}, nil)
		if err != nil || r.Outcome != "accepted" {
			t.Fatal(r, err)
		}
	}
	for _, i := range s.Snapshot().Items {
		if i.Kind == "user" && i.Text != "hello" {
			t.Fatal("private context leaked to chat", i.Text)
		}
	}
	view := s.Snapshot()
	head := s.ConversationState()
	beforeGeneration := s.BotPluginGeneration()
	if err := s.RenewIdleConversation(t.Context(), "idle-test", head); err != nil {
		t.Fatal(err)
	}
	if err := s.RenewIdleConversation(t.Context(), "idle-test", head); err != nil || starts.Load() != 1 {
		t.Fatal("duplicate rotation", err)
	}
	if s.BotPluginGeneration() == beforeGeneration {
		t.Fatal("fresh thread retained the old MCP directory generation")
	}
	after := s.Snapshot()
	if len(after.Items) != 4 || s.binding.Context.Injected {
		t.Fatal("chat lost or new context skipped", len(after.Items), s.binding.Context.Injected)
	}
	if after.ChatOwner == view.ChatOwner || after.LastReceipt.ChatOwner != view.ChatOwner {
		t.Fatal("native renewal reassigned the original receipt", after)
	}
	for _, item := range after.Items {
		if item.ChatOwner != view.ChatOwner {
			t.Fatal("retained Codex output moved to the successor", item.ChatOwner)
		}
	}
	restored := NewSession(s.opts)
	if restored.ConversationState().RuntimeVersion != "new-version" || restored.ConversationState().DesiredRuntimeVersion != "new-version" || restored.binding.ThreadID != "next-thread" || len(restored.binding.PastThreads) != 1 {
		t.Fatal("binding not durable")
	}
	if restored.Snapshot().LastReceipt.ChatOwner != view.ChatOwner {
		t.Fatal("restart lost the original receipt owner")
	}
}

func TestConversationObservedOnlyAfterNativeRestore(t *testing.T) {
	s, f := sessionPair(t, "normal")
	if err := s.Close(testContext(t)); err != nil {
		t.Fatal(err)
	}
	restored := NewSession(s.opts)
	restored.start = s.start
	t.Cleanup(func() { _ = restored.Close(testContext(t)) })
	if got := restored.ConversationState(); got.Session != "thread-native" || got.Turn != "" || got.Observed {
		t.Fatal("persisted binding mistaken for restored history", got)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	f.mu.Lock()
	f.handle = func(m wireMessage) (any, bool) {
		if m.Method != "thread/resume" {
			return nil, false
		}
		close(entered)
		<-release
		return map[string]any{"thread": nativeThread{ID: "thread-native", Turns: []nativeTurn{{ID: "last-turn", Status: "completed"}}}, "model": "native-default"}, true
	}
	f.mu.Unlock()
	connected := make(chan error, 1)
	go func() { connected <- restored.Connect(testContext(t)) }()
	select {
	case <-entered:
	case <-testContext(t).Done():
		t.Fatal("resume did not start")
	}
	if got := restored.ConversationState(); got.Observed || got.Turn != "" {
		t.Fatal("incomplete native resume exposed as observed", got)
	}
	once.Do(func() { close(release) })
	if err := <-connected; err != nil {
		t.Fatal(err)
	}
	if got := restored.ConversationState(); !got.Observed || got.Turn != "last-turn" || got.Status != "completed" {
		t.Fatal("native history not observed", got)
	}
	f.mu.Lock()
	f.mode = "early-terminal"
	f.mu.Unlock()
	if receipt := sendSynthetic(t, restored, "first-after-resume"); receipt.Outcome != "accepted" {
		t.Fatal(receipt)
	}
	f.mu.Lock()
	params := f.lastParams
	f.mu.Unlock()
	var input []nativeInput
	var thread string
	if err := json.Unmarshal(params["threadId"], &thread); err != nil || thread != "thread-native" {
		t.Fatal("reconnect changed the native thread", thread, err)
	}
	if err := json.Unmarshal(params["input"], &input); err != nil || len(input) != 1 || input[0].Text != "synthetic" {
		t.Fatal("unexpected native input on reconnect", input, err)
	}
	restored.mu.Lock()
	restored.applyTurn(restored.binding.ThreadID, nativeTurn{ID: "background-report", Status: "inProgress"}, false)
	restored.update()
	restored.mu.Unlock()
	if got := restored.ConversationState(); !got.Observed || got.Idle {
		t.Fatal("observed activity confused with idle", got)
	}
	restored.mu.Lock()
	restored.run = "" // No producer for the synthetic background turn.
	restored.mu.Unlock()
}

func TestLocalHistoryDoesNotTraversePastRuntimeSessions(t *testing.T) {
	s, f := sessionPair(t, "normal")
	s.mu.Lock()
	s.binding.PastThreads = []string{"past-thread"}
	s.lastTurn = "current-turn"
	s.runs["current-turn"] = "completed"
	s.update()
	s.mu.Unlock()
	f.mu.Lock()
	calls := len(f.pageCalls)
	f.mu.Unlock()
	if err := s.LoadEarlier(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.pageCalls) != calls || s.ConversationState().Turn != "current-turn" {
		t.Fatal("IM history affected native session")
	}
}

func TestRenewalRechecksActivityAfterNativeCreate(t *testing.T) {
	s, f := sessionPair(t, "normal")
	s.mu.Lock()
	s.lastTurn, s.runs["last-turn"] = "last-turn", "completed"
	s.mu.Unlock()
	head := s.ConversationState()
	f.mu.Lock()
	f.handle = func(m wireMessage) (any, bool) {
		if m.Method != "thread/start" {
			return nil, false
		}
		s.mu.Lock()
		s.applyTurn(s.binding.ThreadID, nativeTurn{ID: "external-input", Status: "inProgress"}, false)
		s.update()
		s.mu.Unlock()
		return map[string]any{"thread": nativeThread{ID: "unused-empty-thread"}, "model": "native-default"}, true
	}
	f.mu.Unlock()
	if err := s.RenewIdleConversation(t.Context(), "idle-race", head); err == nil {
		t.Fatal("rotated across new activity")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.binding.ThreadID != "thread-native" || s.run != "external-input" {
		t.Fatal("lost active source conversation")
	}
	s.run = "" // Synthetic external run has no fixture producer to interrupt.
}

func TestIdleRenewalsPreserveIndependentOriginalReceipts(t *testing.T) {
	s, f := sessionPair(t, "normal")
	s.mu.Lock()
	s.lastTurn = "terminal-turn"
	s.runs["terminal-turn"] = "completed"
	s.run = ""
	s.state.CanSend = true
	s.mu.Unlock()
	starts := 0
	f.mu.Lock()
	f.handle = func(m wireMessage) (any, bool) {
		if m.Method == "thread/start" {
			starts++
			return map[string]any{"thread": nativeThread{ID: "fresh-thread-" + string(rune('0'+starts))}, "model": "native-default"}, true
		}
		return nil, false
	}
	f.mu.Unlock()
	firstHead := s.ConversationState()
	if err := s.RenewIdleConversation(t.Context(), "idle-1", firstHead); err != nil || s.ConversationState().Session != "fresh-thread-1" || starts != 1 {
		t.Fatal("original renewal failed", s.ConversationState().Session, err, starts)
	}
	if err := s.RenewIdleConversation(t.Context(), "idle-1", firstHead); err != nil || s.ConversationState().Session != "fresh-thread-1" || starts != 1 {
		t.Fatal("original renewal created duplicate thread", s.ConversationState().Session, err, starts)
	}
	s.mu.Lock()
	s.lastTurn = "later-terminal-turn"
	s.runs["later-terminal-turn"] = "completed"
	s.state.CanSend = true
	s.mu.Unlock()
	secondHead := s.ConversationState()
	if err := s.RenewIdleConversation(t.Context(), "idle-2", secondHead); err != nil || s.ConversationState().Session != "fresh-thread-2" || starts != 2 {
		t.Fatal("committed record blocked a later idle renewal", s.ConversationState().Session, err, starts)
	}
	restored := NewSession(s.opts)
	if restored.binding.ThreadID != "fresh-thread-2" || restored.binding.RenewedBy != "idle-2" || len(restored.binding.PastThreads) != 2 || restored.binding.ToolRenewal != nil {
		t.Fatal("native renewal receipt not durable", restored.binding)
	}
}

func TestIdleUnknownCreateKeepsOriginalAttemptAcrossRestart(t *testing.T) {
	s, f := sessionPair(t, "normal")
	s.mu.Lock()
	s.lastTurn = "terminal-turn"
	s.runs["terminal-turn"] = "completed"
	s.run = ""
	s.state.CanSend = true
	s.mu.Unlock()
	starts := 0
	f.mu.Lock()
	f.handle = func(m wireMessage) (any, bool) {
		if m.Method == "thread/start" {
			starts++
			return map[string]any{}, true // response lost after the original create
		}
		return nil, false
	}
	f.mu.Unlock()
	head := s.ConversationState()
	if err := s.RenewIdleConversation(t.Context(), "idle-unknown", head); err == nil {
		t.Fatal("unconfirmed native creation treated as success")
	}
	if err := s.RenewIdleConversation(t.Context(), "idle-unknown", head); err != api.ErrConversationRenewalUnknown || starts != 1 {
		t.Fatal("unknown create replayed native thread/start", err, starts)
	}
	s.mu.Lock()
	s.lastTurn = "later-human-turn"
	s.mu.Unlock()
	if err := s.RenewIdleConversation(t.Context(), "idle-unknown", head); err != api.ErrConversationRenewalUnknown || starts != 1 {
		t.Fatal("new Turn discarded the original unknown receipt", err, starts)
	}
	laterHead := s.ConversationState()
	if err := s.RenewIdleConversation(t.Context(), "idle-later", laterHead); !errors.Is(err, api.ErrConversationRenewalRejected) || starts != 1 {
		t.Fatal("unattempted later renewal became unknown or replayed original", err, starts)
	}
	restored := NewSession(s.opts)
	if restored.binding.ThreadID != head.Session || restored.binding.ToolRenewal == nil || restored.binding.ToolRenewal.CallID != "idle-unknown" || !restored.binding.ToolRenewal.Attempted || restored.binding.ToolRenewal.NewThread != "" {
		t.Fatal("original unknown attempt not retained", restored.binding)
	}
}

func TestIdleRenewalUsesResidentChatActivity(t *testing.T) {
	s, f := sessionPair(t, "early-terminal")
	if receipt := sendSynthetic(t, s, "first-resident-turn"); receipt.Outcome != "accepted" {
		t.Fatal("input rejected", receipt)
	}
	awaitState(t, s, func(v api.Snapshot) bool { return v.CanSend && v.Phase == "completed" })
	original := s.ConversationState()
	f.mu.Lock()
	f.handle = func(m wireMessage) (any, bool) {
		if m.Method == "thread/start" {
			return map[string]any{"thread": nativeThread{ID: "renewed"}}, true
		}
		return nil, false
	}
	f.mu.Unlock()
	r, err := bot.NewForRuntime(filepath.Join(t.TempDir(), "bot.json"), "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.BindEngine(s)
	log := chatlog.Open(filepath.Join(t.TempDir(), "chat.sqlite"))
	defer log.Close()
	prior := s.Snapshot()
	if original.ChatOwner == "" || original.ChatOwner != prior.ChatOwner {
		t.Fatal("missing original chat owner")
	}
	last := time.Now().Add(-4 * 24 * time.Hour)
	for i := range prior.Items {
		prior.Items[i].SeenAt = last.UnixMicro()
	}
	log.Observe(prior.Items)
	if a, err := log.ConversationActivity(t.Context(), "", original.ChatOwner, time.Time{}, nil); err != nil || !a.First.Equal(last.Truncate(time.Microsecond)) {
		t.Fatal("original native input was not recorded", a, err)
	}
	r.ConfigureIdleConversation(func(ctx context.Context, request, owner string, cutoff time.Time) (chatlog.Activity, error) {
		return log.ConversationActivity(ctx, request, owner, cutoff, nil)
	})
	if err := r.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if next := s.ConversationState(); next.Session != "renewed" || next.ChatOwner != opaque("codex", "renewed") {
		t.Fatal("native daily renewal not applied")
	}
	log.Observe(s.Snapshot().Items)
	if a, err := log.ConversationActivity(t.Context(), "", s.ConversationState().ChatOwner, time.Time{}, nil); err != nil || !a.First.IsZero() {
		t.Fatal("old history counted against new thread", a, err)
	}
}

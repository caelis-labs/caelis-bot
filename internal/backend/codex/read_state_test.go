package codex

import (
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestResidentReadConflictDoesNotBlockReply(t *testing.T) {
	s, f := sessionPair(t, "")
	s.mu.Lock()
	s.opts.BotTools = &api.ToolConnection{}
	client := s.client
	s.mu.Unlock()
	if receipt := sendSynthetic(t, s, "resident-read-conflict"); receipt.Outcome != "accepted" {
		t.Fatal(receipt.Outcome)
	}
	updates := make(chan wireMessage, 4)
	release := make(chan struct{}, 1)
	t.Cleanup(func() { close(release) })
	f.mu.Lock()
	f.handle = func(m wireMessage) (any, bool) {
		if m.Method != "thread/readState/update" {
			return nil, false
		}
		updates <- m
		<-release
		return &NativeError{Code: -32600, Message: "read state conflict", Data: raw(map[string]any{
			"reason":    "readStateConflict",
			"readState": map[string]any{"revision": "newer", "firstUnread": map[string]string{"type": "threadStart"}},
		})}, true
	}
	f.mu.Unlock()
	changed := func(thread, revision string, position any) {
		f.emit(wireMessage{Method: "thread/readState/changed", Params: raw(map[string]any{
			"threadId": thread, "readState": map[string]any{"revision": revision, "firstUnread": position},
		})})
	}
	unread := map[string]string{"type": "turn", "turnId": "run-native"}
	changed("foreign", "foreign", unread)
	changed("thread-native", "manual", map[string]string{"type": "threadStart"})
	changed("thread-native", "read", nil)
	changed("thread-native", "observed", unread)
	select {
	case m := <-updates:
		want := raw(map[string]any{"threadId": "thread-native", "expectedRevision": "observed", "operation": map[string]string{"type": "read"}})
		if string(m.Params) != string(want) {
			t.Fatalf("unexpected read request %s", m.Params)
		}
	case <-testContext(t).Done():
		t.Fatal("missing resident read request")
	}
	// The optional update has no response yet. The event loop must still publish the answer.
	turn := nativeTurn{ID: "run-native", Status: "completed", Items: []nativeItem{{ID: "answer", Type: "agentMessage", Text: "synthetic answer"}}}
	f.emit(wireMessage{Method: "turn/completed", Params: raw(map[string]any{"threadId": "thread-native", "turn": turn})})
	v := awaitState(t, s, func(v api.Snapshot) bool { return v.CanSend && v.Phase == "completed" })
	if len(v.Items) == 0 || v.Items[len(v.Items)-1].Text != "synthetic answer" {
		t.Fatal("missing reply")
	}
	// The fixture serves requests in order. A subsequent RPC fences the conflict response.
	release <- struct{}{}
	if _, err := client.ReadAuthStatus(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if after := s.Snapshot(); !after.CanSend || after.Phase != "completed" || after.Message != v.Message || len(updates) != 0 {
		t.Fatal("optional conflict disturbed the completed turn or sent another update")
	}
}

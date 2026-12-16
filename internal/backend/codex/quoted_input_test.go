package codex

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestQuotedCodexInputReachesNativeTextAndProjectsOnlyBody(t *testing.T) {
	s, _ := sessionPair(t, "normal")
	s.opts.BotTools = &api.ToolConnection{PrepareContext: func(context.Context) (api.ContextSeed, error) { return api.ContextSeed{Text: "[private seed]\n"}, nil }}
	in := api.Submission{ID: "quoted-codex", Text: "本次正文", Quoted: &api.QuotedMessage{Role: "assistant", Text: "旧回复", Excerpt: true}}
	native, err := s.prepareInput(in, nil, nil)
	if err != nil || len(native) != 1 {
		t.Fatal(native, err)
	}
	modelText := native[0]["text"].(string)
	if modelText != "<reference>\n旧回复\n</reference>\n\n本次正文" {
		t.Fatal(modelText)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.binding.ContextInputs = map[string]int{in.ID: len(in.ModelQuotePrefix())}
	native, err = s.prepareContextLocked(t.Context(), in.ID, native)
	if err != nil || s.binding.ContextInputs[in.ID] != len(in.ModelQuotePrefix())+len("[private seed]\n") {
		t.Fatal(err, s.binding.ContextInputs)
	}
	modelText = native[0]["text"].(string)
	if !strings.HasPrefix(modelText, "[private seed]\n") {
		t.Fatal(modelText)
	}
	s.applyItem(s.binding.ThreadID, "turn", nativeItem{ID: "user", ClientID: in.ID, Type: "userMessage", Content: []nativeInput{{Type: "text", Text: modelText}}}, true)
	visible := s.state.Items[s.items[opaque("turn", "user")]].Text
	if visible != in.Text {
		t.Fatalf("quoted wrapper leaked to chat: %q", visible)
	}
}

func TestAsyncReplyCodexInputUsesOnlyEnvelopeAndKeepsVisibleCommand(t *testing.T) {
	s, _ := sessionPair(t, "normal")
	const envelope = "<send_user_message_question_reply>\n[{\"answer\":\"乙\"}]\n</send_user_message_question_reply>"
	in := api.Submission{ID: "async-reply-1", Text: "/answer Q1 2", ModelInputOverride: envelope}
	native, err := s.prepareInput(in, nil, nil)
	if err != nil || len(native) != 1 || native[0]["text"] != envelope {
		t.Fatalf("not exact native reply envelope: %#v %v", native, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.binding.ContextInputs = map[string]int{in.ID: len(in.ModelQuotePrefix())}
	s.applyItem(s.binding.ThreadID, "turn", nativeItem{ID: "user", ClientID: in.ID, Type: "userMessage", Content: []nativeInput{{Type: "text", Text: envelope}}}, true)
	visible := s.state.Items[s.items[opaque("turn", "user")]].Text
	if visible != "" {
		t.Fatalf("structured reply leaked into runtime display item: %q", visible)
	}
}

func TestOriginalChatFenceReachesOneNativeCodexThread(t *testing.T) {
	s, fixture := sessionPair(t, "early-terminal")
	in := api.Submission{ID: "original-chat-quote", Text: "reply", SystemOwner: "other-session",
		Quoted: &api.QuotedMessage{Text: "original <text>", Role: "assistant"}}
	if got, err := s.Submit(t.Context(), in, nil); err != nil || got.Outcome != "rejected" || !got.Deferred {
		t.Fatal("foreign Session was not fenced", got, err)
	}
	in.SystemOwner = s.Snapshot().RuntimeOwner
	if in.SystemOwner == "" {
		t.Fatal("fixture has no native thread")
	}
	for range 2 {
		if got, err := s.Submit(t.Context(), in, nil); err != nil || got.Outcome != "accepted" {
			t.Fatal("original receipt", got, err)
		}
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	var thread string
	var input []nativeInput
	_ = json.Unmarshal(fixture.lastParams["threadId"], &thread)
	_ = json.Unmarshal(fixture.lastParams["input"], &input)
	if fixture.starts != 1 || thread != "thread-native" || len(input) != 1 || input[0].Text != in.ModelInputText() {
		t.Fatal("native original route", fixture.starts, thread, input)
	}
}

func TestOrderedUploadUsesOriginalCaptionForNativeEcho(t *testing.T) {
	s, fixture := sessionPair(t, "early-terminal")
	path := filepath.Join(t.TempDir(), "picture.png")
	writeValidationPNG(t, path)
	in := api.Submission{ID: "ordered-upload", Text: "甲乙", Quoted: &api.QuotedMessage{Text: "甲乙"}, AttachmentOffsets: []int{3}}
	prefix := in.ModelQuotePrefix()
	const suffix = "\n\n<bot_uploaded_files>private</bot_uploaded_files>"
	in.ModelInputOverride = in.ModelInputText() + suffix
	if r, err := s.Submit(t.Context(), in, []api.InputFile{{Name: "picture.png", Path: path}}); err != nil || r.Outcome != "accepted" {
		t.Fatal(r, err)
	}
	fixture.mu.Lock()
	var parts []nativeInput
	err := json.Unmarshal(fixture.lastParams["input"], &parts)
	fixture.mu.Unlock()
	if err != nil || len(parts) != 3 || parts[0].Text != prefix+"甲" || parts[1].Type != "localImage" || parts[2].Text != "乙"+suffix {
		t.Fatal(parts, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applyItem(s.binding.ThreadID, "echo", nativeItem{ID: "user", ClientID: in.ID, Type: "userMessage", Content: parts}, true)
	if got := s.state.Items[s.items[opaque("echo", "user")]].Text; got != in.Text {
		t.Fatal(got)
	}
}

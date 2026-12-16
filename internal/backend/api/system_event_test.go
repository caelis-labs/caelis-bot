package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Keep the synthetic inputs fixed so the model-visible cost can be reproduced
// without installing a tokenizer in the product or retaining past templates.
func TestSystemEventCost(t *testing.T) {
	var results []ResultEvent
	for _, digit := range []string{"0", "1", "2"} {
		results = append(results, ResultEvent{Task: "task-" + strings.Repeat(digit, 32), Status: "completed", Execution: "run-" + strings.Repeat(digit, 24), Report: "report-" + strings.Repeat(digit, 32)})
	}
	samples := []struct {
		name    string
		before  int
		message SystemMessage
	}{
		{"clock", 405, SystemMessage{ID: "occurrence:" + strings.Repeat("A", 26), Source: SystemCallback, Clock: &ClockEvent{Plan: "demo-build-1234", Label: "核对构建", Purpose: "只查构建状态，核验原回执，不重复执行。", Observed: time.Date(2026, 12, 16, 12, 0, 0, 0, time.FixedZone("CST", 8*3600))}}},
		{"inbox", 474, SystemMessage{Source: SystemCallback, Inbox: &InboxEvent{Receipts: []string{"a", "b", "c"}}}},
		{"reminder", 179, SystemMessage{Source: SystemReminder, Reminders: []ReminderEvent{{Label: "构建", Purpose: "核对进度"}}}},
		{"worker1", 392, SystemMessage{Source: SystemWorkerResult, Results: results[:1]}},
		{"worker3", 893, SystemMessage{Source: SystemWorkerResult, Results: results}},
		{"approval", 245, SystemMessage{Source: SystemWorkerApproval, Interaction: &InteractionEvent{Handle: "approval-12345678", NativeID: "original"}}},
		{"question", 233, SystemMessage{Source: SystemWorkerQuestion, Interaction: &InteractionEvent{Handle: "Q123", NativeID: "original"}}},
		{"command", 106, SystemMessage{Source: SystemCommandResult, Command: &CommandEvent{Handle: "cmd-123", State: "completed"}}},
		{"review", 779, SystemMessage{Source: SystemContinuityReview, Review: &ReviewEvent{Session: "fixture", Turn: "latest", Turns: 80, Compactions: 4}}},
	}
	for _, sample := range samples {
		m := sample.message
		if m.ID == "" {
			m.ID = "fixture-" + sample.name
		}
		in := m.NativeInput()
		if !m.Valid() || len(in.Text) >= sample.before || in.SystemSource != m.Source || !in.HostNotice {
			t.Errorf("%s: invalid or no reduction (%d bytes)", sample.name, len(in.Text))
		}
		m.Text = "any presentation copy"
		if m.Fingerprint() != in.SystemFingerprint || m.NativeInput().Text != in.Text {
			t.Error(sample.name, "legacy prose changed structured intent")
		}
		encoded, _ := json.Marshal([]any{sample.name, len(in.Text), in.Text})
		t.Logf("EVENT_SAMPLE %s", encoded)
	}
}

func TestSystemPayloadDiscriminator(t *testing.T) {
	m := SystemMessage{ID: "synthetic", Source: SystemReminder, Text: "[Bot system event: reminder]", Inbox: &InboxEvent{Receipts: []string{"hidden"}}}
	if m.Valid() {
		t.Fatal("legacy copy overrode mismatched payload")
	}
	m.Source = SystemCallback
	m.Clock = &ClockEvent{Plan: "plan", Observed: time.Unix(1, 0)}
	if m.Valid() {
		t.Fatal("ambiguous callback")
	}
	m.Clock = nil
	if !m.Valid() {
		t.Fatal("missing valid inbox")
	}
}

package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
	"strings"
	"testing"
	"unicode/utf8"
)

func collectBoundedJSON(t *testing.T, read func(string) api.ToolResult) string {
	t.Helper()
	var out strings.Builder
	cursor, digest := "", ""
	for range 1000 {
		result := read(cursor)
		if result.IsError || len(encoded(result.StructuredContent)) > 31<<10 {
			t.Fatal("bounded read failed", result.StructuredContent)
		}
		data := result.StructuredContent["data"].(map[string]any)
		piece := data["json"].(string)
		if !utf8.ValidString(piece) || data["offset"] != out.Len() {
			t.Fatal("invalid original chunk")
		}
		if digest == "" {
			digest = data["sha256"].(string)
		}
		if digest != data["sha256"] {
			t.Fatal("mixed revisions")
		}
		out.WriteString(piece)
		cursor, _ = data["nextCursor"].(string)
		if cursor == "" {
			if data["complete"] != true || interactionFingerprint(json.RawMessage(out.String())) != digest {
				t.Fatal("missing original bytes")
			}
			return out.String()
		}
	}
	t.Fatal("read did not finish")
	return ""
}

func TestLargeReadHasLosslessExecutableContinuation(t *testing.T) {
	r, _, _ := fixture(t)
	original := map[string]any{"text": strings.Repeat("原文<&>\n", 10000)}
	got := collectBoundedJSON(t, func(cursor string) api.ToolResult {
		return boundedData(map[string]any{"ok": true, "data": original}, map[string]any{"cursor": cursor})
	})
	if got != string(encoded(original)) {
		t.Fatal("original was rewritten")
	}
	first := boundedData(map[string]any{"ok": true, "data": original}, nil)
	changed := boundedData(map[string]any{"ok": true, "data": map[string]string{"text": "changed"}}, map[string]any{"cursor": first.StructuredContent["data"].(map[string]any)["nextCursor"]})
	if !changed.IsError {
		t.Fatal("revision cursor reused")
	}
	// Calendar list no longer serializes every saved prompt; exact read remains available.
	saveReminder(t, r, "large")
	r.mu.Lock()
	r.state.Schedules[0].Prompt = strings.Repeat("<&>", 4000)
	saved := r.state.Schedules[0]
	r.mu.Unlock()
	list := invokeCompact(t, r, "schedule", `{"request":{"type":"list","kind":"calendar"}}`)
	if len(encoded(list.StructuredContent)) > 12<<10 {
		t.Fatal("calendar list repeated full prompt")
	}
	got = collectBoundedJSON(t, func(cursor string) api.ToolResult {
		return r.CallTool(t.Context(), "schedule", encoded(map[string]any{"request": map[string]any{"type": "read", "handle": "calendar:large", "cursor": cursor}}))
	})
	if got != string(encoded(saved)) {
		t.Fatal("calendar read lost saved context")
	}
}

func TestSummaryHistoryPagesCannotOverflow(t *testing.T) {
	items := []map[string]any{}
	for i := 0; i < 160; i++ {
		items = append(items, map[string]any{"event": fmt.Sprintf("event:%03d", i), "label": strings.Repeat("<", 160)})
	}
	cursor := ""
	seen := 0
	for range 30 {
		result := summaryPage(items, map[string]any{"type": "events", "archived": true, "cursor": cursor, "limit": float64(50)}, "event")
		if result.IsError || len(encoded(result.StructuredContent)) > 31<<10 {
			t.Fatal("event history unreadable")
		}
		seen += len(result.StructuredContent["data"].([]map[string]any))
		cursor, _ = result.StructuredContent["nextCursor"].(string)
		if cursor == "" {
			break
		}
	}
	if seen != len(items) {
		t.Fatal("history page lost items", seen)
	}
	first := summaryPage(items, map[string]any{"type": "events", "archived": true, "limit": float64(1)}, "event")
	if !summaryPage(items, map[string]any{"type": "events", "archived": false, "cursor": first.StructuredContent["nextCursor"]}, "event").IsError {
		t.Fatal("cursor survived filter change")
	}
}

func TestMutationOutputOverflowKeepsTypedOriginalReceipt(t *testing.T) {
	receipt := api.Approval{ID: "original-approval", Status: "sent", Description: strings.Repeat("original permission", 10000)}
	out := compactValue(map[string]any{"ok": true, "outcome": "sent", "data": receipt}, false)
	if !out.IsError || out.StructuredContent["data"].(map[string]any)["id"] != receipt.ID || out.StructuredContent["outcome"] != "sent" {
		t.Fatal("overflow erased effect identity")
	}
}

func TestRegisteredEventAndWorkerMessageReadsUseBoundedOriginalJSON(t *testing.T) {
	r, _, _ := fixture(t)
	value := strings.Repeat("×<&>", 780)
	invokeCompact(t, r, "schedule_update", string(encoded(map[string]any{"request": map[string]any{
		"type": "after", "id": "large-original", "seconds": 1, "context": value,
	}})))
	original := r.events.Snapshot().Events[0]
	got := collectBoundedJSON(t, func(cursor string) api.ToolResult {
		request := map[string]any{"type": "read", "handle": "event:large-original"}
		if cursor != "" {
			request["cursor"] = cursor
		}
		return r.CallTool(t.Context(), "schedule", encoded(map[string]any{"request": request}))
	})
	if got != string(encoded(original)) {
		t.Fatal("event read changed source")
	}
	f := &largeMessageTasks{message: strings.Repeat("原文<&>", 10000)}
	r.ConfigureTasks(f, nil)
	got = collectBoundedJSON(t, func(cursor string) api.ToolResult {
		return r.CallTool(t.Context(), "tasks", encoded(map[string]any{"request": map[string]any{"type": "read", "task": "owned", "view": "history", "messageId": "original", "cursor": cursor}}))
	})
	expected := map[string]any{"status": "completed", "message": api.TaskConversationMessage{ID: "original", Role: "assistant", Text: f.message}}
	if got != string(encoded(expected)) {
		t.Fatal("Worker original message changed")
	}
}

type largeMessageTasks struct {
	compactTasks
	message string
}

func (f *largeMessageTasks) ReadTaskConversation(_ context.Context, _ string) (api.TaskConversation, error) {
	return api.TaskConversation{Status: "completed", Messages: []api.TaskConversationMessage{{ID: "original", Role: "assistant", Text: f.message}}}, nil
}

type failureReadTasks struct{ largeMessageTasks }

func (f *failureReadTasks) ReadTaskConversation(ctx context.Context, id string) (api.TaskConversation, error) {
	v, err := f.largeMessageTasks.ReadTaskConversation(ctx, id)
	v.Status = "failed"
	v.Failure = api.UnknownTaskFailure("codex", "original-turn")
	return v, err
}
func (f *failureReadTasks) ObserveTask(context.Context, string) (api.WorkObservation, error) {
	return api.WorkObservation{State: api.WorkState{Task: api.Task{ID: "owned", Status: "failed", Failure: api.UnknownTaskFailure("codex", "original-turn")}}, Items: []api.Item{{Text: f.message}}}, nil
}
func TestWorkerFailureVisibleBesideChunkedMessagesAndObservation(t *testing.T) {
	r, _, _ := fixture(t)
	f := &failureReadTasks{largeMessageTasks: largeMessageTasks{message: strings.Repeat("prior progress ", 10000)}}
	r.ConfigureTasks(f, nil)
	for _, request := range []map[string]any{{"type": "read", "task": "owned", "view": "history", "messageId": "original"}, {"type": "read", "task": "owned"}, {"type": "read", "view": "output", "task": "owned"}} {
		out := r.CallTool(t.Context(), "tasks", encoded(map[string]any{"request": request}))
		if out.IsError || out.StructuredContent["failure"] == nil {
			t.Fatal("bounded output hid failure", out)
		}
		failure := out.StructuredContent["failure"].(*api.TaskFailure)
		if failure.Execution != "original-turn" || failure.Retryable != nil {
			t.Fatal("original metadata changed")
		}
	}
}

type movingObservationTasks struct {
	compactTasks
	err error
}

func (f *movingObservationTasks) ObserveTask(context.Context, string) (api.WorkObservation, error) {
	return api.WorkObservation{}, f.err
}
func TestObservationMovementDoesNotClaimOwnerUnavailableOrIssueFinishToken(t *testing.T) {
	r, _, _ := fixture(t)
	for _, tc := range []struct {
		err  error
		code string
	}{{api.ErrWorkObservationChanged, "observation_changed"}, {fmt.Errorf("owner disconnected"), "original_owner_unavailable"}} {
		if err := r.ConfigureTasks(&movingObservationTasks{err: tc.err}, nil); err != nil {
			t.Fatal(err)
		}
		for _, request := range []string{`{"request":{"type":"read","task":"original","view":"output"}}`, `{"request":{"type":"read","task":"original","view":"status"}}`} {
			out := r.CallTool(t.Context(), "tasks", json.RawMessage(request))
			raw := string(encoded(out.StructuredContent))
			if !out.IsError || !strings.Contains(raw, `"code":"`+tc.code+`"`) || strings.Contains(raw, "finishToken") {
				t.Fatal("incorrect read classification", out)
			}
		}
	}
}

func TestCompletedReadReturnsOneLosslessPageWhenItFits(t *testing.T) {
	r, _, _ := fixture(t)
	f := &largeMessageTasks{message: strings.Repeat("完整结果", 1500)}
	r.ConfigureTasks(f, nil)
	for _, view := range []string{"history", "preview"} {
		req := map[string]any{"type": "read", "task": "owned"}
		if view != "" {
			req["view"] = view
		}
		out := r.CallTool(t.Context(), "tasks", encoded(map[string]any{"request": req}))
		data := out.StructuredContent["data"].(map[string]any)
		messages, _ := data["messages"].([]api.TaskConversationMessage)
		if out.IsError || len(messages) != 1 || (messages[0].Text == f.message) != (view != "preview") || data["nextCursor"] != nil || data["nextOffset"] != nil {
			t.Errorf("view %q did not return the requested page", view)
		}
	}
	// An earlier version chunked this same full page above 12 KiB.
	data := map[string]any{"status": "completed", "messages": []api.TaskConversationMessage{{ID: "original", Role: "assistant", Text: f.message}}}
	first := boundedData(map[string]any{"ok": true, "data": data}, nil)
	chunk := first.StructuredContent["data"].(map[string]any)
	request := encoded(map[string]any{"request": map[string]any{"type": "read", "task": "owned", "view": "history", "cursor": chunk["nextCursor"]}})
	next := r.CallTool(t.Context(), "tasks", request)
	if next.IsError || next.StructuredContent["data"].(map[string]any)["offset"] != len(str(chunk, "json")) {
		t.Fatal("upgrade restarted a partial full page")
	}
	f.message = "changed"
	if !r.CallTool(t.Context(), "tasks", request).IsError {
		t.Fatal("stale continuation switched revisions")
	}
}

type completedHistory struct{ compactTasks }

func (*completedHistory) ReadTaskConversation(context.Context, string) (api.TaskConversation, error) {
	c := api.TaskConversation{Status: "completed"}
	for i := range 21 {
		c.Messages = append(c.Messages, api.TaskConversationMessage{ID: fmt.Sprint(i), Role: "assistant", Text: strings.Repeat("原", 600)})
	}
	return c, nil
}

type observedHistory struct {
	completedHistory
	observation api.WorkObservation
	calls       int
}

func (f *observedHistory) ReadTaskConversation(ctx context.Context, id string) (api.TaskConversation, error) {
	c, err := f.completedHistory.ReadTaskConversation(ctx, id)
	read := workerread.FromContext(ctx)
	f.reads++
	read.ResultFingerprint = workerread.ResultFingerprint(api.TaskFinishToken(f.observation.State), c.Messages)
	return c, err
}

type observedInteractions struct {
	workerInteractionFixture
	pending, uncertain int
}

func (p *observedInteractions) WorkerQuestionCounts(api.WorkState) (int, int, bool) {
	return p.pending, p.uncertain, true
}

func (f *observedHistory) ObserveTask(context.Context, string) (api.WorkObservation, error) {
	f.calls++
	return f.observation, nil
}

func TestTaskStatusAndOutputAreIndependentOfResultDelivery(t *testing.T) {
	r, _, _ := fixture(t)
	f := &observedHistory{observation: api.WorkObservation{State: api.WorkState{Activity: "idle", ExecutionKey: "turn", Task: api.Task{ID: "owned", Status: "completed", StatusCurrent: true}}, Items: []api.Item{{Text: "current output"}}, Approvals: []api.Approval{{Status: "pending"}, {Status: "unknown"}}}}
	r.ConfigureTasks(f, nil)
	r.ConfigureWorkerInteractions(&observedInteractions{pending: 1, uncertain: 2})
	for _, view := range []string{"status", "output"} {
		out := r.CallTool(t.Context(), "tasks", encoded(map[string]any{"request": map[string]any{"type": "read", "task": "owned", "view": view}}))
		data, _ := out.StructuredContent["data"].(map[string]any)
		if out.IsError || out.OnDelivery != nil || f.reads != 0 || data["finishToken"] != nil || out.StructuredContent["resultFingerprint"] != nil {
			t.Fatal(out)
		}
		if view == "status" && (data["items"] != nil || data["pendingQuestions"] != 1 || data["unconfirmedAnswers"] != 2 || data["pendingApprovals"] != 1 || data["unconfirmedApprovals"] != 1) || view == "output" && data["items"] == nil {
			t.Fatal(data)
		}
	}
}

func TestResultMissingEvidenceNeverUsesLastMessage(t *testing.T) {
	r, _, _ := fixture(t)
	r.ConfigureTasks(&largeMessageTasks{message: "unattributed"}, nil)
	out := invokeCompact(t, r, "tasks", `{"request":{"type":"read","task":"owned"}}`)
	if out.OnDelivery != nil || strings.Contains(out.Content[0]["text"], "unattributed") || !strings.Contains(out.Content[0]["text"], "history") || out.StructuredContent["data"].(map[string]any)["verified"] != false {
		t.Fatal(out)
	}
}

type refusalReadTasks struct {
	compactTasks
	conversation api.TaskConversation
}

func (f *refusalReadTasks) ReadTaskConversation(_ context.Context, _ string) (api.TaskConversation, error) {
	return f.conversation, nil
}

func TestResultWithoutFinalReplyKeepsVerifiedFalseAndExplainsRefusalEvidence(t *testing.T) {
	cases := []struct {
		name           string
		conversation   api.TaskConversation
		wantRejection  string
		wantContains   []string
		wantNoContains []string
	}{
		{
			name:           "model refusal failure",
			conversation:   api.TaskConversation{Status: "failed", Failure: &api.TaskFailure{Code: "refusal", Reason: "The model refused the request."}},
			wantContains:   []string{"refused", "history"},
			wantNoContains: []string{"No verified deliverable for this execution."},
		},
		{
			name:           "policy denial failure",
			conversation:   api.TaskConversation{Status: "failed", Failure: &api.TaskFailure{Code: "tooManyDenials", Reason: "The native policy did not permit the request."}},
			wantContains:   []string{"policy", "denied", "history"},
			wantNoContains: []string{"No verified deliverable for this execution."},
		},
		{
			name:           "completed turn without reply after approval review denial",
			conversation:   api.TaskConversation{Status: "completed", Rejection: "approval_denied"},
			wantRejection:  "approval_denied",
			wantContains:   []string{"approval", "denied", "history"},
			wantNoContains: []string{"No verified deliverable for this execution."},
		},
		{
			name:           "completed turn without reply after declined action",
			conversation:   api.TaskConversation{Status: "completed", Rejection: "action_declined"},
			wantRejection:  "action_declined",
			wantContains:   []string{"declined", "history"},
			wantNoContains: []string{"No verified deliverable for this execution."},
		},
		{
			name:           "pre-dispatch start rejection",
			conversation:   api.TaskConversation{Status: "failed", Rejection: "workspace_invalid"},
			wantRejection:  "workspace_invalid",
			wantContains:   []string{"workspace", "rejected"},
			wantNoContains: []string{"No verified deliverable for this execution."},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, _, _ := fixture(t)
			r.ConfigureTasks(&refusalReadTasks{conversation: tc.conversation}, nil)
			out := invokeCompact(t, r, "tasks", `{"request":{"type":"read","task":"owned"}}`)
			data, _ := out.StructuredContent["data"].(map[string]any)
			guidance, _ := data["guidance"].(string)
			if out.IsError || out.OnDelivery != nil || data["verified"] != false {
				t.Fatalf("verified must stay false without final reply: %+v", out)
			}
			if tc.wantRejection != "" && data["rejection"] != tc.wantRejection {
				t.Fatalf("rejection = %v, want %q", data["rejection"], tc.wantRejection)
			}
			lower := strings.ToLower(guidance)
			for _, sub := range tc.wantContains {
				if !strings.Contains(lower, strings.ToLower(sub)) {
					t.Errorf("guidance %q missing %q", guidance, sub)
				}
			}
			for _, sub := range tc.wantNoContains {
				if strings.Contains(guidance, sub) {
					t.Errorf("guidance %q fell back to generic %q", guidance, sub)
				}
			}
		})
	}
}

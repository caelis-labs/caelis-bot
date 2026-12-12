package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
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
	list := invokeCompact(t, r, "bot_schedule", `{"request":{"type":"list","kind":"calendar"}}`)
	if len(encoded(list.StructuredContent)) > 12<<10 {
		t.Fatal("calendar list repeated full prompt")
	}
	got = collectBoundedJSON(t, func(cursor string) api.ToolResult {
		return r.CallTool(t.Context(), "bot_schedule", encoded(map[string]any{"request": map[string]any{"type": "read", "handle": "calendar:large", "cursor": cursor}}))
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
	invokeCompact(t, r, "bot_schedule_update", string(encoded(map[string]any{"request": map[string]any{
		"type": "after", "id": "large-original", "seconds": 1, "context": value,
	}})))
	original := r.events.Snapshot().Events[0]
	got := collectBoundedJSON(t, func(cursor string) api.ToolResult {
		request := map[string]any{"type": "read", "handle": "event:large-original"}
		if cursor != "" {
			request["cursor"] = cursor
		}
		return r.CallTool(t.Context(), "bot_schedule", encoded(map[string]any{"request": request}))
	})
	if got != string(encoded(original)) {
		t.Fatal("event read changed source")
	}
	f := &largeMessageTasks{message: strings.Repeat("原文<&>", 10000)}
	r.ConfigureTasks(f, nil)
	got = collectBoundedJSON(t, func(cursor string) api.ToolResult {
		return r.CallTool(t.Context(), "bot_tasks", encoded(map[string]any{"request": map[string]any{"type": "read", "task": "owned", "messageId": "original", "cursor": cursor}}))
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
	for _, request := range []map[string]any{{"type": "read", "task": "owned", "messageId": "original"}, {"type": "read", "task": "owned"}, {"type": "observe", "task": "owned"}} {
		out := r.CallTool(t.Context(), "bot_tasks", encoded(map[string]any{"request": request}))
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
		out := r.CallTool(t.Context(), "bot_tasks", json.RawMessage(`{"request":{"type":"observe","task":"original"}}`))
		raw := string(encoded(out.StructuredContent))
		if !out.IsError || !strings.Contains(raw, `"code":"`+tc.code+`"`) || strings.Contains(raw, "finishToken") {
			t.Fatal("incorrect read classification", out)
		}
	}
}

func TestCompletedReadReturnsOneLosslessPageWhenItFits(t *testing.T) {
	r, _, _ := fixture(t)
	f := &largeMessageTasks{message: strings.Repeat("完整结果", 1500)}
	r.ConfigureTasks(f, nil)
	for _, view := range []string{"", "full", "preview"} {
		req := map[string]any{"type": "read", "task": "owned"}
		if view != "" {
			req["view"] = view
		}
		out := r.CallTool(t.Context(), "bot_tasks", encoded(map[string]any{"request": req}))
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
	request := encoded(map[string]any{"request": map[string]any{"type": "read", "task": "owned", "view": "full", "cursor": chunk["nextCursor"]}})
	next := r.CallTool(t.Context(), "bot_tasks", request)
	if next.IsError || next.StructuredContent["data"].(map[string]any)["offset"] != len(str(chunk, "json")) {
		t.Fatal("upgrade restarted a partial full page")
	}
	f.message = "changed"
	if !r.CallTool(t.Context(), "bot_tasks", request).IsError {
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

func TestCompletedReadContinuesOldPreviewAndNewFullCursors(t *testing.T) {
	r, _, _ := fixture(t)
	r.ConfigureTasks(&completedHistory{}, nil)
	for _, prior := range []bool{false, true} {
		raw := collectBoundedJSON(t, func(cursor string) api.ToolResult {
			q := map[string]any{"type": "read", "task": "owned", "limit": 20, "cursor": cursor}
			if prior && cursor == "" {
				q["view"] = "preview" // Reproduce a cursor from the former default.
			}
			return r.CallTool(t.Context(), "bot_tasks", encoded(map[string]any{"request": q}))
		})
		if strings.Contains(raw, "已折叠") != prior || strings.Contains(raw, `"nextOffset":20`) == prior {
			t.Fatal("changed page projection during continuation")
		}
	}
}

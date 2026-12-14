package bot

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestWorkerChunkBudgetAndLegacyCursor(t *testing.T) {
	for _, text := range []string{strings.Repeat("a", 147000) + "END", strings.Repeat("原文😀\"\\<&>\n", 5500)} {
		r, _, _ := fixture(t)
		f := &largeMessageTasks{message: text}
		if err := r.ConfigureTasks(f, nil); err != nil {
			t.Fatal(err)
		}
		call := func(cursor string) api.ToolResult {
			q := map[string]any{"type": "read", "view": "full", "task": "owned", "cursor": cursor}
			return r.CallTool(t.Context(), "bot_tasks", encoded(map[string]any{"request": q}))
		}
		var calls, wire, maxCursor, largest int
		raw := collectBoundedJSON(t, func(cursor string) api.ToolResult {
			out := call(cursor)
			calls++
			wire += len(out.Content[0]["text"])
			largest = max(largest, len(out.Content[0]["text"]))
			maxCursor = max(maxCursor, len(cursor))
			return out
		})
		messages := []api.TaskConversationMessage{{ID: "original", Role: "assistant", Text: text}}
		want := map[string]any{"status": "completed", "messages": messages}
		if raw != string(encoded(want)) {
			t.Fatal("changed full messages")
		}
		t.Logf("data=%d calls=%d text=%d maxPage=%d maxCursor=%d", len(raw), calls, wire, largest, maxCursor)
		if calls > 1+wire/(modelOutputBudget-256) || maxCursor > 50 {
			t.Error("underfilled chunks or verbose cursor")
		}
		offset := 4096
		for !utf8.RuneStart(raw[offset]) {
			offset--
		}
		legacy := interactionToken(interactionFingerprint(want), offset)
		out := call(legacy)
		data, _ := out.StructuredContent["data"].(map[string]any)
		if out.IsError || data["offset"] != offset || str(data, "json") == "" || !strings.HasPrefix(raw[offset:], str(data, "json")) {
			t.Fatal("legacy continuation lost")
		}
	}
}

func TestWorkerChunkCursorFencesIdenticalPageAcrossExecutions(t *testing.T) {
	r, _, _ := fixture(t)
	f := &observedHistory{}
	f.observation.State = api.WorkState{Activity: "idle", ExecutionKey: "one", Task: api.Task{ID: "owned", Status: "completed"}}
	if err := r.ConfigureTasks(f, nil); err != nil {
		t.Fatal(err)
	}
	read := func(cursor string) api.ToolResult {
		q := map[string]any{"type": "read", "view": "full", "task": "owned", "cursor": cursor, "limit": 20}
		return r.CallTool(t.Context(), "bot_tasks", encoded(map[string]any{"request": q}))
	}
	first := read("")
	cursor := str(first.StructuredContent["data"].(map[string]any), "nextCursor")
	if cursor == "" || read(cursor).IsError {
		t.Fatal("no valid continuation")
	}
	f.observation.State.ExecutionKey = "two"
	if stale := read(cursor); !stale.IsError || stale.OnDelivery != nil {
		t.Fatal("continuation crossed executions with identical bytes")
	}
}

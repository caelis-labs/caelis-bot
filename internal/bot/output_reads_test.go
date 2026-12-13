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
		for _, request := range []string{`{"request":{"type":"observe","task":"original"}}`, `{"request":{"type":"observe","task":"original","view":"summary"}}`} {
			out := r.CallTool(t.Context(), "bot_tasks", json.RawMessage(request))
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

type observedHistory struct {
	completedHistory
	observation   api.WorkObservation
	calls, checks int
}

func (f *observedHistory) ReadTaskConversation(ctx context.Context, id string) (api.TaskConversation, error) {
	c, err := f.completedHistory.ReadTaskConversation(ctx, id)
	read := workerread.FromContext(ctx)
	if read.Observed == nil {
		f.reads++
	} else {
		f.checks++
	}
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

func summaryRequest(fingerprint string) string {
	q := map[string]string{"type": "observe", "task": "owned", "view": "summary"}
	if fingerprint != "" {
		q["resultFingerprint"] = fingerprint
	}
	return string(encoded(map[string]any{"request": q}))
}

func TestObserveSummaryAfterTwoFullPagesAvoidsLargeHistory(t *testing.T) {
	r, _, _ := fixture(t)
	state := api.WorkState{Runtime: "codex", ExecutionKey: "execution", Activity: "idle",
		Task: api.Task{ID: "owned", Status: "completed", StatusCurrent: true, Result: strings.Repeat("result", 2500)}}
	f := &observedHistory{observation: api.WorkObservation{State: state, Revision: "native",
		Items: []api.Item{{Text: strings.Repeat("历史", 22000), Details: "tool details"}}}}
	if err := r.ConfigureTasks(f, nil); err != nil {
		t.Fatal(err)
	}
	r.ConfigureWorkerInteractions(&observedInteractions{})
	var fingerprint string
	var readBytes, fullBytes int
	for _, offset := range []int{0, 12} {
		q := map[string]any{"type": "read", "task": "owned", "view": "full", "offset": offset, "limit": 12}
		if offset > 0 {
			q["resultFingerprint"] = fingerprint
		}
		out := invokeCompact(t, r, "bot_tasks", string(encoded(map[string]any{"request": q})))
		readBytes += len(out.Content[0]["text"])
		if offset == 0 {
			fingerprint = str(out.StructuredContent, "resultFingerprint")
		}
		if fingerprint == "" || fingerprint == api.TaskFinishToken(state) || out.StructuredContent["resultFingerprint"] != fingerprint {
			t.Fatal("full pages did not share an opaque result fingerprint")
		}
		data := out.StructuredContent["data"].(map[string]any)
		messages, _ := data["messages"].([]api.TaskConversationMessage)
		if len(messages) != min(12, 21-offset) || data["nextCursor"] != nil || (offset == 0 && data["nextOffset"] != 12) || (offset == 12 && data["nextOffset"] != nil) {
			t.Fatal("expected two complete message pages")
		}
		for i, message := range messages {
			if message.ID != fmt.Sprint(offset+i) || message.Text != strings.Repeat("原", 600) {
				t.Fatal("lost original message")
			}
		}
	}
	out := invokeCompact(t, r, "bot_tasks", summaryRequest(fingerprint))
	data := out.StructuredContent["data"].(map[string]any)
	token := api.TaskFinishToken(state)
	if f.reads != 2 || f.calls != 1 || f.checks != 1 || token == "" || data["finishToken"] != token || data["activity"] != "idle" || out.StructuredContent["resultFingerprint"] != fingerprint || out.OnDelivery != nil {
		t.Fatal("summary did not return the original finish token in one observation")
	}
	raw := out.Content[0]["text"]
	if len(raw) > 1024 || raw != string(encoded(out.StructuredContent)) || data["items"] != nil || data["nextCursor"] != nil || data["encoding"] != nil || strings.Contains(raw, `"result"`) {
		t.Fatal("summary included history or needed continuation")
	}

	// A legacy first page can still be continued explicitly in full view.
	full := collectBoundedJSON(t, func(cursor string) api.ToolResult {
		req := map[string]any{"type": "observe", "task": "owned"}
		if cursor != "" {
			req["view"], req["cursor"] = "full", cursor
		}
		part := r.CallTool(t.Context(), "bot_tasks", encoded(map[string]any{"request": req}))
		fullBytes += len(part.Content[0]["text"])
		return part
	})
	want := map[string]any{"task": state.Task, "items": f.observation.Items, "finishToken": token}
	want["revision"] = interactionFingerprint(want)
	if full != string(encoded(want)) || f.calls-1 <= 30 || f.checks != 1 {
		t.Fatal("expected lossless legacy observation spanning over 30 calls")
	}
	t.Logf("tool text bytes: read %d in %d calls, full observation %d in %d calls (%d reassembled), summary %d in one call with %d host history check", readBytes, f.reads, fullBytes, f.calls-1, len(full), len(raw), f.checks)

	// Neither the transport limit nor JSON escaping of omitted items applies.
	f.observation.Items[0].Details = strings.Repeat("<", taskTransportBudget/6+1)
	if got := invokeCompact(t, r, "bot_tasks", summaryRequest(fingerprint)); got.Content[0]["text"] != raw {
		t.Fatal("oversized item changed the summary")
	}
}

func TestObserveSummaryRequiresSameResultAcrossPages(t *testing.T) {
	r, _, _ := fixture(t)
	f := &observedHistory{}
	v := &f.observation
	v.State = api.WorkState{Runtime: "codex", ExecutionKey: "turn-a", Activity: "idle",
		Task: api.Task{ID: "owned", Status: "completed", StatusCurrent: true, Result: "original"}}
	if err := r.ConfigureTasks(f, nil); err != nil {
		t.Fatal(err)
	}
	first := invokeCompact(t, r, "bot_tasks", `{"request":{"type":"read","task":"owned","view":"full","limit":20}}`)
	fingerprint := str(first.StructuredContent, "resultFingerprint")
	chunk := first.StructuredContent["data"].(map[string]any)
	if fingerprint == "" || chunk["nextCursor"] == nil || chunk["resultFingerprint"] != nil {
		t.Fatal("missing outer fingerprint or changed chunk format")
	}
	page := func() api.ToolResult {
		return r.CallTool(t.Context(), "bot_tasks", encoded(map[string]any{"request": map[string]any{
			"type": "read", "task": "owned", "view": "full", "limit": 20, "cursor": chunk["nextCursor"], "resultFingerprint": fingerprint,
		}}))
	}
	observe := func(expected string) string {
		out := invokeCompact(t, r, "bot_tasks", summaryRequest(expected))
		return str(out.StructuredContent["data"].(map[string]any), "finishToken")
	}
	if observe(fingerprint) != "" {
		t.Fatal("summary issued a token without a question controller")
	}
	r.ConfigureWorkerInteractions(&observedInteractions{})
	v.Revision = "counter advanced"
	if next := page(); next.IsError || next.StructuredContent["resultFingerprint"] != fingerprint || next.StructuredContent["data"].(map[string]any)["sha256"] != chunk["sha256"] {
		t.Fatal("stable continuation lost its original digest")
	}
	if observe("") != "" || f.checks != 0 || f.reads != 2 || observe(fingerprint) != api.TaskFinishToken(v.State) || f.checks != 1 {
		t.Fatal("summary requires the full read fingerprint and ignores the adapter counter")
	}
	for _, change := range []string{"execution", "result"} {
		v.State.ExecutionKey, v.State.Task.Result = "turn-a", "original"
		if change == "execution" {
			v.State.ExecutionKey = "turn-b"
		} else {
			v.State.Task.Result = "revised"
		}
		if next := page(); !next.IsError || !strings.Contains(next.Content[0]["text"], "observation_changed") || next.OnDelivery != nil || observe(fingerprint) != "" {
			t.Fatalf("stale read survived %s change", change)
		}
	}
}

func TestObserveSummaryPreservesInteractionStateAndEligibility(t *testing.T) {
	r, _, _ := fixture(t)
	f := &observedHistory{}
	if err := r.ConfigureTasks(f, nil); err != nil {
		t.Fatal(err)
	}
	r.ConfigureWorkerInteractions(&observedInteractions{pending: 1, uncertain: 1})
	for _, request := range []string{`{"request":{"type":"observe","task":"owned","view":"preview"}}`, `{"request":{"type":"observe","task":"owned","view":"summary","cursor":"full-page"}}`} {
		if !r.CallTool(t.Context(), "bot_tasks", json.RawMessage(request)).IsError || f.calls != 0 {
			t.Fatal("invalid view or cursor reached the owner")
		}
	}
	failure := api.UnknownTaskFailure("codex", "original-turn")
	v := &f.observation
	v.State = api.WorkState{Runtime: "codex", ExecutionKey: "execution", Activity: "idle",
		Task:           api.Task{ID: "owned", Status: "failed", Failure: failure, StatusCurrent: true},
		AsyncQuestions: []api.Item{{ID: "item", AsyncCallID: "private call", AsyncQuestions: []api.AsyncQuestion{{Title: "private question"}}}}}
	v.Approvals = []api.Approval{{Status: "pending", Details: "private details"}, {Status: "resolved", HistoryOnly: true}, {Status: "unknown"}}
	fingerprint := func() string {
		out := invokeCompact(t, r, "bot_tasks", `{"request":{"type":"read","task":"owned","view":"full"}}`)
		return str(out.StructuredContent, "resultFingerprint")
	}
	out := invokeCompact(t, r, "bot_tasks", summaryRequest(fingerprint()))
	data := out.StructuredContent["data"].(map[string]any)
	if data["pendingQuestions"] != 1 || data["unconfirmedAnswers"] != 1 || data["asyncQuestionItems"] != 1 ||
		data["pendingApprovals"] != 1 || data["unconfirmedApprovals"] != 1 || data["finishToken"] != "" {
		t.Fatal("summary lost pending or uncertain interactions")
	}
	if out.StructuredContent["failure"] != failure || strings.Contains(out.Content[0]["text"], "private") {
		t.Fatal("summary lost failure metadata or exposed private interaction data")
	}
	v.Approvals = nil
	if got := invokeCompact(t, r, "bot_tasks", summaryRequest(fingerprint())); got.StructuredContent["data"].(map[string]any)["finishToken"] != "" {
		t.Fatal("uncertain answer alone must block summary finish")
	}
	r.ConfigureWorkerInteractions(&observedInteractions{})
	for _, tc := range []struct {
		status, activity, key string
		stopping              bool
	}{
		{"completed", "active", "execution", false},
		{"working", "idle", "execution", false},
		{"completed", "", "execution", false},
		{"completed", "idle", "", false},
		{"completed", "idle", "execution", true},
		{"failed", "idle", "execution", false},
	} {
		v.State.Task.Status, v.State.Activity, v.State.ExecutionKey, v.State.StopPending = tc.status, tc.activity, tc.key, tc.stopping
		got := invokeCompact(t, r, "bot_tasks", summaryRequest(fingerprint())).StructuredContent["data"].(map[string]any)
		if got["finishToken"] != api.TaskFinishToken(v.State) || got["stopPending"] != tc.stopping || got["activity"] != tc.activity {
			t.Fatalf("changed finish eligibility for %+v", tc)
		}
	}
}

func TestCompletedReadContinuesOldPreviewAndNewFullCursors(t *testing.T) {
	r, _, _ := fixture(t)
	f := &observedHistory{}
	r.ConfigureTasks(f, nil)
	for _, prior := range []bool{false, true} {
		raw := collectBoundedJSON(t, func(cursor string) api.ToolResult {
			// Reproduce a pre-upgrade cursor, then continue without echoing
			// any new metadata once the host can identify the execution.
			f.observation.State = api.WorkState{}
			if cursor != "" {
				f.observation.State = api.WorkState{Activity: "idle", ExecutionKey: "turn", Task: api.Task{ID: "owned", Status: "completed"}}
			}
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

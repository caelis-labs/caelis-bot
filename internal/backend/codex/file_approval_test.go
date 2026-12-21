package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

func TestWorkerFileApprovalUsesOriginalPreviewAndOffer(t *testing.T) {
	s, f, _, manager := taskPair(t)
	sendSynthetic(t, s, "file-parent")
	task := newTask(t, manager, "file-worker")
	thread, turn := workerNativeTarget(t, s, task.ID)
	diff := strings.Repeat("x", 64<<10-len("+END")) + "+END"
	item := nativeItem{ID: "edit", Type: "fileChange", Status: "inProgress", Changes: []nativeChange{
		{Path: "one", Diff: "+first", Kind: raw(map[string]string{"type": "delete"})},
		{Path: "two", Diff: diff, Kind: raw(map[string]string{"type": "add"})},
	}}
	f.emit(wireMessage{Method: "item/started", Params: raw(map[string]any{"threadId": thread, "turnId": turn, "item": item})})
	request := map[string]any{"threadId": thread, "turnId": turn, "itemId": item.ID, "availableDecisions": []string{"decline", "accept"}}
	f.emit(wireMessage{ID: raw(88), Method: "item/fileChange/requestApproval", Params: raw(request)})
	a := awaitState(t, s, func(v api.Snapshot) bool { return len(v.Approvals) == 1 }).Approvals[0]
	if a.Owner != "task" || a.TaskID != task.ID || a.Details != "【删除】one\n+first\n【新增】two\n"+diff+"\n" || a.WorkerRestriction() != "" || !a.GuardianEligible() || !textchannel.ChannelActionable(a) {
		t.Fatalf("wrong Worker or incomplete native preview: task=%t bytes=%d omitted=%t restriction=%q", a.TaskID == task.ID, len(a.Details), a.DiffOmitted, a.WorkerRestriction())
	}
	if len(a.Choices) != 2 || a.Choices[0].ID != "decline" || a.Choices[1].ID != "accept" {
		t.Fatalf("offer changed: %+v", a.Choices)
	}
	observation, err := s.ObserveWork(t.Context(), task.ID)
	if err != nil || len(observation.Approvals) != 1 || observation.Approvals[0].ID != a.ID || observation.Approvals[0].Details != a.Details {
		t.Fatal("original approval missing from Worker observation", err)
	}
	if !slices.ContainsFunc(observation.Items, func(i api.Item) bool {
		return i.WorkerTool != nil && len(i.WorkerTool.Diffs) == 2 && i.WorkerTool.Diffs[1].Truncated
	}) {
		t.Fatal("Worker timeline must retain its independent preview budget")
	}
	if err := s.Decide(t.Context(), api.Decision{ID: a.ID, Choice: "acceptForSession"}); err == nil {
		t.Fatal("invented session grant")
	}
	in := api.WorkDecision{TaskID: task.ID, RequestID: "original-file-decision", Decision: api.Decision{ID: a.ID, Choice: "accept"}}
	if err := s.DecideWork(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	select {
	case reply := <-f.answers:
		if string(reply.ID) != "88" || string(reply.Result) != `{"decision":"accept"}` {
			t.Fatal("wrong native decision", string(reply.ID), string(reply.Result))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing native response")
	}
	if a := s.Snapshot().Approvals[0]; a.Status != "sent" || a.Resolution != nil {
		t.Fatal("write treated as resolution")
	}
	f.emit(wireMessage{Method: "serverRequest/resolved", Params: raw(map[string]any{"threadId": thread, "requestId": 88})})
	resolved := awaitState(t, s, func(v api.Snapshot) bool { return len(v.Approvals) > 0 && v.Approvals[0].Status == "resolved" }).Approvals[0]
	if resolved.Resolution == nil || resolved.Resolution.ChoiceID != "accept" || resolved.Resolution.Outcome != "allowed" {
		t.Fatal(resolved.Resolution)
	}
	receipt, err := s.ReadWorkOperation(t.Context(), api.WorkOperationQuery{TaskID: task.ID, RequestID: in.RequestID, Kind: "decision", Fingerprint: api.WorkFingerprint(in)})
	if err != nil || receipt.Outcome != "accepted" {
		t.Fatal("original receipt", receipt, err)
	}
	if err := s.DecideWork(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	select {
	case <-f.answers:
		t.Fatal("duplicate native decision")
	default:
	}
}

func TestFileApprovalPreviewIsolation(t *testing.T) {
	s, f, _, manager := taskPair(t)
	sendSynthetic(t, s, "file-scope")
	task := newTask(t, manager, "worker-scope")
	thread, turn := workerNativeTarget(t, s, task.ID)
	other, _ := workerNativeTarget(t, s, newTask(t, manager, "second-worker").ID)
	update := raw(map[string]string{"type": "update"})
	full := []nativeChange{{Path: "worker", Diff: "+only this Worker", Kind: update}}
	for i, tc := range []struct {
		name, source, run string
		changes           []nativeChange
	}{
		{"missing", "", "", nil},
		{"resident", "thread-native", turn, full},
		{"other worker", other, turn, full},
		{"other turn", thread, "other-run", full},
		{"other item", thread, turn, full},
		{"completed", thread, turn, full},
		{"no path", thread, turn, []nativeChange{{Diff: "+content", Kind: update}}},
		{"no kind", thread, turn, []nativeChange{{Path: "untagged", Diff: "+content"}}},
		{"bad move", thread, turn, []nativeChange{{Path: "original", Kind: json.RawMessage(`{"type":"update","move_path":""}`), Diff: "+content"}}},
		{"partial", thread, turn, []nativeChange{full[0], {Path: "missing", Kind: update}}},
		{"oversize", thread, turn, []nativeChange{full[0], {Path: "too-big", Diff: strings.Repeat("x", 64<<10+1), Kind: update}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := fmt.Sprintf("file-%d", i)
			if tc.source != "" {
				item := nativeItem{Type: "fileChange", ID: id, Changes: tc.changes}
				if tc.name == "other item" {
					item.ID += "-other"
				}
				params := raw(map[string]any{"threadId": tc.source, "turnId": tc.run, "item": item})
				f.emit(wireMessage{Method: "item/started", Params: params})
				if tc.name == "completed" {
					f.emit(wireMessage{Method: "item/completed", Params: params})
				}
			}
			f.emit(wireMessage{ID: raw(100 + i), Method: "item/fileChange/requestApproval", Params: raw(map[string]string{"threadId": thread, "turnId": turn, "itemId": id})})
			a := awaitState(t, s, func(v api.Snapshot) bool { return len(v.Approvals) > i }).Approvals[i]
			if !a.DiffOmitted || a.WorkerRestriction() != "incomplete_request" || a.GuardianEligible() || textchannel.ChannelActionable(a) || a.TaskID != task.ID {
				t.Fatalf("unsafe preview: %d bytes, omitted=%v restriction=%q", len(a.Details), a.DiffOmitted, a.WorkerRestriction())
			}
			if tc.name != "partial" && tc.name != "oversize" && strings.Contains(a.Details, "+only this Worker") {
				t.Fatal("unrelated file disclosed")
			}
			store, err := textchannel.Open(t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			card, short, err := store.Card(a)
			if err != nil || short != "" || strings.Contains(card, "/approve") || !strings.Contains(card, "桌面") || len(store.NativeButtons(a)) != 0 || strings.Contains(card, "+content") {
				t.Fatal("incomplete review got a mobile control", err)
			}
		})
	}
}

func TestWorkerFileApprovalRespectsExplicitDecisionCatalog(t *testing.T) {
	s, f, _, manager := taskPair(t)
	sendSynthetic(t, s, "file-offer-parent")
	thread, turn := workerNativeTarget(t, s, newTask(t, manager, "worker-offer").ID)
	for i, tc := range []struct {
		name  string
		offer any
		want  []string
	}{
		{"protocol default", nil, []string{"accept", "acceptForSession", "decline", "cancel"}},
		{"null", nil, nil},
		{"empty", []string{}, nil},
		{"decline only", []string{"decline"}, []string{"decline"}},
		{"unsupported", []any{"future", map[string]string{"rule": "edit"}}, nil},
		{"subset", []string{"cancel", "acceptForSession", "cancel"}, []string{"cancel", "acceptForSession"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := fmt.Sprintf("edit-%d", i)
			item := nativeItem{ID: id, Type: "fileChange", Changes: []nativeChange{{Path: "notes.txt", Diff: "+new", Kind: raw(map[string]string{"type": "add"})}}}
			f.emit(wireMessage{Method: "item/started", Params: raw(map[string]any{"threadId": thread, "turnId": turn, "item": item})})
			params := map[string]any{"threadId": thread, "turnId": turn, "itemId": id}
			if tc.name != "protocol default" {
				params["availableDecisions"] = tc.offer
			}
			f.emit(wireMessage{ID: raw(301 + i), Method: "item/fileChange/requestApproval", Params: raw(params)})
			a := awaitState(t, s, func(v api.Snapshot) bool { return len(v.Approvals) > i }).Approvals[i]
			var ids []string
			for _, choice := range a.Choices {
				ids = append(ids, choice.ID)
			}
			if !a.FileChange || !slices.Equal(ids, tc.want) || textchannel.ChannelActionable(a) != (len(tc.want) > 0) {
				t.Fatalf("choices %v want %v", ids, tc.want)
			}
			if !slices.Contains(tc.want, "accept") && s.Decide(t.Context(), api.Decision{ID: a.ID, Choice: "accept"}) == nil {
				t.Fatal("unoffered allow")
			}
		})
	}
}

func TestFileApprovalBindsOperationToEachPath(t *testing.T) {
	const content = "原文\n"
	approval := func(kind string) api.Approval {
		p := prompt{view: api.Approval{ID: "same", Status: "pending"}, choices: make(map[string]any)}
		preview := fileChangePreview([]nativeChange{{Path: "a.md", Kind: json.RawMessage(kind), Diff: content}})
		p.projectFileApproval(preview, "", []json.RawMessage{raw("accept")})
		return p.view
	}
	add := approval(`{"type":"add"}`)
	store, err := textchannel.Open(t.TempDir(), func(context.Context, api.Decision) error {
		t.Fatal("old add button approved another operation")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Card(add); err != nil {
		t.Fatal(err)
	}
	if err := store.BindCard("telegram", "chat", "1", add); err != nil {
		t.Fatal(err)
	}
	buttons := store.NativeButtons(add)
	if len(buttons) != 1 || !store.ConfirmedCard("telegram", "chat", "1", add) {
		t.Fatal("missing original button")
	}
	for _, tc := range []struct{ kind, heading string }{
		{`{"type":"delete"}`, "【删除】a.md"},
		{`{"type":"update"}`, "【修改】a.md"},
		{`{"type":"update","move_path":null}`, "【修改】a.md"},
		{`{"type":"update","move_path":"docs/新 名.md"}`, "【修改并移动】源文件 a.md\n目标文件 docs/新 名.md"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			changed := approval(tc.kind)
			if changed.DiffOmitted || changed.Details != tc.heading+"\n"+content+"\n" || !textchannel.ChannelActionable(changed) {
				t.Fatalf("operation or exact contents missing: %q", changed.Details)
			}
			if store.ConfirmedCard("telegram", "chat", "1", changed) || len(store.NativeButtons(changed)) != 0 {
				t.Fatal("changed operation inherited the add preview")
			}
			store.HandleNativeButton(t.Context(), textchannel.Inbound{Channel: "telegram", Conversation: "chat", ID: t.Name()}, buttons[0], api.Snapshot{Approvals: []api.Approval{changed}})
		})
	}
}

func TestFileApprovalAmbiguousChangeRequiresDesktop(t *testing.T) {
	for _, kind := range []string{
		"", "null", `"delete"`, `{}`, `{"type":"replace"}`, `{"type":"add","type":"delete"}`,
		`{"type":"update","move_path":""}`, `{"type":"update","move_path":false}`,
		`{"type":"update","movePath":"new"}`, `{"type":"delete","move_path":"new"}`,
		`{"type":"update","move_path":"bad\npath"}`,
	} {
		t.Run(kind, func(t *testing.T) {
			got := fileChangePreview([]nativeChange{
				{Path: "a", Kind: json.RawMessage(`{"type":"add"}`), Diff: "+x"},
				{Path: "b", Kind: json.RawMessage(kind), Diff: "@@ -1 +1 @@\n-before\n+after"},
			})
			if got.complete {
				t.Fatal("ambiguous operation allowed in a mixed request")
			}
		})
	}
}

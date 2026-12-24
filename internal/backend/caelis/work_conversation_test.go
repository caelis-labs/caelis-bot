package caelis

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/tasks"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

func workerHistoryFrames(w http.ResponseWriter, events []wire.Envelope, before string) {
	workerHistoryControllerFrames(w, events, before, "")
}

func workerHistoryControllerFrames(w http.ResponseWriter, events []wire.Envelope, before string, controller wire.ControllerKind) {
	w.Header().Set("Content-Type", "text/event-stream")
	write := func(name string, value any) {
		b, _ := json.Marshal(value)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, b)
	}
	write("caelis.control.bootstrap", wire.SessionState{Controller: wire.ControllerBinding{Kind: controller}, SessionId: "work", ProtocolVersion: 1, ApiVersion: "v1", EnvelopeVersion: "caelis.control.envelope/v1"})
	write("caelis.control.delivery", wire.SessionFeedDelivery{Kind: "replace_begin", Source: "replacement", SnapshotId: pointer("history")})
	write("caelis.control.delivery", wire.SessionFeedDelivery{Kind: "replace_page", Source: "replacement", SnapshotId: pointer("history"), Events: events})
	write("caelis.control.delivery", wire.SessionFeedDelivery{Kind: "replace_end", Source: "replacement", SnapshotId: pointer("history"), Page: pointer(1)})
	write("caelis.control.delivery", wire.SessionFeedDelivery{Kind: "sync", Source: "exact", HistoryBefore: pointer(before)})
}

func workerHistoryMessage(id, turn, kind, text string, final bool) wire.Envelope {
	b, _ := json.Marshal(map[string]any{"sessionUpdate": kind, "content": map[string]string{"type": "text", "text": text}})
	return wire.Envelope{Kind: "session/update", EventId: pointer(id), TurnId: pointer(turn), Final: pointer(final), Update: pointer(json.RawMessage(b))}
}

func TestWorkerConversationReadsNativePagesWithoutConsuming(t *testing.T) {
	requests := 0
	start := time.Unix(100, 0)
	tool := json.RawMessage(`{"sessionUpdate":"tool_call","toolCallId":"call","kind":"execute","title":"Fixture check","status":"completed"}`)
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || !strings.HasSuffix(r.URL.Path, "/sessions/work/reconnect") || r.URL.Query().Get("history_turns") != "64" {
			t.Errorf("worker read changed native state: %s %s", r.Method, r.URL)
		}
		requests++
		if r.URL.Query().Get("history_before") == "" {
			workerHistoryFrames(w, []wire.Envelope{
				workerHistoryMessage("u2", "t2", "user_message_chunk", "second", true),
				workerHistoryMessage("a2", "t2", "agent_message_chunk", "completed progress", true),
				workerHistoryMessage("a2b", "t2", "agent_message_chunk", "second progress", true),
				workerHistoryMessage("a3", "t3", "agent_message_chunk", "unfinished", false),
			}, "older")
		} else {
			workerHistoryFrames(w, []wire.Envelope{
				{Kind: "caelis/lifecycle", TurnId: pointer("t1"), OccurredAt: &start, Lifecycle: &wire.LifecycleEvent{State: "started"}},
				workerHistoryMessage("u1", "t1", "user_message_chunk", "first", true),
				{Kind: "session/update", EventId: pointer("tool1"), TurnId: pointer("t1"), Update: &tool},
				workerHistoryMessage("a1", "t1", "agent_message_chunk", "first answer", true),
				{Kind: "caelis/lifecycle", TurnId: pointer("t1"), OccurredAt: pointer(start.Add(86 * time.Second)), Lifecycle: &wire.LifecycleEvent{State: "completed"}},
			}, "")
		}
	})
	s.state.Workers["task"] = worker{Task: api.Task{ID: "task", Status: "working"}, Binding: wire.SessionBinding{SessionId: "work"}}
	messages, err := s.ReadWorkConversation(t.Context(), "task")
	if err != nil || requests != 2 || len(messages) != 5 || messages[0].Role != "user" || messages[0].Text != "first" || messages[3].Text != "completed progress" || messages[4].Text != "second progress" || messages[3].ID == messages[4].ID {
		t.Fatal("native FIFO history projection", messages, requests, err)
	}
	ctx := workerread.WithHistory(t.Context())
	again, err := s.ReadWorkConversation(ctx, "task")
	h := workerread.History(ctx)
	if err != nil || requests != 4 || !reflect.DeepEqual(again, messages) || len(h.Items) != 7 ||
		h.Items[0].HistoryID != messages[0].ID || h.Items[1].ID != "t1/activity/call" ||
		h.Items[1].WorkerTool == nil || h.Items[2].HistoryID != messages[1].ID || h.Items[2].WorkerPhase != "final_answer" ||
		len(h.ElapsedMS) != 1 || h.ElapsedMS["t1"] != 86_000 {
		t.Fatal("native history pages did not preserve order, activity identity or elapsed time")
	}
	if _, err := s.ReadWorkConversation(t.Context(), "other"); err == nil {
		t.Fatal("foreign worker history was readable")
	}
}

func TestWorkerConversationRejectsUnreadableNativeHistory(t *testing.T) {
	s := fixtureSession(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	s.state.Workers["task"] = worker{Task: api.Task{ID: "task"}, Binding: wire.SessionBinding{SessionId: "work"}}
	if messages, err := s.ReadWorkConversation(t.Context(), "task"); err == nil || messages != nil {
		t.Fatal("unreadable native history became empty success", messages, err)
	}
}

// Core may omit the optional active flag on a terminal native run. Exercise
// the manager's state read before history, not only the transcript reader.
func TestTerminalWorkerConversationReadPath(t *testing.T) {
	for _, unreadable := range []bool{false, true} {
		t.Run(fmt.Sprint(unreadable), func(t *testing.T) {
			states, histories := 0, 0
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" {
					t.Errorf("history read mutated the original owner: %s", r.Method)
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}
				switch r.URL.Path {
				case "/api/control/v1/sessions/work/state":
					states++
					writeFixture(w, wire.SessionState{SessionId: "work", Run: wire.RunState{Status: pointer("completed"), TurnId: pointer("t2")}})
				case "/api/control/v1/sessions/work/reconnect":
					histories++
					if unreadable {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					if r.URL.Query().Get("history_before") == "" {
						// Native chunks have messageId but no final flag; the
						// native lifecycle completes the final assistant message.
						message := workerHistoryMessage("", "t2", "agent_message_chunk", "final answer", false)
						var update map[string]any
						_ = json.Unmarshal(*message.Update, &update)
						update["messageId"] = "native-final"
						body, _ := json.Marshal(update)
						message.Update = pointer(json.RawMessage(body))
						workerHistoryFrames(w, []wire.Envelope{message, {Kind: "caelis/lifecycle", TurnId: pointer("t2"), Lifecycle: &wire.LifecycleEvent{State: "completed"}}}, "older")
					} else if r.URL.Query().Get("history_before") == "older" {
						workerHistoryFrames(w, []wire.Envelope{workerHistoryMessage("u1", "t1", "user_message_chunk", "original question", true)}, "")
					} else {
						t.Error("unexpected history boundary")
					}
				default:
					t.Errorf("read left original owner: %s", r.URL.Path)
				}
			})
			s.state.Workers["task"] = worker{Native: true, Task: api.Task{ID: "task", Status: "pending", Outcome: "accepted"}, Binding: wire.SessionBinding{SessionId: "work"}, PromptID: "original-prompt"}
			root := t.TempDir()
			m, err := tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "caelis", s, s, s.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			first, err := m.ReadTaskConversation(t.Context(), "task")
			if unreadable {
				if err == nil || first.Messages != nil || histories != 1 {
					t.Fatal("completed state hid a real history failure", err, histories)
				}
				return
			}
			if err != nil || first.Status != "completed" || len(first.Messages) != 2 || first.Messages[1].Text != "final answer" {
				t.Fatal("terminal original history was unreadable", err, len(first.Messages))
			}
			// Reopen the local coordinator and reconnect to the same native
			// session: neither task nor message identities may be replaced.
			m, err = tasks.Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "caelis", s, s, s.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			second, err := m.ReadTaskConversation(t.Context(), "task")
			if err != nil || !reflect.DeepEqual(first, second) || states != 2 || histories != 4 || s.state.Workers["task"].PromptID != "original-prompt" || len(s.state.Workers) != 1 {
				t.Fatal("read/reconnect changed original identities", err, states, histories)
			}
			read := &workerread.Scope{ResultOnly: true}
			result, err := m.ReadTaskConversation(workerread.WithScope(t.Context(), read), "task")
			if err != nil || read.ResultFingerprint == "" || !reflect.DeepEqual(result.Messages, first.Messages[1:]) || result.History != nil {
				t.Fatal("reopened Worker did not verify the original terminal turn", result, err)
			}
		})
	}
}

func TestWorkerConversationAcceptsExactPageCursorsAndRejectsMismatchedSSEID(t *testing.T) {
	for _, mismatch := range []bool{false, true} {
		t.Run(fmt.Sprint(mismatch), func(t *testing.T) {
			s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				b, _ := json.Marshal(wire.SessionState{SessionId: "work", ProtocolVersion: 1, ApiVersion: "v1", EnvelopeVersion: "caelis.control.envelope/v1"})
				fmt.Fprintf(w, "event: caelis.control.bootstrap\ndata: %s\n\n", b)
				for i, event := range []wire.Envelope{workerHistoryMessage("u", "t", "user_message_chunk", "question", true), workerHistoryMessage("a", "t", "agent_message_chunk", "answer", true)} {
					cursor := fmt.Sprint(i + 1)
					id := cursor
					if mismatch {
						id = "wrong"
					}
					b, _ = json.Marshal(wire.SessionFeedDelivery{Kind: "append_page", Source: "exact", NextCursor: &cursor, Events: []wire.Envelope{event}})
					fmt.Fprintf(w, "id: %s\nevent: caelis.control.delivery\ndata: %s\n\n", id, b)
				}
				b, _ = json.Marshal(wire.SessionFeedDelivery{Kind: "sync", Source: "exact", NextCursor: pointer("2")})
				fmt.Fprintf(w, "id: 2\nevent: caelis.control.delivery\ndata: %s\n\n", b)
			})
			s.state.Workers["task"] = worker{Task: api.Task{ID: "task"}, Binding: wire.SessionBinding{SessionId: "work"}}
			messages, err := s.ReadWorkConversation(t.Context(), "task")
			if mismatch {
				if err == nil || messages != nil {
					t.Fatal("mismatched cursor accepted")
				}
				return
			}
			if err != nil || len(messages) != 2 || messages[1].Text != "answer" {
				t.Fatal("exact native pages unreadable", err, len(messages))
			}
		})
	}
}

func TestWorkerConversationDeduplicatesNativeProjections(t *testing.T) {
	first := workerHistoryMessage("native-event", "turn", "agent_message_chunk", "first ", false)
	last := workerHistoryMessage("native-event", "turn", "agent_message_chunk", "second", true)
	for _, message := range []*wire.Envelope{&first, &last} {
		var update map[string]any
		_ = json.Unmarshal(*message.Update, &update)
		update["messageId"] = "same-native-message"
		data, _ := json.Marshal(update)
		message.Update = pointer(json.RawMessage(data))
	}
	first.ProjectionId = pointer("projection-a")
	last.ProjectionId = pointer("projection-b")
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		workerHistoryFrames(w, []wire.Envelope{first, first, last, last}, "")
	})
	s.state.Workers["task"] = worker{Task: api.Task{ID: "task"}, Binding: wire.SessionBinding{SessionId: "work"}}
	rows, err := s.ReadWorkConversation(t.Context(), "task")
	if err != nil || len(rows) != 1 || rows[0].Text != "first second" {
		t.Fatal("native projection replay changed message bytes", rows, err)
	}
}

func TestWorkerConversationRejectsSplitTurnsAndChangedOwner(t *testing.T) {
	for _, mode := range []string{"split-turn", "generation", "session", "instance"} {
		t.Run(mode, func(t *testing.T) {
			var s *Session
			s = fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
				if mode == "split-turn" {
					if r.URL.Query().Get("history_before") == "" {
						workerHistoryFrames(w, []wire.Envelope{workerHistoryMessage("tail", "turn", "agent_message_chunk", "suffix", true)}, "older")
					} else {
						workerHistoryFrames(w, []wire.Envelope{workerHistoryMessage("head", "turn", "agent_message_chunk", "prefix", false)}, "")
					}
					return
				}
				s.mu.Lock()
				switch mode {
				case "generation":
					s.generation++
				case "instance":
					s.state.InstanceID = "changed-instance"
				case "session":
					record := s.state.Workers["task"]
					record.Binding.SessionId = "changed-session"
					s.state.Workers["task"] = record
				}
				s.mu.Unlock()
				workerHistoryFrames(w, []wire.Envelope{workerHistoryMessage("native", "turn", "agent_message_chunk", "original owner output", true)}, "")
			})
			s.state.Workers["task"] = worker{Task: api.Task{ID: "task"}, Binding: wire.SessionBinding{SessionId: "work"}}
			rows, err := s.ReadWorkConversation(t.Context(), "task")
			if err == nil || rows != nil {
				t.Fatal("unsafe native history became a partial success", rows, err)
			}
		})
	}
}

func TestWorkerHistoryPageUsesCaelisNativeCursorAndRetainsText(t *testing.T) {
	reads := 0
	longText := strings.Repeat("Caelis 原始正文。", 16000)
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		reads++
		q := r.URL.Query()
		if r.Method != "GET" || q.Get("history_turns") != "8" {
			t.Errorf("unexpected native read %s %s", r.Method, r.URL)
		}
		if q.Get("history_before") == "" {
			workerHistoryFrames(w, []wire.Envelope{
				workerHistoryMessage("u2", "turn2", "user_message_chunk", "newest "+longText, true),
				workerHistoryMessage("a2", "turn2", "agent_message_chunk", longText+" newest end", true),
			}, "original-older")
		} else {
			if q.Get("history_before") != "original-older" {
				t.Error("native cursor was altered")
			}
			workerHistoryFrames(w, []wire.Envelope{
				workerHistoryMessage("u1", "turn1", "user_message_chunk", "first "+longText, true),
				workerHistoryMessage("a1", "turn1", "agent_message_chunk", longText+" first end", true),
			}, "")
		}
	})
	s.state.Workers["task"] = worker{Task: api.Task{ID: "task", Status: "completed"}, Binding: wire.SessionBinding{SessionId: "work"}}
	for _, cursor := range []string{"", "original-older"} {
		ctx := workerread.WithPage(t.Context(), cursor)
		messages, err := s.ReadWorkConversation(ctx, "task")
		page := workerread.History(ctx)
		if err != nil || len(messages) != 0 || !page.Paged || len(page.Items) != 2 {
			t.Fatal("original Caelis page unavailable", cursor, err)
		}
		prefix, next := "newest", "original-older"
		if cursor != "" {
			prefix, next = "first", ""
		}
		if page.Before != next || page.Items[0].Text != prefix+" "+longText || page.Items[1].Text != longText+" "+prefix+" end" {
			t.Fatal("original Caelis page clipped or reordered text", cursor)
		}
	}
	if reads != 2 {
		t.Fatal("history read traversed unrequested pages", reads)
	}
}

func TestWorkerConversationFinalSegmentNeedsCompletedLifecycle(t *testing.T) {
	transcript := newWorkerTranscript("s")
	tool := json.RawMessage(`{"sessionUpdate":"tool_call","toolCallId":"call"}`)
	for _, event := range []wire.Envelope{
		workerHistoryMessage("p", "t", "agent_message_chunk", "progress", true),
		{Kind: "session/update", TurnId: pointer("t"), Update: &tool},
		workerHistoryMessage("a", "t", "agent_message_chunk", "part one", true),
		workerHistoryMessage("b", "t", "agent_message_chunk", "part two", true),
	} {
		if err := transcript.apply(event); err != nil {
			t.Fatal(err)
		}
	}
	if len(transcript.Final) != 0 {
		t.Fatal("closed bubbles became a result")
	}
	if err := transcript.apply(wire.Envelope{Kind: "caelis/lifecycle", TurnId: pointer("t"), Lifecycle: &wire.LifecycleEvent{State: "completed"}}); err != nil {
		t.Fatal(err)
	}
	items := transcript.current()
	if len(items) != 3 || items[0].WorkerPhase != "" || items[1].WorkerPhase != "final_answer" || items[2].WorkerPhase != "final_answer" {
		t.Fatal(items)
	}
}

func TestWorkerFilesRequireCompletedOwnedCitations(t *testing.T) {
	root, err := api.ResolveTaskWorkspace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"report.txt", "image.png", "unpublished.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("payload"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const untrusted = "[unpublished](unpublished.txt)"
	const reply = "[report](report.txt) [same](./report.txt) ![picture](image.png) [outside](../other.txt)"
	events := []wire.Envelope{
		workerHistoryMessage("u", "turn", "user_message_chunk", untrusted, true),
		workerHistoryMessage("a", "turn", "agent_message_chunk", reply, true),
		workerHistoryMessage("pending", "next", "agent_message_chunk", untrusted, false),
	}
	s := fixtureSession(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || !strings.HasSuffix(r.URL.Path, "/work/reconnect") {
			t.Error("unexpected request", r.Method, r.URL.Path)
		}
		workerHistoryFrames(w, events, "")
	})
	w := worker{Native: true, Task: api.Task{ID: "task", Workspace: root}, Binding: wire.SessionBinding{SessionId: "work"}}
	s.state.Workers["task"] = w
	ctx := workerread.WithHistory(t.Context())
	messages, err := s.ReadWorkConversation(ctx, "task")
	rows := workerread.History(ctx).Items
	if err != nil || len(messages) != 2 || len(rows) != 3 || len(messages[0].Artifacts) != 0 || len(rows[2].Artifacts) != 0 {
		t.Fatal("only completed replies may deliver files", messages, rows, err)
	}
	answer := messages[1]
	if len(answer.Artifacts) != 2 || len(answer.Links) != 3 || answer.Links[2].Image == nil || !reflect.DeepEqual(answer.Links, rows[1].Links) || !reflect.DeepEqual(answer.Artifacts, rows[1].Artifacts) {
		t.Fatal("file links changed between history and workbench", answer)
	}
	id := answer.Artifacts[0].ID
	file, err := s.ReadWorkFile(t.Context(), "task", id)
	if err != nil || file.Name != "report.txt" || string(file.Data) != "payload" {
		t.Fatal(file, err)
	}
	hidden, _, _ := w.fileCitations(untrusted)
	if _, err := s.ReadWorkFile(t.Context(), "task", hidden[0].ID); err == nil {
		t.Fatal("read file cited only by user and pending assistant")
	}
	w.Task.ID = "other"
	s.state.Workers["other"] = w
	if _, err := s.ReadWorkFile(t.Context(), "other", id); err == nil {
		t.Fatal("another task inherited the file")
	}
	path := filepath.Join(root, "report.txt")
	if err := os.Truncate(path, api.MaxWorkFileBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadWorkFile(t.Context(), "task", id); err == nil {
		t.Fatal("read oversized replacement")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Skip("symlinks unavailable", err)
	}
	if _, err := s.ReadWorkFile(t.Context(), "task", id); err == nil {
		t.Fatal("read replaced link outside workspace")
	}
}

func TestCompletedTurnWithoutFinalReplyKeepsVerifiedFalseAndExplainsDenial(t *testing.T) {
	for _, tc := range []struct {
		name      string
		events    []wire.Envelope
		wantVer   bool
		wantRej   string
		wantInMsg string
	}{
		{
			name: "denied approval review without final reply",
			events: []wire.Envelope{
				workerHistoryMessage("u1", "turn", "user_message_chunk", "run command", true),
				workerHistoryMessage("p1", "turn", "agent_message_chunk", "Running command now.", true),
				{Kind: "session/update", EventId: pointer("t1"), TurnId: pointer("turn"), Update: pointer(json.RawMessage(`{"sessionUpdate":"tool_call","toolCallId":"cmd","kind":"execute","name":"RunCommand","title":"RunCommand rm -rf /tmp/x","status":"in_progress"}`))},
				{Kind: "caelis/approval_review", EventId: pointer("rev1"), SessionId: pointer("work"), TurnId: pointer("turn"), ApprovalRequestId: pointer("req1"), Delivery: wire.Delivery{Mode: wire.DeliveryModeMirror}, ApprovalReview: &wire.ApprovalReview{Status: pointer("denied"), ToolCallId: pointer("cmd"), ToolName: pointer("RunCommand")}},
				{Kind: "session/update", EventId: pointer("t2"), TurnId: pointer("turn"), Update: pointer(json.RawMessage(`{"sessionUpdate":"tool_call_update","toolCallId":"cmd","status":"failed"}`))},
				{Kind: "caelis/lifecycle", EventId: pointer("l1"), TurnId: pointer("turn"), Lifecycle: &wire.LifecycleEvent{State: "completed"}},
			},
			wantVer:   false,
			wantRej:   "approval_denied",
			wantInMsg: "denied",
		},
		{
			name: "declined tool without final reply",
			events: []wire.Envelope{
				workerHistoryMessage("u1", "turn", "user_message_chunk", "run command", true),
				{Kind: "session/update", EventId: pointer("t1"), TurnId: pointer("turn"), Update: pointer(json.RawMessage(`{"sessionUpdate":"tool_call","toolCallId":"cmd","kind":"execute","status":"declined"}`))},
				{Kind: "caelis/lifecycle", EventId: pointer("l1"), TurnId: pointer("turn"), Lifecycle: &wire.LifecycleEvent{State: "completed"}},
			},
			wantVer:   false,
			wantRej:   "action_declined",
			wantInMsg: "declined",
		},
		{
			name: "no final reply and no refusal stays generic unverified",
			events: []wire.Envelope{
				workerHistoryMessage("u1", "turn", "user_message_chunk", "run command", true),
				{Kind: "session/update", EventId: pointer("t1"), TurnId: pointer("turn"), Update: pointer(json.RawMessage(`{"sessionUpdate":"tool_call","toolCallId":"cmd","kind":"execute","status":"completed"}`))},
				{Kind: "caelis/lifecycle", EventId: pointer("l1"), TurnId: pointer("turn"), Lifecycle: &wire.LifecycleEvent{State: "completed"}},
			},
			wantVer:   false,
			wantRej:   "",
			wantInMsg: "No verified deliverable for this execution.",
		},
		{
			name: "denied review followed by final reply still verifies final reply",
			events: []wire.Envelope{
				workerHistoryMessage("u1", "turn", "user_message_chunk", "run command", true),
				{Kind: "caelis/approval_review", EventId: pointer("rev1"), SessionId: pointer("work"), TurnId: pointer("turn"), ApprovalRequestId: pointer("req1"), Delivery: wire.Delivery{Mode: wire.DeliveryModeMirror}, ApprovalReview: &wire.ApprovalReview{Status: pointer("denied"), ToolCallId: pointer("cmd"), ToolName: pointer("RunCommand")}},
				{Kind: "session/update", EventId: pointer("t1"), TurnId: pointer("turn"), Update: pointer(json.RawMessage(`{"sessionUpdate":"tool_call","toolCallId":"cmd","kind":"execute","status":"failed"}`))},
				workerHistoryMessage("a1", "turn", "agent_message_chunk", "Stopped because the action was denied.", true),
				{Kind: "caelis/lifecycle", EventId: pointer("l1"), TurnId: pointer("turn"), Lifecycle: &wire.LifecycleEvent{State: "completed"}},
			},
			wantVer: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			head := wire.SessionState{SessionId: "work", Run: wire.RunState{Active: pointer(false), Status: pointer("completed"), TurnId: pointer("turn")}}
			s := inMemorySession(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/control/v1/sessions/work/state":
					writeFixture(w, head)
				case "/api/control/v1/sessions/work/reconnect":
					workerHistoryControllerFrames(w, tc.events, "", wire.ControllerKindKernel)
				default:
					http.NotFound(w, r)
				}
			})
			addServiceWorker(s, "task", "work", head)
			w := s.state.Workers["task"]
			w.Activity = "idle"
			w.PromptID = "p"
			s.state.Workers["task"] = w
			s.state.Operations["p"] = journal{Path: "/sessions/work/prompt", Outcome: "committed", TurnID: "turn"}
			_, r := openRecoveryTasks(t, t.TempDir(), s)
			out := r.CallTool(t.Context(), "tasks", []byte(`{"request":{"type":"read","task":"task"}}`))
			if out.IsError {
				t.Fatalf("unexpected tool error: %+v", out)
			}
			data, _ := out.StructuredContent["data"].(map[string]any)
			if data["verified"] != tc.wantVer {
				t.Fatalf("verified=%v want %v (data=%+v)", data["verified"], tc.wantVer, data)
			}
			if !tc.wantVer {
				if tc.wantRej != "" && data["rejection"] != tc.wantRej {
					t.Fatalf("rejection=%v want %q (data=%+v)", data["rejection"], tc.wantRej, data)
				}
				if tc.wantRej == "" && data["rejection"] != nil {
					t.Fatalf("unexpected rejection=%v", data["rejection"])
				}
				guidance, _ := data["guidance"].(string)
				if !strings.Contains(strings.ToLower(guidance), strings.ToLower(tc.wantInMsg)) {
					t.Fatalf("guidance=%q missing %q", guidance, tc.wantInMsg)
				}
			}
		})
	}
}

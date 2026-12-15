package codex

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
)

// Use the actual tasks result tool, wire reader and delivery callback. Neither
// a completion notice nor a successful transcript read proves delivery.
func TestWorkerReadOrder(t *testing.T) {
	for _, mode := range []string{
		"after-delivery", "before-delivery", "during-summary", "reconnect", "in-flight-disconnect",
		"continuation", "changed-history", "late-delivery", "failed-delivery", "manual",
		"delayed-notice", "delayed-reconnect", "delayed-during-reply", "delayed-manual", "delayed-new-turn", "delayed-undelivered",
	} {
		t.Run(mode, func(t *testing.T) {
			s, f, d, m := taskPair(t)
			sendSynthetic(t, s, "synthetic-parent-read")
			task := newTask(t, m, "synthetic-worker-read")
			resident, err := bot.NewForRuntime(filepath.Join(t.TempDir(), "bot.json"), "codex", nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := resident.ConfigureTasks(m, nil); err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			s.reconnectDelay = func(int) time.Duration { return time.Hour }
			record := s.binding.Tasks[task.ID]
			thread, first := record.Thread, record.Run
			s.mu.Unlock()

			delayed := strings.HasPrefix(mode, "delayed-")
			var published atomic.Value
			published.Store("")
			position := func(latest string) any {
				turn := published.Load().(string)
				if turn == "" {
					return map[string]any{"revision": "pending", "firstUnread": nil}
				}
				if delayed {
					latest = turn // B is complete, but the peer still advertises A's revision.
				}
				return map[string]any{"revision": "unread-" + latest, "firstUnread": map[string]string{"type": "turn", "turnId": turn}}
			}
			updates := make(chan wireMessage, 8)
			observedClear := make(chan struct{}, 8)
			var reads atomic.Int32
			var acknowledged atomic.Bool
			checkedAfterA := make(chan struct{}, 1)
			var dropped atomic.Bool
			var interrupt atomic.Bool
			interrupt.Store(mode == "during-summary")
			summary := make(chan struct{})
			release := make(chan struct{})
			f.mu.Lock()
			previous := f.handle
			f.handle = func(msg wireMessage) (any, bool) {
				var p struct{ ThreadID, ItemsView string }
				_ = json.Unmarshal(msg.Params, &p)
				if msg.Method == "thread/readState/update" {
					if mode == "in-flight-disconnect" && !dropped.Swap(true) {
						f.mu.Lock()
						_ = f.peer.Close() // drop the first update before applying it
						f.mu.Unlock()
					}
					firstAck := delayed && !acknowledged.Swap(true)
					if firstAck {
						published.Store("")
					}
					updates <- msg
					if firstAck && mode == "delayed-during-reply" {
						select {
						case <-release:
						case <-t.Context().Done():
						}
					}
					return map[string]any{"readState": map[string]any{"revision": "read", "firstUnread": nil}}, true
				}
				if p.ThreadID == thread {
					if msg.Method == "thread/read" {
						f.mu.Lock()
						w := f.workers[thread]
						f.mu.Unlock()
						state := position(w.Turns[len(w.Turns)-1].ID)
						if acknowledged.Load() {
							select {
							case checkedAfterA <- struct{}{}:
							default:
							}
						} else if published.Load() == "" && reads.Add(1) > 1 {
							observedClear <- struct{}{}
						}
						w.Turns = nil // thread/read requested includeTurns=false
						return map[string]any{"thread": w, "readState": state}, true
					}
					if msg.Method == "thread/turns/list" && p.ItemsView == "summary" && interrupt.Swap(false) {
						close(summary)
						<-release
					}
				}
				return previous(msg)
			}
			f.mu.Unlock()
			complete := func() nativeTurn {
				f.mu.Lock()
				defer f.mu.Unlock()
				w := f.workers[thread]
				w.Status.Type = "idle"
				last := &w.Turns[len(w.Turns)-1]
				last.Status = "completed"
				last.Items = append(last.Items, nativeItem{Type: "agentMessage", Phase: "final_answer", ID: "answer", Text: "answer-" + last.ID})
				f.workers[thread] = w
				return *last
			}
			emit := func(turn nativeTurn) {
				f.emit(wireMessage{Method: "turn/completed", Params: raw(map[string]any{"threadId": thread, "turn": turn})})
				awaitState(t, s, func(api.Snapshot) bool {
					s.mu.Lock()
					defer s.mu.Unlock()
					return s.childTerminals[opaque(thread, turn.ID)]
				})
			}
			fetch := func() api.ToolResult {
				return resident.CallTool(t.Context(), "tasks", raw(map[string]any{"request": map[string]string{"type": "read", "task": task.ID}}))
			}
			check := func(out api.ToolResult, run string) {
				t.Helper()
				data, _ := out.StructuredContent["data"].(map[string]any)
				got, _ := data["messages"].([]api.TaskConversationMessage)
				if out.IsError || data["verified"] != true || len(got) != 1 || got[0].Text != "answer-"+run || out.OnDelivery == nil {
					t.Fatalf("missing verified original result %+v", out)
				}
			}
			notify := func(state any) {
				f.emit(wireMessage{Method: "thread/readState/changed", Params: raw(map[string]any{"threadId": thread, "readState": state})})
			}
			changed := func(run string) {
				published.Store(run)
				notify(position(run))
			}
			manual := func() {
				notify(map[string]any{"revision": "manual", "firstUnread": map[string]string{"type": "threadStart"}})
			}
			fence := func() {
				// A following event on the same transport fences projection.
				finishRoot(f)
				awaitState(t, s, func(v api.Snapshot) bool { return v.CanSend })
			}
			expectUpdate := func(run string) {
				t.Helper()
				select {
				case msg := <-updates:
					want := raw(map[string]any{"threadId": thread, "expectedRevision": "unread-" + run, "operation": map[string]string{"type": "read"}})
					if string(msg.Params) != string(want) {
						t.Fatalf("wrong read update %s", msg.Params)
					}
				case <-testContext(t).Done():
					t.Fatalf("verified result delivered but no read update for %s", run)
				}
			}
			turn := complete()
			var out api.ToolResult
			if mode == "during-summary" {
				published.Store(first)
				result := make(chan api.ToolResult, 1)
				go func() { result <- fetch() }()
				select {
				case <-summary:
				case <-testContext(t).Done():
					t.Fatal("missing summary")
				}
				emit(turn)
				close(release)
				out = <-result
			} else {
				emit(turn)
				if mode == "reconnect" || mode == "in-flight-disconnect" {
					published.Store(first)
				}
				out = fetch()
			}
			check(out, first)
			scenario := mode
			if delayed {
				scenario = "continuation"
			}
			switch scenario {
			case "before-delivery":
				changed(first)
				fence()
				out.OnDelivery(true)
			case "after-delivery":
				out.OnDelivery(true)
				select {
				case <-observedClear:
				case <-testContext(t).Done():
					t.Fatal("no post-delivery check for pending publication")
				}
				changed(first)
			case "continuation", "changed-history", "late-delivery":
				if mode != "late-delivery" {
					out.OnDelivery(true)
				}
				if delayed {
					select {
					case <-observedClear:
					case <-testContext(t).Done():
						t.Fatal("first delivery not checked")
					}
				}
				if _, err := m.SendTask(testContext(t), api.TaskMessage{ID: task.ID, RequestID: "synthetic-followup-read", Prompt: "Synthetic follow-up"}); err != nil {
					t.Fatal(err)
				}
				if mode == "changed-history" {
					f.mu.Lock()
					f.workers[thread].Turns[0].Items[1].Text = "different answer"
					f.mu.Unlock()
				}
				turn = complete()
				emit(turn)
				published.Store(first)
				if mode == "late-delivery" {
					out.OnDelivery(true)
					s.mu.Lock()
					defer s.mu.Unlock()
					if s.workerReads[thread] != nil || len(updates) > 0 {
						t.Fatal("delivery from the previous turn covered its successor")
					}
					return
				}
				out = fetch()
				check(out, turn.ID)
				out.OnDelivery(mode != "delayed-undelivered")
				if mode == "delayed-undelivered" {
					changed(turn.ID)
					fence()
					s.mu.Lock()
					defer s.mu.Unlock()
					if pending := s.workerReads[thread]; len(updates) != 0 || (pending != nil && pending.run == turn.ID) {
						t.Fatal("undelivered continuation acquired read authority")
					}
					return
				}
				if delayed {
					expectUpdate(first)
					if mode != "delayed-during-reply" {
						// The post-ack check has already sampled an empty unread range.
						select {
						case <-checkedAfterA:
						case <-testContext(t).Done():
							t.Fatal("no check after acknowledging the earlier revision")
						}
					}
					switch mode {
					case "delayed-during-reply":
						changed(turn.ID)
						fence()
						close(release)
					case "delayed-notice":
						changed(turn.ID)
					case "delayed-reconnect":
						f.mu.Lock()
						_ = f.peer.Close()
						f.mu.Unlock()
						awaitState(t, s, func(v api.Snapshot) bool { return v.Connection == "offline" })
						published.Store(turn.ID)
						if err := s.Connect(testContext(t)); err != nil {
							t.Fatal(err)
						}
					case "delayed-new-turn", "delayed-manual":
						if mode == "delayed-new-turn" {
							if _, err := m.SendTask(testContext(t), api.TaskMessage{ID: task.ID, RequestID: "synthetic-third-read", Prompt: "Third turn"}); err != nil {
								t.Fatal(err)
							}
							emit(complete())
						} else {
							manual()
						}
						changed(turn.ID)
						fence()
						s.mu.Lock()
						defer s.mu.Unlock()
						pending := s.workerReads[thread]
						if len(updates) != 0 || (pending != nil && (mode == "delayed-manual" || s.ownsWorkerReadLocked(pending))) {
							t.Fatal("stale receipt still authorized a read")
						}
						return
					}
				}
				if mode == "changed-history" {
					s.mu.Lock()
					defer s.mu.Unlock()
					if d := s.workerReads[thread]; d != nil && d.run == turn.ID || len(updates) > 0 {
						t.Fatal("earlier delivery covered changed content")
					}
					return
				}
			case "failed-delivery", "manual":
				out.OnDelivery(mode == "manual")
				if mode == "manual" {
					select {
					case <-observedClear:
					case <-testContext(t).Done():
						t.Fatal("missing original state check")
					}
					manual()
				}
				changed(first)
				fence()
				s.mu.Lock()
				defer s.mu.Unlock()
				if s.workerReads[thread] != nil || len(updates) > 0 {
					t.Fatal("missing authority must not leave a pending update")
				}
				return
			case "in-flight-disconnect":
				out.OnDelivery(true)
				expectUpdate(first)
				awaitState(t, s, func(v api.Snapshot) bool { return v.Connection == "offline" })
				if err := s.Connect(testContext(t)); err != nil {
					t.Fatal(err)
				}
			case "reconnect":
				f.mu.Lock()
				_ = f.peer.Close()
				f.mu.Unlock()
				awaitState(t, s, func(v api.Snapshot) bool { return v.Connection == "offline" })
				out.OnDelivery(true)
				if err := s.Connect(testContext(t)); err != nil {
					t.Fatal(err)
				}
			default:
				out.OnDelivery(true)
			}
			expectUpdate(turn.ID)
			f.mu.Lock()
			defer f.mu.Unlock()
			if d.starts != 1 || d.sends != len(f.workers[thread].Turns) {
				t.Fatal("Worker replayed")
			}
		})
	}
}

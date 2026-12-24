package caelis

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/wirejson"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

func TestToolActivitySparseUpdatesAndObservations(t *testing.T) {
	v := &view{}
	apply := func(body string, parent *wire.ParentToolRelation, turn string) {
		update := json.RawMessage(body)
		applyEnvelope(v, wire.Envelope{TurnId: pointer(turn), Update: &update, ParentTool: parent})
	}
	apply(`{"sessionUpdate":"tool_call","toolCallId":"read","kind":"read","name":"ReadFile","locations":[{"path":"/work/notes.md"}]}`, nil, "turn")
	apply(`{"sessionUpdate":"tool_call_update","toolCallId":"read","status":"in_progress"}`, nil, "turn")
	apply(`{"sessionUpdate":"tool_call_update","toolCallId":"read","name":"ReadFile"}`, nil, "turn")
	if len(v.Items) != 1 || v.Items[0].Activity.Kind != "read" || v.Items[0].Activity.Target != "notes.md" || v.Items[0].Status != "inProgress" {
		t.Fatalf("sparse update lost metadata: %+v", v.Items)
	}
	parent := &wire.ParentToolRelation{ToolCallId: pointer("read")}
	apply(`{"sessionUpdate":"tool_call","toolCallId":"child","kind":"execute"}`, parent, "child-turn")
	if len(v.Items) != 1 || value(v.State.Run.TurnId) != "turn" {
		t.Fatal("child observation took foreground")
	}
	apply(`{"sessionUpdate":"tool_call_update","toolCallId":"read","status":"completed"}`, parent, "task-turn")
	apply(`{"sessionUpdate":"tool_call","toolCallId":"read","kind":"execute"}`, nil, "turn")
	if len(v.Items) != 1 || v.Items[0].Status != "completed" || v.Items[0].Activity.Kind != "read" {
		t.Fatal("late start revived completed tool")
	}
	apply(`{"sessionUpdate":"tool_call","toolCallId":"search","kind":"search","name":"WebSearch"}`, nil, "turn")
	if v.Items[1].Activity.Kind != "web" {
		t.Fatal("web search not distinguished")
	}
}

func TestWorkerCommandOutputExitCodeAndConfirmedPrefixes(t *testing.T) {
	const coreFixture = `{"events":[
		{"kind":"session/update","turn_id":"turn","update":{"sessionUpdate":"tool_call_update","toolCallId":"cmd","name":"RunCommand","title":"RunCommand git rev-parse HEAD","kind":"execute","status":"completed","rawInput":{"command":"git rev-parse HEAD"},"rawOutput":{"exit_code":0,"result":"abc\n","state":"completed"},"_meta":{"caelis":{"runtime":{"task":{"output_cursor":4,"output_start_cursor":0},"tool":{"name":"RunCommand"}},"version":1},"terminal_exit":{"exit_code":0,"signal":null,"terminal_id":"cmd"},"terminal_info":{"terminal_id":"cmd"},"terminal_output":{"data":"abc\n","terminal_id":"cmd"}}}},
		{"kind":"session/update","turn_id":"turn","update":{"sessionUpdate":"tool_call_update","toolCallId":"read","name":"Read","title":"Read fixture.md","kind":"read","status":"completed","rawInput":{"path":"fixture.md"},"rawOutput":{"content":"dummy","end_line":2,"start_line":1},"content":[{"type":"content","content":{"type":"text","text":"fixture.md 1~2"}}],"_meta":{"caelis":{"runtime":{"tool":{"name":"Read"}},"version":1}}}}
	]}`
	slim, _, err := wirejson.ReadWorkerFeed(bufio.NewReader(strings.NewReader(coreFixture)))
	if err != nil {
		t.Fatal(err)
	}
	var d wire.SessionFeedDelivery
	if err := json.Unmarshal(slim, &d); err != nil {
		t.Fatal(err)
	}
	v := &view{WorkerOutput: newWorkerTranscript("demo")}
	v.State.Controller.Kind = wire.ControllerKindKernel
	for _, e := range d.Events {
		applyToolActivity(v, e)
	}
	if len(v.Items) != 2 {
		t.Fatalf("items=%d, want 2", len(v.Items))
	}
	cmd := v.Items[0].WorkerTool
	if cmd == nil || cmd.Output != "abc\n" || cmd.ExitCode == nil || *cmd.ExitCode != 0 || cmd.Title != "git rev-parse HEAD" || cmd.Command != "" {
		t.Fatalf("RunCommand projection = %+v, want output=abc\\n exitCode=0 title=%q command=\"\"", cmd, "git rev-parse HEAD")
	}
	read := v.Items[1].WorkerTool
	if read == nil || read.Title != "fixture.md" || read.Output != "fixture.md 1~2" {
		t.Fatalf("Read projection = %+v, want title=fixture.md output=%q", read, "fixture.md 1~2")
	}

	// Streaming terminal_output chunks followed by terminal_exit and rawOutput.result.
	streamView := &view{WorkerOutput: newWorkerTranscript("demo")}
	streamView.State.Controller.Kind = wire.ControllerKindKernel
	for _, raw := range []string{
		`{"sessionUpdate":"tool_call","toolCallId":"stream","name":"RunCommand","title":"RunCommand make test","kind":"execute","status":"in_progress"}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"stream","_meta":{"caelis":{"runtime":{"task":{"output_start_cursor":0,"output_cursor":6},"tool":{"name":"RunCommand"}}},"terminal_output":{"data":"line1\n","terminal_id":"stream"}}}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"stream","_meta":{"caelis":{"runtime":{"task":{"output_start_cursor":6,"output_cursor":12},"tool":{"name":"RunCommand"}}},"terminal_output":{"data":"line2\n","terminal_id":"stream"}}}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"stream","status":"failed","content":[],"_meta":{"terminal_exit":{"exit_code":2,"terminal_id":"stream"}}}`,
	} {
		applyToolActivity(streamView, wire.Envelope{Kind: "session/update", TurnId: pointer("turn"), Update: pointer(json.RawMessage(raw))})
	}
	streamed := streamView.Items[0].WorkerTool
	if streamed == nil || streamed.Output != "line1\nline2\n" || streamed.ExitCode == nil || *streamed.ExitCode != 2 || streamed.Title != "make test" {
		t.Fatalf("streaming terminal projection = %+v", streamed)
	}

	// Only confirmed Kernel redundant prefixes are stripped; real commands, ACP titles, bare names and custom titles stay intact.
	cases := []struct {
		name       string
		controller wire.ControllerKind
		raw        string
		wantTitle  string
	}{
		{
			name:       "kernel double RunCommand keeps real command",
			controller: wire.ControllerKindKernel,
			raw:        `{"sessionUpdate":"tool_call","toolCallId":"c1","name":"RunCommand","kind":"execute","title":"RunCommand RunCommand --help","status":"completed"}`,
			wantTitle:  "RunCommand --help",
		},
		{
			name:       "kernel bare RunCommand stays non-empty",
			controller: wire.ControllerKindKernel,
			raw:        `{"sessionUpdate":"tool_call","toolCallId":"c2","name":"RunCommand","kind":"execute","title":"RunCommand","status":"completed"}`,
			wantTitle:  "RunCommand",
		},
		{
			name:       "kernel custom Read title untouched",
			controller: wire.ControllerKindKernel,
			raw:        `{"sessionUpdate":"tool_call","toolCallId":"c3","name":"Read","kind":"read","title":"custom title","status":"completed"}`,
			wantTitle:  "custom title",
		},
		{
			name:       "kernel Task title untouched",
			controller: wire.ControllerKindKernel,
			raw:        `{"sessionUpdate":"tool_call","toolCallId":"c4","name":"Task","title":"Task wait","rawInput":{"action":"unrecognized"},"status":"completed"}`,
			wantTitle:  "Task wait",
		},
		{
			name:       "acp title untouched even if starts with Read or RunCommand",
			controller: wire.ControllerKindAcp,
			raw:        `{"sessionUpdate":"tool_call","toolCallId":"c5","name":"RunCommand","kind":"execute","title":"RunCommand git rev-parse HEAD","status":"completed"}`,
			wantTitle:  "RunCommand git rev-parse HEAD",
		},
		{
			name:       "kernel name mismatch untouched",
			controller: wire.ControllerKindKernel,
			raw:        `{"sessionUpdate":"tool_call","toolCallId":"c6","name":"Read","kind":"read","title":"Read secret.md","_meta":{"caelis":{"runtime":{"tool":{"name":"Other"}}}},"status":"completed"}`,
			wantTitle:  "Read secret.md",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			view := &view{WorkerOutput: newWorkerTranscript("demo")}
			view.State.Controller.Kind = tc.controller
			applyToolActivity(view, wire.Envelope{Kind: "session/update", TurnId: pointer("turn"), Update: pointer(json.RawMessage(tc.raw))})
			if len(view.Items) != 1 || view.Items[0].WorkerTool == nil || view.Items[0].WorkerTool.Title != tc.wantTitle {
				t.Fatalf("got title=%q want %q (item=%+v)", value(view.Items[0].WorkerTool).Title, tc.wantTitle, view.Items[0])
			}
		})
	}
}

func TestFirstWorkerSubscriptionPreservesKernelAndACPCommandOutput(t *testing.T) {
	for _, mode := range []string{"append", "replace"} {
		for _, ctrl := range []wire.ControllerKind{wire.ControllerKindKernel, wire.ControllerKindAcp} {
			t.Run(mode+"/"+string(ctrl), func(t *testing.T) {
				d := filepath.Join(t.TempDir(), "private")
				s := New(Options{Directory: d})
				s.connected = true
				s.state.Session = wire.SessionBinding{PrincipalId: "owner", SessionId: "main"}
				s.state.PrincipalID = "owner"
				s.state.InstanceID = "instance"
				s.state.Views["main"] = &view{State: wire.SessionState{SessionId: "main"}}
				head := nativeWorkHead("turn")
				head.Controller.Kind = ctrl
				addServiceWorker(s, "example", "work", head)
				// Ensure WorkerOutput is NOT pre-initialized, matching real first watch.
				s.state.Views["work"].WorkerOutput = nil

				var startRaw, endRaw string
				wantTitle := "git rev-parse HEAD"
				if ctrl == wire.ControllerKindKernel {
					startRaw = `{"sessionUpdate":"tool_call","toolCallId":"cmd","name":"RunCommand","title":"RunCommand git rev-parse HEAD","kind":"execute","status":"in_progress"}`
					// Omit _meta.terminal_output to verify rawOutput.result fallback too.
					endRaw = `{"sessionUpdate":"tool_call_update","toolCallId":"cmd","name":"RunCommand","title":"RunCommand git rev-parse HEAD","kind":"execute","status":"completed","rawOutput":{"exit_code":0,"result":"abc\n","state":"completed"},"_meta":{"caelis":{"runtime":{"tool":{"name":"RunCommand"}},"version":1},"terminal_exit":{"exit_code":0,"signal":null,"terminal_id":"cmd"}}}`
				} else {
					wantTitle = "pwd"
					startRaw = `{"sessionUpdate":"tool_call","toolCallId":"cmd","kind":"execute","title":"pwd","status":"in_progress"}`
					endRaw = `{"sessionUpdate":"tool_call_update","toolCallId":"cmd","kind":"execute","title":"pwd","status":"completed","content":[{"type":"content","content":{"type":"text","text":"abc\n"}}],"rawOutput":{"output":"abc\n","exit_code":0}}`
				}
				initEv := wire.Envelope{Kind: "session/update", EventId: pointer("start"), SessionId: pointer("work"), TurnId: pointer("turn"), Update: pointer(json.RawMessage(startRaw))}
				endEv := wire.Envelope{Kind: "session/update", EventId: pointer("end"), SessionId: pointer("work"), TurnId: pointer("turn"), Update: pointer(json.RawMessage(endRaw))}

				c, err := newClient("http://127.0.0.1", "synthetic")
				if err != nil {
					t.Fatal(err)
				}
				c.http.Transport = &http.Transport{
					DisableKeepAlives: true,
					DialContext: func(context.Context, string, string) (net.Conn, error) {
						l, r := net.Pipe()
						go func() {
							defer r.Close()
							if _, err := http.ReadRequest(bufio.NewReader(r)); err != nil {
								return
							}
							w := httptest.NewRecorder()
							if mode == "replace" {
								workerHistoryControllerFrames(w, []wire.Envelope{initEv, endEv}, "", ctrl)
							} else {
								w.Header().Set("Content-Type", "text/event-stream")
								send := func(name string, obj any) {
									data, _ := json.Marshal(obj)
									fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, data)
								}
								send("caelis.control.bootstrap", wire.SessionState{Controller: wire.ControllerBinding{Kind: ctrl}, SessionId: "work", ProtocolVersion: 1, ApiVersion: "v1", EnvelopeVersion: "caelis.control.envelope/v1"})
								send("caelis.control.delivery", wire.SessionFeedDelivery{Kind: "append_page", Source: "exact", Events: []wire.Envelope{initEv, endEv}})
								send("caelis.control.delivery", wire.SessionFeedDelivery{Kind: "sync", Source: "exact"})
							}
							_ = w.Result().Write(r)
						}()
						return l, nil
					},
				}
				s.client = c
				if err := s.watch(t.Context(), c, "work", "instance"); err != io.EOF {
					t.Fatal(err)
				}
				v := s.state.Views["work"]
				if len(v.Items) != 1 {
					t.Fatalf("rows=%d", len(v.Items))
				}
				saved, err := loadBinding(s.path)
				if err != nil {
					t.Fatal(err)
				}
				ctx := workerread.WithPage(t.Context(), "")
				if _, err := s.ReadWorkConversation(ctx, "example"); err != nil {
					t.Fatal(err)
				}
				live, reopen, hist := v.Items[0], saved.Views["work"].Items[0], workerread.History(ctx).Items[0]
				for label, item := range map[string]struct {
					title  string
					output string
					exit   *int
				}{
					"live":    {value(live.WorkerTool).Title, value(live.WorkerTool).Output, value(live.WorkerTool).ExitCode},
					"reopen":  {value(reopen.WorkerTool).Title, value(reopen.WorkerTool).Output, value(reopen.WorkerTool).ExitCode},
					"history": {value(hist.WorkerTool).Title, value(hist.WorkerTool).Output, value(hist.WorkerTool).ExitCode},
				} {
					if item.output != "abc\n" || item.exit == nil || *item.exit != 0 || item.title != wantTitle {
						t.Errorf("%s watch=1 got title=%q output=%q exit=%v, want title=%q output=%q exit=0", label, item.title, item.output, item.exit, wantTitle, "abc\n")
					}
				}
				// ResultOnly delivery must never receive workbench display payloads.
				resCtx := workerread.WithScope(workerread.WithHistory(t.Context()), &workerread.Scope{ResultOnly: true})
				if _, err := s.ReadWorkConversation(resCtx, "example"); err != nil {
					t.Fatal(err)
				}
				for _, item := range workerread.History(resCtx).Items {
					if item.WorkerTool != nil && (item.WorkerTool.Output != "" || item.WorkerTool.ExitCode != nil || item.WorkerTool.Caelis != nil) {
						t.Fatalf("ResultOnly leaked workbench display payload: %+v", item.WorkerTool)
					}
				}
			})
		}
	}
}

var _ = bytes.Contains

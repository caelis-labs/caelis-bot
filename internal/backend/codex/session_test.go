package codex

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

// Wire fixtures use the real transport and session projection. They control
// event/reply order explicitly instead of retrying a timing-dependent test.
type sessionFixture struct {
	handle         func(wireMessage) (any, bool)
	modelPages     map[string]any
	pages          map[string]turnPage
	pageCalls      []string
	holdMetadata   chan wireMessage
	failPage       bool
	resumeExcluded bool
	mu             sync.Mutex
	writeMu        sync.Mutex
	peer           net.Conn
	history        []nativeTurn
	workers        map[string]nativeThread
	mode           string
	starts         int
	cleaned        int
	started        chan struct{}
	answers        chan wireMessage
	lastParams     map[string]json.RawMessage
	connections    int
	loginReply     chan struct{}
}

func sessionPair(t *testing.T, mode string) (*Session, *sessionFixture) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewSession(SessionOptions{Directory: filepath.Join(dir, "work"), StateFile: filepath.Join(dir, "binding.json")})
	f := &sessionFixture{mode: mode, started: make(chan struct{}, 8), answers: make(chan wireMessage, 8), loginReply: make(chan struct{})}
	s.start = func(_ context.Context, opts Options) (*Client, error) {
		a, b := net.Pipe()
		if opts.RequiredSocket && !opts.Attachable {
			go f.serve(b)
			return &Client{rpc: newTransportOptions(a, nil, false), home: dir}, nil
		}
		f.mu.Lock()
		f.peer = b
		f.connections++
		f.mu.Unlock()
		go f.serve(b)
		return &Client{rpc: newTransportOptions(a, nil, true), home: dir}, nil
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = s.Close(ctx)
		f.mu.Lock()
		if f.peer != nil {
			f.peer.Close()
		}
		f.mu.Unlock()
	})
	if err := s.Connect(testContext(t)); err != nil {
		t.Fatal(err)
	}
	return s, f
}
func raw(value any) json.RawMessage { b, _ := json.Marshal(value); return b }
func (f *sessionFixture) emitTo(peer net.Conn, m wireMessage) {
	f.writeMu.Lock()
	defer f.writeMu.Unlock()
	_ = json.NewEncoder(peer).Encode(m)
}
func (f *sessionFixture) emit(m wireMessage) {
	f.mu.Lock()
	peer := f.peer
	f.mu.Unlock()
	f.emitTo(peer, m)
}
func (f *sessionFixture) serve(peer net.Conn) {
	defer peer.Close()
	d := json.NewDecoder(peer)
	for {
		var m wireMessage
		if d.Decode(&m) != nil {
			return
		}
		if m.Method == "" {
			f.answers <- m
			continue
		}
		if m.Method == "initialized" && len(m.ID) == 0 {
			continue // Native handshake notification has no response.
		}
		var result any = map[string]any{}
		f.mu.Lock()
		handle := f.handle
		f.mu.Unlock()
		if handle != nil {
			if value, handled := handle(m); handled {
				if native, ok := value.(*NativeError); ok {
					f.emitTo(peer, wireMessage{ID: m.ID, Error: native})
				} else {
					f.emitTo(peer, wireMessage{ID: m.ID, Result: raw(value)})
				}
				continue
			}
		}
		switch m.Method {
		case "account/read":
			result = map[string]any{"account": map[string]string{"type": "apiKey"}, "requiresOpenaiAuth": true}
		case "thread/start", "thread/resume", "thread/read":
			f.mu.Lock()
			history := append([]nativeTurn(nil), f.history...)
			if m.Method == "thread/resume" {
				var p struct {
					ExcludeTurns bool `json:"excludeTurns"`
				}
				_ = json.Unmarshal(m.Params, &p)
				f.resumeExcluded = p.ExcludeTurns
				if p.ExcludeTurns {
					history = nil
				}
			}
			f.mu.Unlock()
			result = map[string]any{"thread": nativeThread{ID: "thread-native", Turns: history}, "model": "native-default"}
			if m.Method == "thread/read" || m.Method == "thread/resume" {
				var params struct {
					ThreadID string `json:"threadId"`
				}
				_ = json.Unmarshal(m.Params, &params)
				f.mu.Lock()
				worker, ok := f.workers[params.ThreadID]
				f.mu.Unlock()
				if ok {
					result = map[string]any{"thread": worker}
				}
			}
		case "thread/turns/list":
			var p struct {
				Cursor        string `json:"cursor"`
				ThreadID      string `json:"threadId"`
				Limit         int    `json:"limit"`
				SortDirection string `json:"sortDirection"`
				ItemsView     string `json:"itemsView"`
			}
			_ = json.Unmarshal(m.Params, &p)
			if (p.ItemsView == "notLoaded" && p.SortDirection == "desc" && p.Limit > 0 && p.Limit <= 100) ||
				p.ItemsView == "full" && (p.SortDirection == "asc" && p.Limit == 20 || p.SortDirection == "desc" && p.Limit > 0 && p.Limit <= 8) {
				f.mu.Lock()
				turns := append([]nativeTurn(nil), f.history...)
				if worker, exists := f.workers[p.ThreadID]; exists {
					turns = append([]nativeTurn(nil), worker.Turns...)
				}
				f.mu.Unlock()
				if p.SortDirection == "desc" {
					slices.Reverse(turns)
				}
				start := 0
				if p.Cursor != "" {
					start, _ = strconv.Atoi(p.Cursor)
				}
				if start < 0 || start > len(turns) {
					f.emitTo(peer, wireMessage{ID: m.ID, Error: &NativeError{Code: -32602, Message: "invalid cursor"}})
					continue
				}
				end := min(start+p.Limit, len(turns))
				next := ""
				if end < len(turns) {
					next = strconv.Itoa(end)
				}
				data := append([]nativeTurn{}, turns[start:end]...)
				if p.ItemsView == "notLoaded" {
					for i := range data {
						data[i].Items = nil
					}
					f.mu.Lock()
					f.pageCalls = append(f.pageCalls, p.Cursor)
					hold := f.holdMetadata
					f.mu.Unlock()
					if hold != nil {
						hold <- m
						continue
					}
				}
				result = turnPage{Data: data, NextCursor: next}
				break
			}
			f.mu.Lock()
			page, ok := f.pages[p.Cursor]
			fail := f.failPage
			f.pageCalls = append(f.pageCalls, p.Cursor)
			if p.ItemsView == "summary" && p.Limit == 1 {
				turns := f.history
				if w, exists := f.workers[p.ThreadID]; exists {
					turns = w.Turns
				}
				if ok {
					turns = page.Data
					if len(turns) > 1 {
						turns = turns[:1]
					}
				} else if len(turns) > 0 {
					turns = turns[len(turns)-1:]
				}
				data := make([]nativeTurn, len(turns))
				for n, turn := range turns {
					data[n] = turn
					data[n].Items = nil
					for _, item := range turn.Items {
						if item.Type == "userMessage" || item.Type == "agentMessage" {
							data[n].Items = append(data[n].Items, item)
						}
					}
				}
				page, ok = turnPage{Data: data}, true
			}
			f.mu.Unlock()
			if !ok {
				f.emitTo(peer, wireMessage{ID: m.ID, Error: &NativeError{Code: -32601, Message: "unsupported"}})
				continue
			}
			if fail || p.Limit != 1 || p.SortDirection != "desc" || p.ItemsView != "summary" {
				f.emitTo(peer, wireMessage{ID: m.ID, Error: &NativeError{Code: -32000, Message: "synthetic read failure"}})
				continue
			}
			result = page
		case "account/login/start":
			f.emitTo(peer, wireMessage{Method: "account/login/completed", Params: raw(map[string]any{"loginId": "fixture-login", "success": true})})
			<-f.loginReply
			result = map[string]string{"type": "chatgpt", "loginId": "fixture-login", "authUrl": "https://example.com/fixture"}
		case "config/read":
			result = map[string]any{"config": map[string]any{"model": nil}}
		case "experimentalFeature/list":
			result = map[string]any{"data": []any{map[string]any{"name": "fast_mode", "enabled": true}, map[string]any{"name": "ultrafast_mode", "enabled": true}}}
		case "model/list":
			var p struct {
				Cursor string `json:"cursor"`
			}
			_ = json.Unmarshal(m.Params, &p)
			f.mu.Lock()
			result = f.modelPages[p.Cursor]
			f.mu.Unlock()
			if result == nil {
				result = map[string]any{"data": []any{}}
			}
		case "skills/list":
			result = map[string]any{"data": []any{}}
		case "turn/start":
			var params map[string]json.RawMessage
			_ = json.Unmarshal(m.Params, &params)
			var clientID string
			_ = json.Unmarshal(params["clientUserMessageId"], &clientID)
			f.mu.Lock()
			f.starts++
			f.lastParams = params
			mode := f.mode
			f.mu.Unlock()
			f.started <- struct{}{}
			user := nativeItem{ID: "user", Type: "userMessage", ClientID: clientID, Content: []nativeInput{{Type: "text", Text: "synthetic"}}}
			turn := nativeTurn{ID: "run-native", Status: "completed", Items: []nativeItem{user, {ID: "answer", Type: "agentMessage", Text: "final synthetic result"}}}
			if mode == "disconnect" {
				f.mu.Lock()
				f.history = []nativeTurn{turn}
				f.mu.Unlock()
				return
			}
			if mode == "block" {
				continue
			}
			f.emitTo(peer, wireMessage{Method: "turn/started", Params: raw(map[string]any{"threadId": "thread-native", "turn": nativeTurn{ID: turn.ID, Status: "inProgress"}})})
			if mode == "early-terminal" {
				f.emitTo(peer, wireMessage{Method: "item/agentMessage/delta", Params: raw(map[string]any{"threadId": "thread-native", "turnId": turn.ID, "itemId": "answer", "delta": "partial"})})
				f.emitTo(peer, wireMessage{Method: "turn/completed", Params: raw(map[string]any{"threadId": "thread-native", "turn": turn})})
			}
			result = map[string]any{"turn": nativeTurn{ID: turn.ID, Status: "inProgress"}}
		case "turn/steer":
			var params map[string]json.RawMessage
			_ = json.Unmarshal(m.Params, &params)
			f.mu.Lock()
			f.lastParams = params
			f.mu.Unlock()
			result = map[string]string{"turnId": "run-native"}
		case "turn/interrupt":
			var params struct {
				ThreadID string `json:"threadId"`
				TurnID   string `json:"turnId"`
			}
			_ = json.Unmarshal(m.Params, &params)
			f.mu.Lock()
			if worker, known := f.workers[params.ThreadID]; known {
				worker.Status.Type = "idle"
				for i := range worker.Turns {
					if worker.Turns[i].ID == params.TurnID {
						worker.Turns[i].Status = "interrupted"
					}
				}
				f.workers[params.ThreadID] = worker
			}
			f.mu.Unlock()
			f.emitTo(peer, wireMessage{Method: "turn/completed", Params: raw(map[string]any{"threadId": params.ThreadID, "turn": nativeTurn{ID: params.TurnID, Status: "interrupted"}})})
		case "thread/backgroundTerminals/list":
			result = map[string]any{"data": []any{}, "nextCursor": nil}
		case "thread/backgroundTerminals/clean":
			f.mu.Lock()
			f.cleaned++
			f.mu.Unlock()
		default:
			f.emitTo(peer, wireMessage{ID: m.ID, Error: &NativeError{Code: -32601, Message: "not in fixture"}})
			continue
		}
		f.emitTo(peer, wireMessage{ID: m.ID, Result: raw(result)})
	}
}
func awaitState(t *testing.T, s *Session, predicate func(api.Snapshot) bool) api.Snapshot {
	t.Helper()
	ctx := testContext(t)
	for {
		s.mu.Lock()
		changed := s.changed
		s.mu.Unlock()
		view := s.Snapshot()
		if predicate(view) {
			return view
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("state transition not observed", view.Connection, view.Phase)
		}
	}
}
func sendSynthetic(t *testing.T, s *Session, id string) api.Receipt {
	t.Helper()
	r, err := s.Submit(testContext(t), api.Submission{ID: id, Text: "synthetic"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func TestTerminalEventBeforeStartReplyAndDuplicateCompletion(t *testing.T) {
	s, f := sessionPair(t, "early-terminal")
	if r := sendSynthetic(t, s, "submit-early-terminal"); r.Outcome != "accepted" {
		t.Fatal(r)
	}
	view := awaitState(t, s, func(v api.Snapshot) bool { return v.Phase == "completed" })
	if !view.CanSend || view.CanInterrupt {
		t.Fatal("late start reply resurrected a finished run")
	}
	turn := nativeTurn{ID: "run-native", Status: "completed", Items: []nativeItem{{ID: "answer", Type: "agentMessage", Text: "final synthetic result"}}}
	f.emit(wireMessage{Method: "turn/completed", Params: raw(map[string]any{"threadId": "thread-native", "turn": turn})})
	f.emit(wireMessage{Method: "item/agentMessage/delta", Params: raw(map[string]any{"threadId": "thread-native", "turnId": turn.ID, "itemId": "answer", "delta": "late duplicate"})})
	view = awaitState(t, s, func(v api.Snapshot) bool { return v.Revision > view.Revision+1 })
	count := 0
	for _, item := range view.Items {
		if item.Kind == "assistant" {
			count++
			if item.Text != "final synthetic result" {
				t.Fatal(item.Text)
			}
		}
	}
	if count != 1 {
		t.Fatal("completion replay duplicated content")
	}
}
func TestUnknownSendRecoversByNativeClientIdentityWithoutReplay(t *testing.T) {
	s, f := sessionPair(t, "disconnect")
	r := sendSynthetic(t, s, "submit-unknown-proof")
	if r.Outcome != "unknown" {
		t.Fatal(r)
	}
	if s.Snapshot().CanSend {
		t.Fatal("unknown send allows accidental retry")
	}
	b, err := os.ReadFile(s.opts.StateFile)
	if err != nil || !strings.Contains(string(b), "submit-unknown-proof") {
		t.Fatal("pending identity not durable")
	}
	if err = s.Connect(testContext(t)); err != nil {
		t.Fatal(err)
	}
	view := s.Snapshot()
	if !view.CanSend || view.LastReceipt.ID != r.ID || view.LastReceipt.Outcome != "accepted" {
		t.Fatal(view.Phase, view.LastReceipt)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.starts != 1 {
		t.Fatal("mutation replayed")
	}
}
func TestSteerUsesExpectedRunAndInterruptWaitsForTerminal(t *testing.T) {
	s, f := sessionPair(t, "hold")
	if sendSynthetic(t, s, "first-input").Outcome != "accepted" {
		t.Fatal("start")
	}
	awaitState(t, s, func(v api.Snapshot) bool { return v.CanSteer })
	if sendSynthetic(t, s, "second-input").Outcome != "accepted" {
		t.Fatal("steer")
	}
	f.mu.Lock()
	target := string(f.lastParams["expectedTurnId"])
	f.mu.Unlock()
	if target != `"run-native"` {
		t.Fatal(target)
	}
	if err := s.Interrupt(testContext(t)); err != nil {
		t.Fatal(err)
	}
	view := awaitState(t, s, func(v api.Snapshot) bool { return v.Phase == "interrupted" })
	if !view.CanSend {
		t.Fatal("terminal observation missing")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.connections != 2 || f.starts != 1 {
		t.Fatal("interrupt must recycle owner and resume without replay")
	}
}
func approvalMessage(id string) wireMessage {
	return wireMessage{ID: raw(id), Method: "item/commandExecution/requestApproval", Params: raw(map[string]any{"threadId": "thread-native", "turnId": "run-native", "itemId": "command", "command": "echo synthetic", "cwd": "/fixture", "availableDecisions": []string{"accept", "decline"}})}
}

func TestInterruptCancelsPendingNativeElicitationBeforeWaitingForTurn(t *testing.T) {
	s, f := sessionPair(t, "hold")
	sendSynthetic(t, s, "desktop-read")
	f.emit(wireMessage{ID: raw("desktop-access"), Method: "mcpServer/elicitation/request", Params: raw(map[string]any{
		"threadId": "thread-native", "turnId": "run-native", "mode": "form", "serverName": "fixture_mcp",
		"message": "Allow fixture access?", "requestedSchema": map[string]any{"type": "object", "properties": map[string]any{}},
	})})
	view := awaitState(t, s, func(v api.Snapshot) bool { return len(v.Approvals) == 1 })
	f.mu.Lock()
	f.handle = func(m wireMessage) (any, bool) {
		if m.Method != "turn/interrupt" {
			return nil, false
		}
		select {
		case answer := <-f.answers:
			if string(answer.ID) != `"desktop-access"` || string(answer.Result) != `{"_meta":null,"action":"cancel","content":null}` {
				t.Error("stop must cancel the exact native request without granting access", string(answer.Result))
			}
		default:
			return &NativeError{Code: -32000, Message: "native tool is still waiting for its elicitation"}, true
		}
		return nil, false
	}
	f.mu.Unlock()
	if err := s.Interrupt(testContext(t)); err != nil {
		t.Fatal(err)
	}
	awaitState(t, s, func(v api.Snapshot) bool { return v.CanSend && v.Phase == "interrupted" })
	if err := s.Decide(testContext(t), api.Decision{ID: view.Approvals[0].ID, Choice: "accept"}); err == nil {
		t.Fatal("stopped permission request remained actionable")
	}
}
func TestApprovalKeepsNativeTargetChoicesAndRejectsStaleOrDuplicateButtons(t *testing.T) {
	s, f := sessionPair(t, "hold")
	sendSynthetic(t, s, "approval-run")
	f.emit(approvalMessage("native-reused"))
	view := awaitState(t, s, func(v api.Snapshot) bool { return len(v.Approvals) == 1 })
	p := view.Approvals[0]
	if len(p.Choices) != 2 || p.Action != "echo synthetic" || p.Target != "/fixture" || p.TitleKey != "chat.approveCommand" || p.Choices[0].LabelKey != "chat.allowOnce" {
		t.Fatal(p)
	}
	if s.Decide(testContext(t), api.Decision{ID: p.ID, Choice: "acceptForSession"}) == nil {
		t.Fatal("unoffered authority accepted")
	}
	if err := s.Decide(testContext(t), api.Decision{ID: p.ID, Choice: p.Choices[0].ID}); err != nil {
		t.Fatal(err)
	}
	answer := <-f.answers
	if string(answer.ID) != `"native-reused"` || string(answer.Result) != `{"decision":"accept"}` {
		t.Fatal("native target/decision changed")
	}
	if s.Decide(testContext(t), api.Decision{ID: p.ID, Choice: p.Choices[0].ID}) == nil {
		t.Fatal("approval replayed")
	}
	f.emit(wireMessage{Method: "serverRequest/resolved", Params: raw(map[string]any{"threadId": "thread-native", "requestId": "native-reused"})})
	awaitState(t, s, func(v api.Snapshot) bool {
		return v.Approvals[0].Status == "resolved" && v.Phase == "working" && v.CanSteer
	})
	f.emit(approvalMessage("native-reused"))
	view = awaitState(t, s, func(v api.Snapshot) bool { return len(v.Approvals) == 2 })
	if view.Approvals[1].ID == p.ID {
		t.Fatal("native ID reuse aliased the product handle")
	}
	if s.Decide(testContext(t), api.Decision{ID: p.ID, Choice: p.Choices[0].ID}) == nil {
		t.Fatal("stale button approved new request")
	}
}
func TestComputerUseElicitationUsesOriginalNativeRequestAndOfferedChoices(t *testing.T) {
	s, f := sessionPair(t, "hold")
	sendSynthetic(t, s, "synthetic-computer-use")
	f.emit(wireMessage{ID: raw("cua-elicitation"), Method: "mcpServer/elicitation/request", Params: raw(map[string]any{
		"threadId": "thread-native", "turnId": "run-native", "mode": "form", "serverName": "cua_repl",
		"_meta":   map[string]any{"codex_approval_kind": "mcp_tool_call"},
		"message": "Allow Computer Use for this synthetic task?", "requestedSchema": map[string]any{"type": "object", "properties": map[string]any{}},
	})})
	view := awaitState(t, s, func(v api.Snapshot) bool { return len(v.Approvals) == 1 })
	a := view.Approvals[0]
	if a.Title != "cua_repl" || a.Description != "Allow Computer Use for this synthetic task?" || len(a.Choices) != 2 ||
		a.Choices[0].ID != "accept" || a.Choices[0].Label != "" || a.Choices[0].LabelKey != "chat.allowOnce" || a.Choices[0].Scope != "once" ||
		a.Choices[1].ID != "cancel" || a.Choices[1].LabelKey != "chat.decline" || a.Choices[1].Scope != "deny" {
		t.Fatalf("native elicitation was not projected: %+v", a)
	}
	if err := s.Decide(testContext(t), api.Decision{ID: a.ID, Choice: "acceptForSession"}); err == nil {
		t.Fatal("unoffered persistent grant accepted")
	}
	if err := s.Decide(testContext(t), api.Decision{ID: a.ID, Choice: "accept"}); err != nil {
		t.Fatal(err)
	}
	answer := <-f.answers
	if string(answer.ID) != `"cua-elicitation"` || string(answer.Result) != `{"_meta":null,"action":"accept","content":{}}` {
		t.Fatalf("Computer Use approval lost original native request: %s", answer.Result)
	}
	if err := s.Decide(testContext(t), api.Decision{ID: a.ID, Choice: "accept"}); err == nil {
		t.Fatal("Computer Use elicitation replayed")
	}
}
func TestComputerUseNativePersistChoicesKeepOrderScopeAndResponse(t *testing.T) {
	for _, tc := range []struct {
		name, choice, response string
		persist                any
	}{
		{"once", "accept", `{"_meta":null,"action":"accept","content":{}}`, []string{"session", "always"}},
		{"session", "accept-session", `{"_meta":{"persist":"session"},"action":"accept","content":{}}`, []string{"session", "always"}},
		{"always", "accept-always", `{"_meta":{"persist":"always"},"action":"accept","content":{}}`, []string{"session", "always"}},
		{"refuse", "cancel", `{"_meta":null,"action":"cancel","content":null}`, []string{"session", "always"}},
		{"session-only", "accept-session", `{"_meta":{"persist":"session"},"action":"accept","content":{}}`, "session"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := sessionPair(t, "hold")
			sendSynthetic(t, s, "synthetic-computer-use")
			f.emit(wireMessage{ID: raw("cua-persist-elicitation"), Method: "mcpServer/elicitation/request", Params: raw(map[string]any{
				"threadId": "thread-native", "turnId": "run-native", "mode": "form", "serverName": "cua_repl",
				"_meta":   map[string]any{"codex_approval_kind": "mcp_tool_call", "persist": tc.persist},
				"message": "Allow Computer Use for this synthetic task?", "requestedSchema": map[string]any{"type": "object", "properties": map[string]any{}},
			})})
			view := awaitState(t, s, func(v api.Snapshot) bool { return len(v.Approvals) == 1 })
			a := view.Approvals[0]
			wantIDs := []string{"accept", "accept-session", "accept-always", "cancel"}
			wantScopes := []string{"once", "session", "always", "deny"}
			if tc.name == "session-only" {
				wantIDs = []string{"accept", "accept-session", "cancel"}
				wantScopes = []string{"once", "session", "deny"}
			}
			if len(a.Choices) != len(wantIDs) {
				t.Fatalf("native options lost or invented: %+v", a.Choices)
			}
			for i, c := range a.Choices {
				if c.ID != wantIDs[i] || c.Scope != wantScopes[i] {
					t.Fatalf("native option %d changed order or scope: %+v", i, a.Choices)
				}
			}
			if tc.name == "session-only" && s.Decide(testContext(t), api.Decision{ID: a.ID, Choice: "accept-always"}) == nil {
				t.Fatal("unoffered persistent authorization accepted")
			}
			if err := s.Decide(testContext(t), api.Decision{ID: a.ID, Choice: tc.choice}); err != nil {
				t.Fatal(err)
			}
			answer := <-f.answers
			if string(answer.ID) != `"cua-persist-elicitation"` || string(answer.Result) != tc.response {
				t.Fatalf("original native request or scope changed: %s", answer.Result)
			}
			if pending := s.Snapshot().Approvals[0]; pending.Resolution != nil {
				t.Fatalf("wire write was reported as a resolved choice: %+v", pending.Resolution)
			}
			f.emit(wireMessage{Method: "serverRequest/resolved", Params: raw(map[string]any{"threadId": "thread-native", "requestId": "cua-persist-elicitation"})})
			resolved := awaitState(t, s, func(v api.Snapshot) bool { return len(v.Approvals) == 1 && v.Approvals[0].Status == "resolved" })
			result := resolved.Approvals[0].Resolution
			wantOutcome, wantScope := "allowed", map[string]string{"once": "once", "session": "session", "always": "always", "refuse": "deny", "session-only": "session"}[tc.name]
			if tc.name == "refuse" {
				wantOutcome = "cancelled"
			}
			if result == nil || result.ChoiceID != tc.choice || result.Outcome != wantOutcome || result.Scope != wantScope {
				t.Fatalf("resolved decision lost original choice and scope: %+v", result)
			}
			if s.Decide(testContext(t), api.Decision{ID: a.ID, Choice: tc.choice}) == nil {
				t.Fatal("resolved native request was replayed")
			}
		})
	}
}

func TestExternalNativeApprovalResolutionHasNoInventedDecision(t *testing.T) {
	s, f := sessionPair(t, "hold")
	sendSynthetic(t, s, "external-approval")
	f.emit(wireMessage{ID: raw("external-cua"), Method: "mcpServer/elicitation/request", Params: raw(map[string]any{
		"threadId": "thread-native", "turnId": "run-native", "mode": "form", "serverName": "cua_repl",
		"_meta":   map[string]any{"codex_approval_kind": "mcp_tool_call", "persist": []string{"session", "always"}},
		"message": "Allow Computer Use?", "requestedSchema": map[string]any{"type": "object", "properties": map[string]any{}},
	})})
	awaitState(t, s, func(v api.Snapshot) bool { return len(v.Approvals) == 1 && v.Approvals[0].Status == "pending" })
	f.emit(wireMessage{Method: "serverRequest/resolved", Params: raw(map[string]any{"threadId": "thread-native", "requestId": "external-cua"})})
	resolved := awaitState(t, s, func(v api.Snapshot) bool { return len(v.Approvals) == 1 && v.Approvals[0].Status == "resolved" })
	if resolved.Approvals[0].Resolution != nil {
		t.Fatalf("native resolved event has no decision or scope: %+v", resolved.Approvals[0].Resolution)
	}
}
func TestCommandApprovalOnlyOffersOrderedNativeDecisions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		decisions any
		want      []string
	}{
		{"ordered", []string{"decline", "acceptForSession", "accept"}, []string{"decline", "acceptForSession", "accept"}},
		{"missing", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := sessionPair(t, "hold")
			sendSynthetic(t, s, "synthetic-command")
			f.emit(wireMessage{ID: raw("command-native-offer"), Method: "item/commandExecution/requestApproval", Params: raw(map[string]any{
				"threadId": "thread-native", "turnId": "run-native", "itemId": "command", "command": "echo synthetic", "availableDecisions": tc.decisions,
			})})
			view := awaitState(t, s, func(v api.Snapshot) bool { return len(v.Approvals) == 1 })
			a := view.Approvals[0]
			if len(a.Choices) != len(tc.want) {
				t.Fatalf("native decisions lost or invented: %+v", a.Choices)
			}
			for i, c := range a.Choices {
				if c.ID != "decision-"+strconv.Itoa(i) || c.LabelKey == "" {
					t.Fatalf("native order or label lost: %+v", a.Choices)
				}
			}
			if tc.name == "missing" {
				if a.NoticeKey != "chat.nativeOptionsUnavailable" || s.Decide(testContext(t), api.Decision{ID: a.ID, Choice: "acceptForSession"}) == nil {
					t.Fatal("missing native offer invented a grant", a)
				}
			} else if a.Choices[1].Scope != "session" || a.Choices[1].LabelKey != "chat.allowSession" {
				t.Fatal("session option lost native scope", a.Choices)
			}
		})
	}
}
func TestComputerUsePersistMetadataMatchesNativeTUIConditions(t *testing.T) {
	for _, tc := range []struct {
		meta            string
		session, always bool
	}{
		{`"session"`, true, false},
		{`"always"`, false, true},
		{`["unknown",7,"always","session"]`, true, true},
		{`["unknown",null]`, false, false},
		{`{"session":true,"always":true}`, false, false},
	} {
		if approvalPersistOffered(json.RawMessage(tc.meta), "session") != tc.session || approvalPersistOffered(json.RawMessage(tc.meta), "always") != tc.always {
			t.Fatalf("native persist advertisement changed: %s", tc.meta)
		}
	}
}
func TestTransportGenerationPreventsApprovalRaceAfterNativeIDReuse(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	rpc := newTransportOptions(a, nil, true)
	defer rpc.close()
	writeWire(t, b, approvalMessage("reuse"))
	first := <-rpc.events
	writeWire(t, b, wireMessage{Method: "serverRequest/resolved", Params: raw(map[string]string{"requestId": "reuse"})})
	<-rpc.events
	writeWire(t, b, approvalMessage("reuse"))
	next := <-rpc.events
	if next.Sequence == first.Sequence {
		t.Fatal("generation not advanced")
	}
	if err := rpc.respond(testContext(t), first.RequestID, first.Sequence, map[string]string{"decision": "accept"}, nil); err == nil {
		t.Fatal("stale response crossed native generation")
	}
	ctx := testContext(t)
	done := make(chan error, 1)
	go func() {
		done <- rpc.respond(ctx, next.RequestID, next.Sequence, map[string]string{"decision": "decline"}, nil)
	}()
	answer := readWire(t, json.NewDecoder(b))
	if string(answer.Result) != `{"decision":"decline"}` {
		t.Fatal(answer)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
func TestShutdownCancelsPendingObservationWithoutDeadlockAndCleansTerminals(t *testing.T) {
	s, f := sessionPair(t, "block")
	// A private owner must have a durable process identity before Close can
	// confirm that its socket has gone away. The wire fixture has no process.
	endpoint := "unix://" + filepath.Join(t.TempDir(), "shutdown-owner.sock")
	id := ownerProcessIdentity{PID: 1404, Birth: 404}
	s.mu.Lock()
	s.client.owner = &fixtureRetainedOwner{endpoint: endpoint, identity: id}
	s.binding.OwnerEndpoint, s.binding.OwnerProcess = endpoint, &id
	s.ownerLifecycleProbe = func(ownerProcessIdentity) ownerLifecycle { return ownerGone }
	if err := s.save(); err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	s.mu.Unlock()
	ctx := testContext(t)
	receipt := make(chan api.Receipt, 1)
	go func() {
		r, _ := s.Submit(ctx, api.Submission{ID: "pending-shutdown", Text: "synthetic"}, nil)
		receipt <- r
	}()
	<-f.started
	if err := s.Close(ctx); err != nil {
		t.Fatal("owner with a persisted identity and confirmed exit should close", err)
	}
	select {
	case r := <-receipt:
		if r.Outcome != "unknown" {
			t.Fatal(r)
		}
	case <-ctx.Done():
		t.Fatal("shutdown deadlocked behind a pending request")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cleaned != 1 {
		t.Fatal("background cleanup omitted")
	}
}
func TestPermissionProjectionNeverGrantsUnrequestedScope(t *testing.T) {
	s, f := sessionPair(t, "hold")
	sendSynthetic(t, s, "permission-run")
	f.emit(wireMessage{ID: raw(900), Method: "item/permissions/requestApproval", Params: raw(map[string]any{"threadId": "thread-native", "turnId": "run-native", "itemId": "permission", "cwd": "/fixture", "permissions": map[string]any{"fileSystem": map[string]any{"read": []string{"/fixture/only"}, "write": nil}, "network": nil}})})
	view := awaitState(t, s, func(v api.Snapshot) bool { return len(v.Approvals) > 0 })
	if err := s.Decide(testContext(t), api.Decision{ID: view.Approvals[0].ID, Choice: "allow", Answers: map[string][]string{"network": {"true"}}}); err != nil {
		t.Fatal(err)
	}
	response := <-f.answers
	var data struct {
		Permissions map[string]json.RawMessage
		Scope       string
	}
	_ = json.Unmarshal(response.Result, &data)
	if data.Scope != "turn" || len(data.Permissions) != 1 || data.Permissions["network"] != nil {
		t.Fatal("grant expanded")
	}
}
func TestAttachmentCopiesAndFormsValidateBeforeNativeDispatch(t *testing.T) {
	s := NewSession(SessionOptions{Directory: t.TempDir()})
	defer s.cancelLife()
	source := filepath.Join(t.TempDir(), "资料 with spaces.txt")
	if err := os.WriteFile(source, []byte("synthetic only"), 0600); err != nil {
		t.Fatal(err)
	}
	input, err := s.prepareInput(api.Submission{Text: "read"}, []api.InputFile{{Name: filepath.Base(source), Path: source}}, nil)
	if err != nil || len(input) != 2 {
		t.Fatal(err)
	}
	text := input[1]["text"].(string)
	if strings.Contains(text, source) || !strings.Contains(text, ".attachments") {
		t.Fatal("original path used instead of retained copy")
	}
	if _, err = s.prepareInput(api.Submission{}, []api.InputFile{{Name: "dir", Path: t.TempDir()}}, nil); err == nil {
		t.Fatal("directory accepted")
	}
	large := filepath.Join(t.TempDir(), "large")
	f, _ := os.Create(large)
	_ = f.Truncate(maxInputFile + 1)
	f.Close()
	if _, err = s.prepareInput(api.Submission{}, []api.InputFile{{Name: "large", Path: large}}, nil); err == nil {
		t.Fatal("oversize input accepted")
	}
	minimum := float64(1)
	schema := &formSchema{Type: "object", Required: []string{"count"}, Properties: map[string]formField{"count": {Type: "integer", Minimum: &minimum}, "name": {Type: "string", Enum: []string{"allowed"}}}}
	for _, answers := range []map[string][]string{{}, {"count": {"0"}}, {"count": {"1.5"}}, {"count": {"1"}, "name": {"not allowed"}}} {
		if _, err := formAnswers(schema, answers); err == nil {
			t.Fatal("invalid form accepted")
		}
	}
	if _, err := formAnswers(schema, map[string][]string{"count": {"2"}}); err != nil {
		t.Fatal(err)
	}
	if safeWebURL("javascript:alert(1)") || safeWebURL("file:///private/file") {
		t.Fatal("unsafe URL accepted")
	}
}
func TestCorruptBindingNeverCreatesReplacementConversation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "binding.json")
	_ = os.WriteFile(path, []byte("not json"), 0600)
	s := NewSession(SessionOptions{Directory: t.TempDir(), StateFile: path})
	defer s.cancelLife()
	s.start = func(context.Context, Options) (*Client, error) {
		t.Fatal("started despite corrupt binding")
		return nil, errors.New("invalid")
	}
	if s.Connect(testContext(t)) == nil {
		t.Fatal("corrupt binding hidden")
	}
}

func TestUnknownLiveSendIsObservedWithoutRestartingOwner(t *testing.T) {
	s, f := sessionPair(t, "hold")
	sendSynthetic(t, s, "live-submit")
	s.mu.Lock()
	s.binding.Pending = &pendingSubmission{ID: "late-proof"}
	s.state.Phase = "unknown"
	s.update()
	s.mu.Unlock()
	f.mu.Lock()
	f.history = []nativeTurn{{ID: "run-native", Status: "completed", Items: []nativeItem{{ID: "native-user", Type: "userMessage", ClientID: "late-proof"}}}}
	f.mu.Unlock()
	if err := s.Connect(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if view := s.Snapshot(); !view.CanSend || view.LastReceipt.Outcome != "accepted" {
		t.Fatal(view.Phase, view.LastReceipt)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.connections != 1 || f.starts != 1 {
		t.Fatal("live owner replaced or input replayed")
	}
}
func TestLoginCompletionBeforeReplyDoesNotRemainPending(t *testing.T) {
	s, f := sessionPair(t, "hold")
	s.mu.Lock()
	s.state.Connection = "login"
	revision := s.state.Revision
	s.update()
	s.mu.Unlock()
	done := make(chan error, 1)
	go func() { _, err := s.Login(testContext(t)); done <- err }()
	awaitState(t, s, func(v api.Snapshot) bool { return v.Revision > revision+1 })
	close(f.loginReply)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	awaitState(t, s, func(v api.Snapshot) bool { return v.Connection == "ready" && !v.LoginPending })
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.starts != 0 {
		t.Fatal("login recovery replayed work")
	}
}
func TestNonFiniteElicitationAndUnsupportedConstraintsAreNotAccepted(t *testing.T) {
	for _, number := range []string{"NaN", "+Inf", "-Inf"} {
		if _, err := formAnswers(&formSchema{Type: "object", Properties: map[string]formField{"n": {Type: "number"}}}, map[string][]string{"n": {number}}); err == nil {
			t.Fatal(number)
		}
	}
	s, f := sessionPair(t, "hold")
	sendSynthetic(t, s, "form-run")
	f.emit(wireMessage{ID: raw("form-native"), Method: "mcpServer/elicitation/request", Params: raw(map[string]any{"threadId": "thread-native", "mode": "form", "serverName": "fixture", "requestedSchema": map[string]any{"type": "object", "properties": map[string]any{"email": map[string]any{"type": "string", "format": "email"}}}})})
	view := awaitState(t, s, func(v api.Snapshot) bool { return len(v.Approvals) > 0 })
	for _, choice := range view.Approvals[0].Choices {
		if choice.ID == "accept" {
			t.Fatal("constraint silently dropped")
		}
	}
}

func TestLateOlderTerminalCannotCompleteCurrentTurn(t *testing.T) {
	s := NewSession(SessionOptions{Directory: t.TempDir()})
	defer s.cancelLife()
	s.applyTurn(s.binding.ThreadID, nativeTurn{ID: "older", Status: "completed"}, false)
	s.applyTurn(s.binding.ThreadID, nativeTurn{ID: "current", Status: "inProgress"}, false)
	s.applyTurn(s.binding.ThreadID, nativeTurn{ID: "older", Status: "completed"}, false)
	if s.run != "current" || s.state.Phase != "working" {
		t.Fatal("old terminal changed active turn")
	}
}

func TestKnownLocalArtifactHasReadableTextAndOpaqueAction(t *testing.T) {
	dir := t.TempDir()
	s := NewSession(SessionOptions{Directory: dir})
	defer s.cancelLife()
	path := filepath.Join(dir, "result with spaces.txt")
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	s.applyItem(s.binding.ThreadID, "run", nativeItem{ID: "answer", Type: "agentMessage", Text: "Done: [result](<" + path + ">)"}, true)
	view := s.Snapshot().Items[0]
	if view.Text != "Done: result" || view.ChatText != "Done: [result](<"+path+">)" || len(view.Links) != 1 || len(view.Artifacts) != 1 {
		t.Fatal(view)
	}
	if actual, err := s.Artifact(view.Links[0].File.ID); err != nil || filepath.Base(actual) != filepath.Base(path) {
		t.Fatal(actual, err)
	}
}

func TestBoundTemporaryArtifactCanBeExplicitlyLinkedButPathAloneCannot(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "Work")
	if err := os.Mkdir(work, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "generated.md")
	if err := os.WriteFile(path, []byte("# generated"), 0600); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, "binding.json")
	s := NewSession(SessionOptions{Directory: work, StateFile: state})
	defer s.cancelLife()
	link := "[generated](<" + path + ">)"
	s.applyItem(s.binding.ThreadID, "turn", nativeItem{ID: "unbound", Type: "agentMessage", Text: link}, true)
	if item := s.Snapshot().Items[0]; len(item.Links) != 0 || item.Text != link {
		t.Fatalf("path granted authority: %+v", item)
	}
	s.applyItem(s.binding.ThreadID, "turn", nativeItem{ID: "change", Type: "fileChange", Status: "completed", Changes: []nativeChange{{Path: path}}}, true)
	s.applyItem(s.binding.ThreadID, "turn", nativeItem{ID: "reply", Type: "agentMessage", Text: link}, true)
	items := s.Snapshot().Items
	if items[1].Kind != "activity" || len(items[1].Artifacts) != 1 || len(items[2].Links) != 1 || items[2].ChatText != link || items[2].Text != "generated" || items[2].Links[0].File.ID != items[1].Artifacts[0].ID {
		t.Fatalf("bound temp projection: %+v", items)
	}
	reopened := NewSession(SessionOptions{Directory: work, StateFile: state})
	defer reopened.cancelLife()
	if got, err := reopened.Artifact(items[2].Links[0].File.ID); err != nil || got != path {
		t.Fatalf("binding did not persist: %v", err)
	}
	escaping := filepath.Join(root, "outside.md")
	if err := os.Symlink("/etc/hosts", escaping); err == nil {
		s.applyItem(s.binding.ThreadID, "turn", nativeItem{ID: "symlink-change", Type: "fileChange", Status: "completed", Changes: []nativeChange{{Path: escaping}}}, true)
		s.applyItem(s.binding.ThreadID, "turn", nativeItem{ID: "symlink-reply", Type: "agentMessage", Text: "[outside](<" + escaping + ">)"}, true)
		last := s.Snapshot().Items[len(s.Snapshot().Items)-1]
		if len(last.Links) != 0 {
			t.Fatalf("symlink escaped temporary boundary: %+v", last)
		}
	}
}

func TestSkillCitationLineResolvesAndSurvivesRestart(t *testing.T) {
	root := t.TempDir()
	notebook := filepath.Join(root, "Notebook")
	skillDir := filepath.Join(root, "app-skills", "bot-core")
	linkDir := filepath.Join(notebook, ".agents", "skills")
	for _, dir := range []string{skillDir, linkDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	skill := filepath.Join(skillDir, "SKILL.md")
	if err := os.WriteFile(skill, []byte("# Core\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(skillDir, filepath.Join(linkDir, "bot-core")); err != nil {
		t.Skipf("skill symlink unavailable: %v", err)
	}
	linkedSkill := filepath.Join(linkDir, "bot-core", "SKILL.md")
	state := filepath.Join(root, "conversation.json")
	s := NewSession(SessionOptions{Directory: notebook, StateFile: state})
	defer s.cancelLife()
	s.applyItem(s.binding.ThreadID, "turn", nativeItem{ID: "reply", Type: "agentMessage", Text: "[SKILL.md:47](" + linkedSkill + ":47)"}, true)
	view := s.Snapshot().Items[0]
	if view.Text != "SKILL.md:47" || view.ChatText != "[SKILL.md:47]("+linkedSkill+":47)" || len(view.Links) != 1 || view.Links[0].File.Name != "SKILL.md:47" {
		t.Fatal(view)
	}
	got, err := s.Artifact(view.Links[0].File.ID)
	if err != nil || got != linkedSkill {
		t.Fatal(got, err)
	}
	reopened := NewSession(SessionOptions{Directory: notebook, StateFile: state})
	defer reopened.cancelLife()
	got, err = reopened.Artifact(view.Links[0].File.ID)
	if err != nil || got != linkedSkill {
		t.Fatal("persisted citation", got, err)
	}
	// Older SQLite rows kept the opaque ID but not the Runtime's path map.
	legacy := opaque("artifact", linkedSkill+":108")
	got, err = reopened.Artifact(legacy)
	if err != nil || got != linkedSkill {
		t.Fatal("legacy citation", got, err)
	}
	if _, err := reopened.Artifact(opaque("artifact", filepath.Join(root, "private.txt")+":108")); err == nil {
		t.Fatal("unbound citation accepted")
	}
}

func TestReadSnapshotCannotOverwriteAlreadyStreamedText(t *testing.T) {
	s, f := sessionPair(t, "hold")
	sendSynthetic(t, s, "first-live-input")
	s.mu.Lock()
	s.applyItem(s.binding.ThreadID, "run-native", nativeItem{ID: "streaming", Type: "agentMessage", Text: "new streamed text"}, false)
	s.binding.Pending = &pendingSubmission{ID: "late-steer"}
	s.state.Phase = "unknown"
	s.update()
	s.mu.Unlock()
	f.mu.Lock()
	f.history = []nativeTurn{{ID: "run-native", Status: "inProgress", Items: []nativeItem{{ID: "steered", Type: "userMessage", ClientID: "late-steer"}, {ID: "streaming", Type: "agentMessage", Text: "old snapshot"}}}}
	f.mu.Unlock()
	if err := s.Connect(testContext(t)); err != nil {
		t.Fatal(err)
	}
	view := s.Snapshot()
	if !view.CanSteer {
		t.Fatal("native receipt not reconciled")
	}
	for _, item := range view.Items {
		if item.Kind == "assistant" && item.Text != "new streamed text" {
			t.Fatal("snapshot overwrote live stream")
		}
	}
}
func TestInterruptedTurnDoesNotLeaveUnfinishedToolAsRunning(t *testing.T) {
	s := NewSession(SessionOptions{Directory: t.TempDir()})
	defer s.cancelLife()
	s.applyTurn(s.binding.ThreadID, nativeTurn{ID: "run", Status: "inProgress"}, false)
	s.applyItem(s.binding.ThreadID, "run", nativeItem{ID: "tool", Type: "commandExecution", Status: "inProgress"}, false)
	s.applyTurn(s.binding.ThreadID, nativeTurn{ID: "run", Status: "interrupted"}, false)
	if view := s.Snapshot(); view.Phase != "interrupted" || view.Items[0].Status != "unconfirmed" {
		t.Fatal(view.Phase, view.Items)
	}
	s.applyItem(s.binding.ThreadID, "run", nativeItem{ID: "tool", Type: "commandExecution", Status: "completed"}, true)
	if s.Snapshot().Items[0].Status != "completed" {
		t.Fatal("late native receipt lost")
	}
}

func TestFileApprovalCarriesNativeDiffAndDenial(t *testing.T) {
	s, f := sessionPair(t, "hold")
	sendSynthetic(t, s, "file-approval")
	f.emit(wireMessage{Method: "item/started", Params: raw(map[string]any{"threadId": "thread-native", "turnId": "run-native", "item": nativeItem{ID: "file-native", Type: "fileChange", Changes: []nativeChange{{Path: "/fixture/result.txt", Diff: "+synthetic"}}}})})
	f.emit(wireMessage{ID: raw(88), Method: "item/fileChange/requestApproval", Params: raw(map[string]string{"threadId": "thread-native", "turnId": "run-native", "itemId": "file-native"})})
	v := awaitState(t, s, func(v api.Snapshot) bool { return len(v.Approvals) == 1 })
	if !strings.Contains(v.Approvals[0].Details, "/fixture/result.txt") || !strings.Contains(v.Approvals[0].Details, "+synthetic") {
		t.Fatal("file approval context omitted")
	}
	if err := s.Decide(testContext(t), api.Decision{ID: v.Approvals[0].ID, Choice: "decline"}); err != nil {
		t.Fatal(err)
	}
	response := <-f.answers
	if string(response.ID) != "88" || string(response.Result) != `{"decision":"decline"}` {
		t.Fatal("denial misrouted")
	}
}

func TestFileApprovalWithOmittedDiffRequiresDesktopReview(t *testing.T) {
	s, f := sessionPair(t, "hold")
	sendSynthetic(t, s, "large-file-approval")
	item := nativeItem{ID: "file-native", Type: "fileChange", Changes: []nativeChange{
		{Path: "a", Diff: "+visible"},
		{Path: "b", Diff: strings.Repeat("+", (64<<10)+1)},
	}}
	f.emit(wireMessage{Method: "item/started", Params: raw(map[string]any{"threadId": "thread-native", "turnId": "run-native", "item": item})})
	f.emit(wireMessage{ID: raw(88), Method: "item/fileChange/requestApproval", Params: raw(map[string]string{"threadId": "thread-native", "turnId": "run-native", "itemId": item.ID})})
	a := awaitState(t, s, func(v api.Snapshot) bool { return len(v.Approvals) == 1 }).Approvals[0]
	if textchannel.ChannelActionable(a) || a.NoticeKey != "chat.workbenchDiffTruncated" || !strings.Contains(a.Details, "+visible") || len(a.Choices) != 4 {
		t.Fatal("missing diff can be approved from a partial disclosure or changed the native options")
	}
}

func TestNativeReceiptSurvivesHostCrashBeforeChatAcknowledgement(t *testing.T) {
	s, _ := sessionPair(t, "early-terminal")
	in := api.Submission{ID: "chat-durable-receipt", Text: "synthetic user input"}
	r, err := s.Submit(testContext(t), in, nil)
	if err != nil || r.Outcome != "accepted" {
		t.Fatal(r, err)
	}
	restored := NewSession(s.opts)
	t.Cleanup(func() { _ = restored.Close(testContext(t)) })
	if got := restored.Snapshot().LastReceipt; got.ID != in.ID || got.Outcome != "accepted" {
		t.Fatal("lost confirmed native acceptance", got)
	}
	// Recovery can reconcile the host journal without needing another model turn.
	restored.start = func(context.Context, Options) (*Client, error) {
		t.Fatal("receipt lookup started Runtime")
		return nil, nil
	}
	r, err = restored.Submit(testContext(t), in, nil)
	if err != nil || r.Outcome != "accepted" {
		t.Fatal("duplicate message was not reconciled", r, err)
	}
}

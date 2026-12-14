package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localipc"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

type workerResultDeliveryTasks struct {
	compactTasks
	messages  []api.TaskConversationMessage
	confirmed chan workerread.Proof
	entered   chan struct{}
	canceled  chan struct{}
	block     bool
	calls     atomic.Int32
}

func (p *workerResultDeliveryTasks) ReadTaskConversation(ctx context.Context, _ string) (api.TaskConversation, error) {
	p.calls.Add(1)
	if p.entered != nil {
		p.entered <- struct{}{}
	}
	if p.block {
		<-ctx.Done()
		if p.canceled != nil {
			close(p.canceled)
		}
		return api.TaskConversation{}, ctx.Err()
	}
	messages := p.messages
	if messages == nil {
		messages = []api.TaskConversationMessage{{ID: "worker-final", Role: "assistant", Text: "Fixture final answer"}}
	}
	read := workerread.FromContext(ctx)
	read.ResultFingerprint = workerread.ResultFingerprint("turn", messages)
	required := workerread.Delivered(messages)
	read.Collection = &workerread.Collection{Key: "fixture-owned-revision", Required: required}
	read.Confirm = func(proof workerread.Proof) { p.confirmed <- proof }
	return api.TaskConversation{Status: "completed", Messages: messages}, nil
}

func TestCompletedReadShrinksOnlyOversizedPages(t *testing.T) {
	r, _, _ := fixture(t)
	f := &workerResultDeliveryTasks{confirmed: make(chan workerread.Proof, 2)}
	for i := range 10 {
		f.messages = append(f.messages, api.TaskConversationMessage{ID: fmt.Sprint(i), Role: "assistant", Text: strings.Repeat("<", 128<<10)})
	}
	r.ConfigureTasks(f, nil)
	read := func(q map[string]any) api.ToolResult {
		t.Helper()
		q["type"], q["task"], q["view"] = "read", "owned", "history"
		before := f.calls.Load()
		out := r.CallTool(t.Context(), "bot_tasks", encoded(map[string]any{"request": q}))
		if f.calls.Load() != before+1 || len(encoded(out.StructuredContent)) > modelOutputBudget {
			t.Fatal("owner reread or unbounded page")
		}
		return out
	}
	first := read(map[string]any{})
	page, _ := first.StructuredContent["data"].(map[string]any)
	expected := map[string]any{"status": "completed", "messages": f.messages[:9], "nextOffset": 9}
	if first.IsError || page["sha256"] != interactionFingerprint(expected) || page["nextCursor"] == nil || first.OnDelivery == nil {
		t.Fatal("aggregate overflow did not yield the first nine messages and nextOffset", first.StructuredContent["error"])
	}
	first.OnDelivery(true)
	next := read(map[string]any{"view": "full", "cursor": page["nextCursor"]})
	part, _ := next.StructuredContent["data"].(map[string]any)
	if next.IsError || part["sha256"] != page["sha256"] || part["offset"] != len(str(page, "json")) {
		t.Fatal("restarted the reduced page")
	}
	tail := read(map[string]any{"offset": 9})
	last, _ := tail.StructuredContent["data"].(map[string]any)
	if tail.IsError || last["sha256"] != interactionFingerprint(map[string]any{"status": "completed", "messages": f.messages[9:]}) {
		t.Fatal("lost the tail")
	}
	preview := read(map[string]any{"view": "preview"}).StructuredContent["data"].(map[string]any)
	if preview["nextCursor"] == nil || read(map[string]any{"cursor": preview["nextCursor"]}).IsError {
		t.Fatal("lost old folded cursor on oversized page")
	}
	f.messages[0].Text = "changed"
	if stale := read(map[string]any{"cursor": page["nextCursor"]}); !stale.IsError || stale.OnDelivery != nil {
		t.Fatal("accepted a stale page")
	}

	// A complete short prefix must not count the omitted message as delivered.
	f.messages = []api.TaskConversationMessage{{ID: "small", Role: "assistant", Text: "done"}, {ID: "oversized", Role: "assistant", Text: strings.Repeat("x", 7<<20)}}
	prefix := read(map[string]any{})
	if prefix.IsError || prefix.OnDelivery == nil || prefix.StructuredContent["data"].(map[string]any)["nextOffset"] != 1 {
		t.Fatal("no short prefix")
	}
	prefix.OnDelivery(true)
	if out := read(map[string]any{"offset": 1}); !out.IsError || !strings.Contains(out.Content[0]["text"], "message_too_large") || out.OnDelivery != nil || len(f.confirmed) != 0 {
		t.Fatal("oversized single message was lost or acknowledged")
	}
}

type rejectToolResponse struct {
	io.Writer
}

func (w rejectToolResponse) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("Fixture final answer")) {
		return 0, io.ErrClosedPipe
	}
	return w.Writer.Write(p)
}

func TestPrivateBridgeConfirmsWorkerResultAfterStdioWrite(t *testing.T) {
	const request = `{"jsonrpc":"2.0","id":1,"method":"initialize"}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"bot_tasks","arguments":{"request":{"type":"read","task":"owned"}}}}
`
	for _, delivered := range []bool{true, false} {
		t.Run(fmt.Sprintf("delivered=%t", delivered), func(t *testing.T) {
			r, _, _ := fixture(t)
			confirmed := make(chan workerread.Proof, 1)
			if err := r.ConfigureTasks(&workerResultDeliveryTasks{confirmed: confirmed}, nil); err != nil {
				t.Fatal(err)
			}
			b, err := Serve(r)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			env := b.Config("fixture").Env
			var out bytes.Buffer
			var writer io.Writer = &out
			if !delivered {
				writer = rejectToolResponse{writer}
			}
			err = runStdio(strings.NewReader(request), writer, func(key string) string { return env[key] })
			if !delivered {
				if !errors.Is(err, io.ErrClosedPipe) {
					t.Fatal("fixture did not interrupt the result write", err)
				}
				b.Close()
				if len(confirmed) != 0 {
					t.Fatal("interrupted result was acknowledged")
				}
				return
			}
			if err != nil || !strings.Contains(out.String(), "Fixture final answer") || strings.Contains(out.String(), "awaitDelivery") {
				t.Fatal("MCP result was not delivered unchanged", err)
			}
			select {
			case proof := <-confirmed:
				if len(proof) != 1 || proof["worker-final"] == "" {
					t.Fatal("incorrect delivery proof")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("successful stdio delivery was not acknowledged")
			}
		})
	}
}

func TestWorkerResultChunkDeliveryCoversEveryByte(t *testing.T) {
	var deliveries workerResultDeliveries
	key := workerResultDeliveryKey{task: "original-task", observation: "owner-thread-revision"}
	first := workerread.Proof{"first": "first-digest"}
	second := workerread.Proof{"second": "second-digest"}
	required := workerread.Proof{"first": first["first"], "second": second["second"]}
	now := time.Now()
	if got := deliveries.record(key, required, first, resultDeliveryChunk{}, now); got != nil {
		t.Fatal("first page alone covered the collection")
	}
	// Two bridge goroutines may report the end and the beginning before the middle.
	for _, span := range []resultByteRange{{8, 12}, {0, 4}, {0, 4}} {
		now = now.Add(4 * time.Minute)
		if got := deliveries.record(key, required, second, resultDeliveryChunk{digest: "page", span: span, total: 12}, now); got != nil {
			t.Fatal("acknowledged a result while its page still had a gap")
		}
	}
	if got := deliveries.record(key, required, second, resultDeliveryChunk{digest: "page", span: resultByteRange{4, 8}, total: 12}, now); !required.CoveredBy(got) {
		t.Fatal("did not acknowledge a complete lossless collection")
	}
}

func sizedBotTasksRequest(t *testing.T, token string, targetJSONBytes int) (toolRequest, json.RawMessage) {
	t.Helper()
	args := json.RawMessage(`{"request":{"type":"read","task":"owned"}}`)
	req := toolRequest{
		Token:          token,
		ID:             json.RawMessage(`""`),
		Name:           "bot_tasks",
		Arguments:      args,
		Version:        2,
		ReportDelivery: true,
	}
	base, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	pad := targetJSONBytes - len(base)
	if pad < 0 {
		t.Fatalf("target JSON size %d is smaller than base request %d", targetJSONBytes, len(base))
	}
	idRaw, err := json.Marshal(strings.Repeat("a", pad))
	if err != nil {
		t.Fatal(err)
	}
	req.ID = idRaw
	encoded, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) != targetJSONBytes {
		t.Fatalf("encoded request length = %d, want %d", len(encoded), targetJSONBytes)
	}
	return req, idRaw
}

func TestPrivateBridgeConfirmsWorkerResultAtJSONDecoderBoundary(t *testing.T) {
	for _, size := range []int{511, 512, 513, 1536} {
		for _, delivered := range []bool{true, false} {
			t.Run(fmt.Sprintf("bytes=%d/delivered=%t", size, delivered), func(t *testing.T) {
				r, _, _ := fixture(t)
				confirmed := make(chan workerread.Proof, 1)
				if err := r.ConfigureTasks(&workerResultDeliveryTasks{confirmed: confirmed}, nil); err != nil {
					t.Fatal(err)
				}
				b, err := Serve(r)
				if err != nil {
					t.Fatal(err)
				}
				defer b.Close()
				env := b.Config("fixture").Env
				_, idRaw := sizedBotTasksRequest(t, env["CAELIS_BOT_TOKEN"], size)
				request := fmt.Sprintf(
					"{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\"}\n"+
						"{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}\n"+
						"{\"jsonrpc\":\"2.0\",\"id\":%s,\"method\":\"tools/call\",\"params\":{\"name\":\"bot_tasks\",\"arguments\":{\"request\":{\"type\":\"read\",\"task\":\"owned\"}}}}\n",
					string(idRaw),
				)
				var out bytes.Buffer
				var writer io.Writer = &out
				if !delivered {
					writer = rejectToolResponse{writer}
				}
				err = runStdio(strings.NewReader(request), writer, func(key string) string { return env[key] })
				if !delivered {
					if !errors.Is(err, io.ErrClosedPipe) {
						t.Fatal("fixture did not interrupt the result write", err)
					}
					b.Close()
					if len(confirmed) != 0 {
						t.Fatal("interrupted result was acknowledged")
					}
					return
				}
				if err != nil || !strings.Contains(out.String(), "Fixture final answer") || strings.Contains(out.String(), "awaitDelivery") {
					t.Fatalf("MCP result was not delivered unchanged: err=%v out=%s", err, out.String())
				}
				select {
				case proof := <-confirmed:
					if len(proof) != 1 || proof["worker-final"] == "" {
						t.Fatal("incorrect delivery proof")
					}
				case <-time.After(3 * time.Second):
					t.Fatalf("successful stdio delivery at %d-byte JSON boundary was not acknowledged", size)
				}
			})
		}
	}
}

func TestPrivateBridgeCancelsWorkerReadOnCallerLossAtJSONDecoderBoundary(t *testing.T) {
	r, _, _ := fixture(t)
	tasks := &workerResultDeliveryTasks{
		confirmed: make(chan workerread.Proof, 1),
		entered:   make(chan struct{}, 1),
		canceled:  make(chan struct{}),
		block:     true,
	}
	if err := r.ConfigureTasks(tasks, nil); err != nil {
		t.Fatal(err)
	}
	b, err := Serve(r)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	req, _ := sizedBotTasksRequest(t, b.token, 512)
	conn, err := localipc.Dial(b.listener.Endpoint(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		t.Fatal(err)
	}
	select {
	case <-tasks.entered:
	case <-time.After(time.Second):
		t.Fatal("bot_tasks read never entered")
	}
	select {
	case <-tasks.canceled:
		t.Fatal("trailing newline at JSON decoder boundary canceled an active bot_tasks request")
	case <-time.After(100 * time.Millisecond):
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-tasks.canceled:
	case <-time.After(time.Second):
		t.Fatal("caller disconnect did not cancel the active bot_tasks request")
	}
	if len(tasks.confirmed) != 0 {
		t.Fatal("canceled request was acknowledged")
	}
}

func TestPrivateBridgeRetainsRequestSizeLimit(t *testing.T) {
	t.Run("max-allowed", func(t *testing.T) {
		r, _, _ := fixture(t)
		confirmed := make(chan workerread.Proof, 1)
		tasks := &workerResultDeliveryTasks{confirmed: confirmed}
		if err := r.ConfigureTasks(tasks, nil); err != nil {
			t.Fatal(err)
		}
		b, err := Serve(r)
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()

		req, _ := sizedBotTasksRequest(t, b.token, maxBridgeRequestBytes)
		out, uncertain := forwardOnce(b.listener.Endpoint(), req)
		if uncertain || out.IsError || out.OnDelivery == nil {
			t.Fatalf("max-sized bridge request failed: uncertain=%t out=%+v", uncertain, out)
		}
		out.OnDelivery(true)
		select {
		case proof := <-confirmed:
			if len(proof) != 1 || proof["worker-final"] == "" {
				t.Fatal("incorrect delivery proof at max request size")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("max-sized bridge delivery was not acknowledged")
		}
	})

	t.Run("oversized-rejected", func(t *testing.T) {
		r, _, _ := fixture(t)
		tasks := &workerResultDeliveryTasks{confirmed: make(chan workerread.Proof, 1)}
		if err := r.ConfigureTasks(tasks, nil); err != nil {
			t.Fatal(err)
		}
		b, err := Serve(r)
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()

		req, _ := sizedBotTasksRequest(t, b.token, maxBridgeRequestBytes+1)
		conn, err := localipc.Dial(b.listener.Endpoint(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(time.Second))
		if err := json.NewEncoder(conn).Encode(req); err == nil {
			var reply bridgeToolResult
			if err := json.NewDecoder(conn).Decode(&reply); err == nil {
				t.Fatalf("oversized bridge request unexpectedly succeeded: %+v", reply)
			}
		}
		b.Close()
		if tasks.calls.Load() != 0 || len(tasks.confirmed) != 0 {
			t.Fatalf("oversized bridge request reached tool handler: calls=%d confirmed=%d", tasks.calls.Load(), len(tasks.confirmed))
		}
	})
}

func TestReadDeliveryMarker(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
		want  bool
	}{
		{name: "raw marker", input: []byte{toolDelivered}, want: true},
		{name: "lf then marker", input: []byte{'\n', toolDelivered}, want: true},
		{name: "crlf then marker", input: []byte{'\r', '\n', toolDelivered}, want: true},
		{name: "empty eof", input: nil, want: false},
		{name: "lf then eof", input: []byte{'\n'}, want: false},
		{name: "cr without lf", input: []byte{'\r', toolDelivered}, want: false},
		{name: "double lf rejected", input: []byte{'\n', '\n', toolDelivered}, want: false},
		{name: "wrong byte after lf", input: []byte{'\n', 0}, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := readDeliveryMarker(bytes.NewReader(tc.input)); got != tc.want {
				t.Fatalf("readDeliveryMarker(%q) = %t, want %t", tc.input, got, tc.want)
			}
		})
	}
}

func TestFullTaskReportNeedsAllChunksOfOneResult(t *testing.T) {
	r, _, _ := fixture(t)
	confirmed, native := 0, 0
	deliver := func(fingerprint string, idx int, success bool) {
		t.Helper()
		read := &workerread.Scope{ResultFingerprint: fingerprint, ConfirmReport: func() { confirmed++ }}
		out := api.ToolResult{StructuredContent: map[string]any{"data": map[string]any{
			"encoding": "json-chunk", "sha256": "page", "offset": idx, "totalBytes": 2, "json": "x",
		}}, OnDelivery: onceDelivery(func() { native++ })}
		reply := r.taskReportValue(t.Context(), "owned", read, 0, 1, 1, out)
		reply.OnDelivery(success)
		reply.OnDelivery(true)
	}
	deliver("first", 1, true)
	deliver("second", 0, true)
	deliver("first", 0, false)
	if confirmed != 0 || native != 2 {
		t.Fatalf("incomplete read confirmed=%d native=%d", confirmed, native)
	}
	deliver("first", 0, true)
	if confirmed != 1 || native != 3 {
		t.Fatalf("complete read confirmed=%d native=%d", confirmed, native)
	}
}

func TestTaskReportDeliveryProgress(t *testing.T) {
	for _, test := range []struct {
		name    string
		chunks  int
		step    time.Duration
		pages   int
		missing int
		want    int
	}{
		{"one page over ten minutes", 69, 9 * time.Second, 1, -1, 1},
		{"next page at ten minutes", 10, time.Minute, 2, -1, 1},
		{"missing middle chunk", 69, 9 * time.Second, 1, 34, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			now := time.Unix(0, 0)
			r := &Runtime{now: func() time.Time { return now }}
			confirmed := 0
			read := &workerread.Scope{ResultFingerprint: "turn-a", ConfirmReport: func() { confirmed++ }}
			for i := range test.chunks {
				data := map[string]any{"encoding": "json-chunk", "sha256": "page", "offset": i, "json": "x", "totalBytes": test.chunks}
				out := api.ToolResult{StructuredContent: map[string]any{"data": data}}
				reply := r.taskReportValue(t.Context(), "owned", read, 0, 1, test.pages, out)
				reply.OnDelivery(i != test.missing)
				if (test.pages > 1 || i+1 < test.chunks) && confirmed != 0 {
					t.Fatal("confirmed an incomplete result")
				}
				now = now.Add(test.step)
			}
			if test.pages > 1 {
				r.taskReportValue(t.Context(), "owned", read, 1, 1, test.pages, api.ToolResult{}).OnDelivery(true)
			}
			if confirmed != test.want {
				t.Fatalf("confirmations=%d, want %d", confirmed, test.want)
			}
		})
	}
}

func TestTaskReportIdleExpiryNeedsNewCoverage(t *testing.T) {
	// The first page has two chunks. The remaining pages fit in one reply each.
	type reply struct {
		fingerprint string
		page, part  int
		delivered   bool
	}
	first := reply{"a", 0, 0, true}
	second := reply{"a", 0, 1, true}
	next := reply{"a", 1, 0, true}
	for _, test := range []struct {
		name          string
		partial       bool
		atNineMinutes reply
		want          int
	}{
		{"duplicate chunk", true, first, 0},
		{"already delivered page", false, first, 0},
		{"other execution", false, reply{"b", 1, 0, true}, 0},
		{"failed delivery", false, reply{"a", 1, 0, false}, 0},
		{"new page", false, next, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			start := time.Unix(0, 0)
			now := start
			r := &Runtime{now: func() time.Time { return now }}
			confirmed := 0
			deliver := func(v reply) {
				read := &workerread.Scope{ResultFingerprint: v.fingerprint, ConfirmReport: func() { confirmed++ }}
				var out api.ToolResult
				if v.page == 0 {
					data := map[string]any{"encoding": "json-chunk", "sha256": "first", "offset": v.part, "json": "x", "totalBytes": 2}
					out.StructuredContent = map[string]any{"data": data}
				}
				r.taskReportValue(t.Context(), "owned", read, v.page, 1, 3, out).OnDelivery(v.delivered)
			}
			deliver(first)
			if !test.partial {
				deliver(second)
			}
			now = start.Add(9 * time.Minute)
			deliver(test.atNineMinutes)
			now = start.Add(10 * time.Minute)
			if test.partial {
				deliver(second)
			}
			deliver(next)
			deliver(reply{"a", 2, 0, true})
			if confirmed != test.want {
				t.Fatalf("confirmations=%d, want %d", confirmed, test.want)
			}
		})
	}
}

func TestResultDeliveryBoundsDoNotRenewRejectedProgress(t *testing.T) {
	var d workerResultDeliveries
	start := time.Unix(0, 0)
	key := workerResultDeliveryKey{"owned", "turn-a"}
	page := resultDeliveryChunk{"messages", resultByteRange{0, 1}, 2}
	add := func(k workerResultDeliveryKey, digest string, offset int, now time.Time) {
		t.Helper()
		chunk := resultDeliveryChunk{digest, resultByteRange{offset, offset + 1}, 3 * resultDeliveryLimit}
		if d.recordPage(k, page, chunk, now) {
			t.Fatal("incomplete page confirmed")
		}
	}
	// Fill the three independent limits with disjoint bytes, pages and reads.
	for i := range resultDeliveryLimit {
		add(key, "first", 2*i, start)
		if i != 0 {
			add(key, fmt.Sprint(i), 0, start)
			add(workerResultDeliveryKey{"owned", fmt.Sprint(i)}, "first", 0, start)
		}
	}
	later := start.Add(9 * time.Minute)
	extra := workerResultDeliveryKey{"owned", "extra"}
	add(key, "first", 2*resultDeliveryLimit, later)
	add(key, "extra", 0, later)
	add(extra, "first", 0, later)
	read := d.reads[key]
	if len(d.reads) != resultDeliveryLimit || d.reads[extra] != nil || len(read.chunks) != resultDeliveryLimit || len(read.chunks["first"]) != resultDeliveryLimit {
		t.Fatal("overflow changed retained coverage")
	}
	add(extra, "first", 0, start.Add(10*time.Minute))
	if len(d.reads) != 1 || d.reads[extra] == nil {
		t.Fatal("idle records were not reclaimed")
	}
}

func TestWorkerResultProofExpiresAfterLastNewMessage(t *testing.T) {
	var d workerResultDeliveries
	key := workerResultDeliveryKey{"owned", "turn-a"}
	required := workerread.Proof{"a": "first", "b": "second", "c": "third"}
	deliver := func(minute int, id string) workerread.Proof {
		now := time.Unix(int64(minute)*60, 0)
		return d.record(key, required, workerread.Proof{id: required[id]}, resultDeliveryChunk{}, now)
	}
	if deliver(0, "a") != nil || deliver(9, "b") != nil || deliver(18, "b") != nil || deliver(19, "c") != nil {
		t.Fatal("a repeated proof renewed the idle window")
	}
	if deliver(20, "a") != nil || !required.CoveredBy(deliver(21, "b")) {
		t.Fatal("fresh coverage did not require every message after expiry")
	}
}

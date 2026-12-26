package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

func TestQueuedResponseRechecksNativeRequestAfterWriterWait(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	conn := &writeObserved{Conn: client, entered: make(chan struct{})}
	rpc := newTransportOptions(conn, nil, true)
	defer rpc.close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	writeWire(t, server, approvalMessage("reuse"))
	first := <-rpc.events

	// The decision is submitted while another frame owns the writer. The
	// server then resolves the original and reuses its ID before our write.
	<-rpc.writeToken
	queued := &admissionContext{Context: ctx, entered: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		done <- rpc.respond(queued, first.RequestID, first.Sequence, map[string]string{"decision": "accept"}, nil)
	}()
	<-queued.entered
	writeWire(t, server, wireMessage{Method: "serverRequest/resolved", Params: raw(map[string]string{"requestId": "reuse"})})
	<-rpc.events
	writeWire(t, server, approvalMessage("reuse"))
	next := <-rpc.events
	rpc.writeToken <- struct{}{}
	select {
	case <-conn.entered:
		t.Fatal("old approval reached the writer after the native request ID was reused")
	case err := <-done:
		if request, ok := errors.AsType[*RequestError](err); !ok || request.OutcomeUnknown {
			t.Fatalf("old approval should fail before dispatch: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("queued approval did not leave the writer")
	}

	go func() {
		done <- rpc.respond(ctx, next.RequestID, next.Sequence, map[string]string{"decision": "decline"}, nil)
	}()
	answer := readWire(t, json.NewDecoder(server))
	if err := <-done; err != nil || string(answer.ID) != `"reuse"` || string(answer.Result) != `{"decision":"decline"}` {
		t.Fatal("current approval lost its original target", err)
	}
}

func sendOversizedFrame(t *testing.T, server net.Conn, fields string) {
	t.Helper()
	// The ID and method may appear after the projection limit.
	if _, err := fmt.Fprintf(server, "{\"padding\":\"%s\",%s}\n", strings.Repeat("x", maxWireFrame), fields); err != nil {
		t.Fatal(err)
	}
}

func TestOmittedRequestCannotConsumeSameIDClientReceipt(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	rpc := newTransportOptions(client, nil, true)
	defer rpc.close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan response, 1)
	go func() {
		result, err := rpc.call(ctx, "turn/start", nil)
		done <- response{result: result, err: err}
	}()
	out := readWire(t, json.NewDecoder(server))
	const method = "item/commandExecution/requestApproval"
	sendOversizedFrame(t, server, fmt.Sprintf(`"method":%q,"id":%s,"params":{}`, method, out.ID))
	notice := <-rpc.events
	var omitted struct {
		Method    string          `json:"method"`
		RequestID json.RawMessage `json:"requestId"`
	}
	if notice.Method != "bot/projection/omitted" || len(notice.RequestID) != 0 || json.Unmarshal(notice.Params, &omitted) != nil ||
		omitted.Method != method || string(omitted.RequestID) != string(out.ID) {
		t.Fatal("omitted request lost its identity or became actionable")
	}
	writeWire(t, server, wireMessage{ID: out.ID, Result: raw("original-receipt")})
	if reply := <-done; reply.err != nil || string(reply.result) != `"original-receipt"` {
		t.Error("server request displaced a client receipt", reply.err)
	}

	// An omitted request is still outstanding. A subsequent frame cannot
	// silently turn it into an actionable request under the same native ID.
	writeWire(t, server, wireMessage{ID: out.ID, Method: method, Params: raw(map[string]string{})})
	select {
	case <-rpc.done:
	case <-rpc.events:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if !errors.Is(rpc.cause(), ErrDuplicateRequest) {
		t.Fatal("omitted request ID was reused without native resolution")
	}
}

func TestOmittedResponsePreservesDispatchedOutcome(t *testing.T) {
	rpc, server := pair(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := rpc.call(ctx, "config/value/write", nil)
		done <- err
	}()
	out := readWire(t, json.NewDecoder(server))
	sendOversizedFrame(t, server, fmt.Sprintf(`"id":%s,"result":{}`, out.ID))
	err := <-done
	request, ok := errors.AsType[*RequestError](err)
	if !ok || !request.OutcomeUnknown || request.Method != out.Method || !errors.Is(err, ErrFrameTooLarge) || rpc.cause() != nil {
		t.Fatal("unreadable reply did not retain its dispatched request", err)
	}
}

func TestOmissionCannotSilentlyOverflowQueue(t *testing.T) {
	rpc, server := pair(t)
	for range maxQueuedEvents {
		if !rpc.enqueue(Notification{Method: "item/event"}) {
			t.Fatal("unexpected early queue overflow")
		}
	}
	sendOversizedFrame(t, server, `"method":"turn/completed","params":{}`)
	server.Close()
	<-rpc.done
	if !errors.Is(rpc.cause(), ErrEventOverflow) {
		t.Fatal("omission was silently discarded", rpc.cause())
	}
}

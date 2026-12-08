package websurface

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
)

type receiptEngine struct {
	api.Engine
	mu    sync.Mutex
	view  api.Snapshot
	calls int
}

func (*receiptEngine) Close(context.Context) error { return nil }
func (e *receiptEngine) Snapshot() api.Snapshot    { e.mu.Lock(); defer e.mu.Unlock(); return e.view }
func (e *receiptEngine) set(owner, id, outcome string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.view = api.Snapshot{RuntimeOwner: owner, Connection: "ready", CanSend: true, LastReceipt: api.Receipt{ID: id, Outcome: outcome}}
}
func (e *receiptEngine) Submit(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls++
	e.view.LastReceipt = api.Receipt{ID: in.ID, Outcome: "unknown"}
	return e.view.LastReceipt, nil
}
func TestOriginalNativeReceiptSettlesIngressWithoutReplay(t *testing.T) {
	for _, outcome := range []string{"accepted", "rejected"} {
		t.Run(outcome, func(t *testing.T) {
			engine := &receiptEngine{}
			engine.set("original-owner", "", "")
			s := testServer(t, engine)
			c := pairClient(t, s)
			c.claim(t, false)
			request := map[string]any{"id": "web-original-operation", "args": []any{api.Submission{ID: "native-original", Text: "fixture"}}}
			if got := c.request("/api/v1/conversation/submit", request); got.Code != 200 {
				t.Fatal(got.Code, got.Body.String())
			}
			if s.UpdateQuiescent() {
				t.Fatal("unknown released")
			}
			// Neither ready/idle, another ID, nor another owner may settle it.
			for _, wrong := range [][2]string{{"original-owner", "different-id"}, {"new-owner", "native-original"}} {
				engine.set(wrong[0], wrong[1], outcome)
				if s.UpdateQuiescent() {
					t.Fatal("unrelated evidence settled original")
				}
			}
			engine.set("original-owner", "native-original", outcome)
			if outcome == "rejected" && !s.UpdateQuiescent() {
				t.Fatal("update admission did not reconcile original rejection")
			}
			r := httptest.NewRequest("GET", testOrigin+"/api/v1/operations/web-original-operation", nil)
			r.AddCookie(c.cookie)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			var response struct {
				Value api.Receipt `json:"value"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Value.Outcome != outcome {
				t.Fatal(w.Body.String(), err)
			}
			// Re-read the durable ingress after owner projection changes.
			engine.set("original-owner", "later-receipt", "accepted")
			s.operations = nil
			if err := s.loadOperations(); err != nil {
				t.Fatal(err)
			}
			if !s.UpdateQuiescent() {
				t.Fatal("settled receipt still blocks update")
			}
			if got := c.request("/api/v1/conversation/submit", request); got.Code != 200 || engine.calls != 1 {
				t.Fatal("original replayed", got.Body.String())
			}
			request["id"] = "explicit-next-operation"
			request["args"] = []any{api.Submission{ID: "native-next", Text: "next fixture"}}
			if got := c.request("/api/v1/conversation/submit", request); got.Code != 200 || engine.calls != 2 {
				t.Fatal("next explicit action blocked", got.Body.String())
			}
		})
	}
}

func TestNativeSettlementMustBeDurableAndCannotGuessLegacyOwner(t *testing.T) {
	engine := &receiptEngine{}
	engine.set("original-owner", "native-original", "accepted")
	s := testServer(t, engine)
	original := operation{State: "complete", Value: json.RawMessage(`{"id":"native-original","outcome":"unknown"}`)}
	s.operations["legacy"] = original
	if s.UpdateQuiescent() {
		t.Fatal("guessed missing legacy owner")
	}
	delete(s.operations, "legacy")
	original.Native = &nativeReceipt{Owner: "original-owner", ID: "native-original"}
	s.operations["original"] = original
	path := filepath.Join(s.config.Directory, "operations.json")
	// Fail the actual durable replacement, not a mocked successful writer.
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if s.UpdateQuiescent() || operationTerminal(s.operations["original"]) {
		t.Fatal("unpersisted settlement released admission")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if !s.UpdateQuiescent() {
		t.Fatal("confirmed original could not settle after storage recovered")
	}
}

type waitingSubmissionEngine struct {
	receiptEngine
	receipts map[string]api.Receipt
}

func webSubmission(server *Server, client *client, operationID string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", testOrigin+"/api/v1/operations/"+operationID, nil)
	r.AddCookie(client.cookie)
	w := httptest.NewRecorder()
	server.ServeHTTP(w, r)
	return w
}

func TestWebSubmissionRefusedBeforeRestartDispatch(t *testing.T) {
	engine := &receiptEngine{}
	engine.set("original-owner", "", "")
	s := testServer(t, engine)
	c := pairClient(t, s)
	c.claim(t, false)
	b := s.services.Backend
	if err := b.PrepareRestart(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.CancelRestart)
	submit := func(webID, requestID string) *httptest.ResponseRecorder {
		return c.request("/api/v1/conversation/submit", map[string]any{"id": webID, "args": []any{api.Submission{ID: requestID, Text: "fixture"}}})
	}
	assertReceipt := func(w *httptest.ResponseRecorder, id, outcome string) {
		t.Helper()
		var response struct{ Value api.Receipt }
		if err := json.Unmarshal(w.Body.Bytes(), &response); w.Code != 200 || err != nil || response.Value.ID != id || response.Value.Outcome != outcome {
			t.Errorf("want %s for %s: %d %s", outcome, id, w.Code, w.Body)
		}
	}

	const blockedOperation, blockedInput = "web-restart-blocked", "restart-blocked"
	post := submit(blockedOperation, blockedInput)
	if engine.calls != 0 {
		t.Fatal("restart admission dispatched the blocked input")
	}
	b.CancelRestart()
	assertReceipt(post, blockedInput, "rejected")
	assertReceipt(webSubmission(s, c, blockedOperation), blockedInput, "rejected")
	assertReceipt(submit(blockedOperation, blockedInput), blockedInput, "rejected")
	if engine.calls != 0 || !s.UpdateQuiescent() {
		t.Fatal("original rejection replayed or continued blocking updates")
	}

	// A fresh explicit send is admitted once. Losing confirmation after
	// dispatch still leaves the original input unknown, even on a second read.
	const nextOperation, nextInput = "web-restart-next", "restart-next"
	assertReceipt(submit(nextOperation, nextInput), nextInput, "unknown")
	assertReceipt(webSubmission(s, c, nextOperation), nextInput, "unknown")
	assertReceipt(submit(nextOperation, nextInput), nextInput, "unknown")
	if engine.calls != 1 || s.UpdateQuiescent() {
		t.Fatal("explicit input was skipped, replayed, or falsely settled", engine.calls)
	}
}

type attachmentRefusalEngine struct {
	receiptEngine
	refusals   int
	dispatches int
}

func (e *attachmentRefusalEngine) Submit(_ context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
	if len(files) != 0 {
		e.refusals++
		return api.Receipt{ID: in.ID, Outcome: "rejected"}, errors.New("private attachment construction error")
	}
	e.dispatches++
	return api.Receipt{ID: in.ID, Outcome: "accepted"}, nil
}

func TestWebAttachmentRefusalRetainsTerminalReceipt(t *testing.T) {
	engine := &attachmentRefusalEngine{}
	engine.set("acp-original", "", "")
	s := testServer(t, engine)
	c := pairClient(t, s)
	c.claim(t, false)
	// Drive the real Web binder with the same return shape as ACP's local
	// attachment validation. File selection never creates a native operation.
	s.services.Backend.SetUserSubmitter(func(ctx context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
		if in.ID == "original-attachment" {
			return engine.Submit(ctx, in, []api.InputFile{{Name: "missing.txt"}})
		}
		return engine.Submit(ctx, in, nil)
	})
	const operationID = "web-attachment-refusal"
	original := map[string]any{"id": operationID, "args": []any{api.Submission{ID: "original-attachment", Text: "fixture"}}}
	for range 2 {
		w := c.request("/api/v1/conversation/submit", original)
		var response struct{ Value api.Receipt }
		if err := json.Unmarshal(w.Body.Bytes(), &response); w.Code != 200 || err != nil || response.Value.ID != "original-attachment" || response.Value.Outcome != "rejected" || response.Value.Message != "" {
			t.Fatalf("attachment refusal was not a safe terminal receipt: %d %s", w.Code, w.Body)
		}
	}
	if w := webSubmission(s, c, operationID); w.Code != 200 || !operationTerminal(s.operations[operationID]) || engine.refusals != 1 || engine.dispatches != 0 {
		t.Fatalf("original refusal did not remain terminal: %d %s", w.Code, w.Body)
	}
	if w := c.request("/api/v1/conversation/submit", map[string]any{"id": "web-attachment-correction", "args": []any{api.Submission{ID: "explicit-correction", Text: "corrected"}}}); w.Code != 200 || engine.dispatches != 1 {
		t.Fatalf("explicit correction could not dispatch once: %d %s", w.Code, w.Body)
	}
}

func TestWebQuoteReconcilesRetainedACPOwnerWhileAnotherRuntimeIsSelected(t *testing.T) {
	current := &receiptEngine{}
	current.set("selected-runtime-b", "", "")
	original := &waitingSubmissionEngine{receipts: map[string]api.Receipt{}}
	original.set("original-owner", "", "")
	initial := testServer(t, current)
	initial.Close()
	service := initial.services.Backend
	root := t.TempDir()
	service.ConfigureChat(filepath.Join(root, "chat.sqlite"))
	t.Cleanup(func() { _ = service.Shutdown() })
	if err := service.ConfigureDraft(filepath.Join(root, "draft.json")); err != nil {
		t.Fatal(err)
	}
	routes, err := replyroute.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	service.SetReplyRoutes(routes)
	service.SetResidentEngines(func() []api.Engine { return []api.Engine{current, original} })
	service.ObserveChat(api.Snapshot{RuntimeOwner: "original-owner", ChatOwner: "original-owner", Items: []api.Item{{ID: "quoted-message", ChatOwner: "original-owner", Kind: "assistant", Status: "completed", Text: "prior answer"}}})
	quote := &api.QuotedMessage{LocalID: api.ChatID("original-owner", "quoted-message"), Role: "assistant", Text: "prior answer"}
	if _, err := service.SaveDraft(api.Draft{Text: "quoted continuation", Quoted: quote}); err != nil {
		t.Fatal(err)
	}
	s, err := New(initial.config, initial.services, fstest.MapFS{"web.html": {Data: []byte("fixture")}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	c := pairClient(t, s)
	c.claim(t, false)
	const id, webID = "quoted-native-original", "quoted-web-original-operation"
	request := map[string]any{"id": webID, "args": []any{api.Submission{ID: id, Text: "quoted continuation", Quoted: quote}}}
	if w := c.request("/api/v1/conversation/submit", request); w.Code != 200 || original.calls != 1 || current.calls != 0 {
		t.Fatalf("quoted submit went to the wrong runtime: %d %s", w.Code, w.Body)
	}
	if ref := s.operations[webID].Native; ref == nil || ref.Owner != "original-owner" || ref.ID != id {
		t.Fatalf("original owner was lost from the Web journal: %+v", ref)
	}
	current.set("selected-runtime-b", id, "accepted")
	if s.UpdateQuiescent() {
		t.Fatal("selected runtime credited the original quote")
	}
	if d := service.Draft(); !d.PendingSend || !d.ReceiptPending || d.Text != "quoted continuation" {
		t.Fatalf("draft did not follow the retained owner: %+v", d)
	}
	if v := service.ChatSnapshot(0, "", "").Snapshot; v.QuotedReceipt == nil || v.QuotedReceipt.ID != id || !v.QuotedReceipt.Pending || v.LastReceipt.Outcome != "accepted" {
		t.Fatalf("composer did not receive original progress independently of runtime B: %+v / %+v", v.QuotedReceipt, v.LastReceipt)
	}
	original.remember(api.Receipt{ID: id, ChatOwner: "original-owner", Outcome: "unknown"})
	if d := service.Draft(); !d.PendingSend || d.ReceiptPending || d.Text != "quoted continuation" || s.UpdateQuiescent() {
		t.Fatalf("unknown quote released the original operation: %+v", d)
	}
	w := webSubmission(s, c, webID)
	var response struct{ Value api.Receipt }
	if err := json.Unmarshal(w.Body.Bytes(), &response); w.Code != 200 || err != nil || response.Value.ID != id || response.Value.Outcome != "unknown" || response.Value.Pending {
		t.Fatalf("lost original quote lost its receipt: %d %s", w.Code, w.Body)
	}
	if w := c.request("/api/v1/conversation/submit", request); w.Code != 200 || original.calls != 1 || current.calls != 0 {
		t.Fatalf("reading the Web operation redispatched: %d %s", w.Code, w.Body)
	}
	original.remember(api.Receipt{ID: id, ChatOwner: "original-owner", Outcome: "accepted"})
	w = webSubmission(s, c, webID)
	if err := json.Unmarshal(w.Body.Bytes(), &response); w.Code != 200 || err != nil || response.Value.ID != id || response.Value.Outcome != "accepted" || !s.UpdateQuiescent() {
		t.Fatalf("original quote could not settle: %d %s", w.Code, w.Body)
	}
	if d := service.Draft(); d.PendingSend || d.Text != "" || d.Quoted != nil {
		t.Fatalf("original accepted quote did not clear its draft: %+v", d)
	}
	if v := service.ChatSnapshot(0, "", "").Snapshot; v.QuotedReceipt == nil || v.QuotedReceipt.ID != id || v.QuotedReceipt.Outcome != "accepted" {
		t.Fatalf("composer lost terminal original quote at draft cleanup: %+v", v.QuotedReceipt)
	}
	if w := c.request("/api/v1/conversation/submit", request); w.Code != 200 || original.calls != 1 || current.calls != 0 {
		t.Fatalf("settled Web receipt redispatched: %d %s", w.Code, w.Body)
	}
	if w := c.request("/api/v1/conversation/submit", map[string]any{"id": "explicit-next-after-quote", "args": []any{api.Submission{ID: "next-selected-runtime", Text: "next prompt"}}}); w.Code != 200 || original.calls != 1 || current.calls != 1 {
		t.Fatalf("explicit next prompt did not use runtime B: %d %s", w.Code, w.Body)
	}
}

func TestWebOperationCapacityRefusesBeforeRegistration(t *testing.T) {
	engine := &receiptEngine{}
	engine.set("acp-original", "", "")
	s := testServer(t, engine)
	c := pairClient(t, s)
	c.claim(t, false)
	for i := range 4096 {
		s.operations[fmt.Sprintf("pending-fixture-%04d", i)] = operation{State: "pending"}
	}
	const refused = "web-capacity-refusal"
	submit := func(webID, requestID string) *httptest.ResponseRecorder {
		return c.request("/api/v1/conversation/submit", map[string]any{"id": webID, "args": []any{api.Submission{ID: requestID, Text: "fixture"}}})
	}
	response := submit(refused, "capacity-native-refusal")
	var body struct{ Error string }
	if err := json.Unmarshal(response.Body.Bytes(), &body); response.Code != 503 || err != nil || body.Error != "operation_capacity" {
		t.Fatalf("capacity refused with unexpected result: %d %s", response.Code, response.Body)
	}
	if _, exists := s.operations[refused]; exists || engine.calls != 0 {
		t.Fatal("capacity refusal created a receipt or dispatched work")
	}
	delete(s.operations, "pending-fixture-0000")
	if w := submit("web-capacity-after-refusal", "capacity-native-next"); w.Code != 200 || engine.calls != 1 {
		t.Fatalf("explicit next input did not dispatch once: %d %s", w.Code, w.Body)
	}
}

func (e *waitingSubmissionEngine) ReadSubmissionReceipt(id string) api.Receipt {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.receipts[id]
}

func (e *waitingSubmissionEngine) remember(r api.Receipt) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.receipts[r.ID] = r
	if e.view.LastReceipt.ID == r.ID {
		e.view.LastReceipt = r
	}
}

func (e *waitingSubmissionEngine) Submit(ctx context.Context, in api.Submission, files []api.InputFile) (api.Receipt, error) {
	r, err := e.receiptEngine.Submit(ctx, in, files)
	r.ChatOwner, r.Pending = "original-owner", true
	e.remember(r)
	return r, err
}

func TestWebSubmissionProjectsLiveWaitAndReconcilesOriginalAfterRefresh(t *testing.T) {
	engine := &waitingSubmissionEngine{receipts: map[string]api.Receipt{}}
	engine.set("original-owner", "", "")
	s := testServer(t, engine)
	if err := s.services.Backend.ConfigureDraft(filepath.Join(t.TempDir(), "draft.json")); err != nil {
		t.Fatal(err)
	}
	c := pairClient(t, s)
	c.claim(t, false)
	post := func(path, id string, args ...any) json.RawMessage {
		t.Helper()
		w := c.request("/api/v1/conversation/"+path, map[string]any{"id": id, "args": args})
		var response struct{ Value json.RawMessage }
		if err := json.Unmarshal(w.Body.Bytes(), &response); w.Code != 200 || err != nil {
			t.Fatalf("%s: %d %s %v", path, w.Code, w.Body, err)
		}
		return response.Value
	}
	read := func(id string) api.Receipt {
		t.Helper()
		r := httptest.NewRequest("GET", testOrigin+"/api/v1/operations/"+id, nil)
		r.AddCookie(c.cookie)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var response struct{ Value api.Receipt }
		if err := json.Unmarshal(w.Body.Bytes(), &response); w.Code != 200 || err != nil {
			t.Fatalf("receipt: %d %s %v", w.Code, w.Body, err)
		}
		return response.Value
	}
	for i, tc := range []struct{ webID, id, text string }{
		{"web-original-emoji", "native-emoji", "🙂"},
		{"web-original-text", "native-text", "Which model and tools are available?"},
	} {
		draft := s.services.Backend.Draft()
		if _, err := s.services.Backend.SaveDraft(api.Draft{Revision: draft.Revision, Text: tc.text}); err != nil {
			t.Fatal(err)
		}
		in := api.Submission{ID: tc.id, Text: tc.text}
		var sent api.Receipt
		if err := json.Unmarshal(post("submit", tc.webID, in), &sent); err != nil || !sent.Pending {
			t.Fatalf("live submit: %+v %v", sent, err)
		}
		var stored api.Receipt
		if err := json.Unmarshal(s.operations[tc.webID].Value, &stored); err != nil || stored.Pending || stored.Outcome != "unknown" {
			t.Fatalf("durable receipt: %+v %v", stored, err)
		}
		if got := read(tc.webID); got.ID != tc.id || !got.Pending || got.Outcome != "unknown" {
			t.Fatalf("live original receipt: %+v", got)
		}
		if d := s.services.Backend.Draft(); !d.PendingSend || !d.ReceiptPending || d.Text != tc.text {
			t.Fatalf("live Web draft: %+v", d)
		}
		if i == 1 {
			engine.remember(api.Receipt{ID: tc.id, ChatOwner: "original-owner", Outcome: "unknown"})
			if got := read(tc.webID); got.Pending || got.Outcome != "unknown" || got.ID != tc.id {
				t.Fatalf("lost response still projected as waiting: %+v", got)
			}
			post("submit", tc.webID, in)
			if d := s.services.Backend.Draft(); !d.PendingSend || d.ReceiptPending || d.Text != tc.text {
				t.Fatalf("unconfirmed Web draft: %+v", d)
			}
		}
		// LastReceipt can already be occupied by another prompt when the
		// browser checks the original operation.
		engine.set("original-owner", "other-native-id", "accepted")
		engine.remember(api.Receipt{ID: tc.id, ChatOwner: "original-owner", Outcome: "accepted"})
		if got := read(tc.webID); got.ID != tc.id || got.Outcome != "accepted" || got.Pending {
			t.Fatalf("terminal original receipt: %+v", got)
		}
		if d := s.services.Backend.Draft(); d.PendingSend || d.Text != "" {
			t.Fatalf("accepted Web draft: %+v", d)
		}
		post("submit", tc.webID, in)
		if engine.calls != i+1 {
			t.Fatalf("receipt recovery replayed the original submission: %d", engine.calls)
		}
	}
}

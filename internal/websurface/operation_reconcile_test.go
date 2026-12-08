package websurface

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type receiptEngine struct {
	api.Engine
	mu    sync.Mutex
	view  api.Snapshot
	calls int
}

func (e *receiptEngine) Snapshot() api.Snapshot { e.mu.Lock(); defer e.mu.Unlock(); return e.view }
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

package websurface

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Use the production HTTP admission, routes and journals without starting the
// Unix-only pairing service or attaching a desktop profile on Windows.
func steerClient(t *testing.T, dir string, engine api.Engine) *client {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cookie := &http.Cookie{Name: "steer-fixture", Value: "browser"}
	grant := session{CSRF: "fixture-csrf", Expires: time.Now().Add(time.Hour).Unix()}
	s := &Server{
		config: Config{Directory: dir}, services: Services{Backend: backend.NewService(engine, nil, nil, nil, nil)},
		ctx: ctx, cancel: cancel, now: time.Now, mux: http.NewServeMux(),
		hosts: map[string]bool{strings.TrimPrefix(testOrigin, "http://"): true}, origins: map[string]bool{testOrigin: true},
		cookieName: cookie.Name, auth: authState{Sessions: map[string]session{digest(cookie.Value): grant}},
		operations: map[string]operation{},
	}
	t.Cleanup(func() { _ = s.services.Backend.Shutdown() })
	t.Cleanup(s.Close)
	if err := s.loadOperations(); err != nil {
		t.Fatal(err)
	}
	s.mux.HandleFunc("POST /api/v1/composer/claim", s.claim)
	s.mux.HandleFunc("GET /api/v1/operations/{id}", s.operationStatus)
	s.registerActions()
	return &client{s: s, cookie: cookie, csrf: grant.CSRF, tab: token()}
}

type webSteerEngine struct {
	waitingSubmissionEngine
	id            string
	reserve, wait func()
}

func (e *webSteerEngine) ReserveSteer(ctx context.Context, in api.Submission) (context.Context, api.SteerReservation, api.Receipt) {
	e.id = in.ID
	if e.reserve != nil {
		e.reserve()
	}
	return ctx, e, api.Receipt{}
}
func (*webSteerEngine) ChatOwner() string { return "original-owner" }
func (*webSteerEngine) TurnKey() string   { return "original-turn" }
func (*webSteerEngine) ReceivedAt() int64 { return 123 }
func (*webSteerEngine) Release()          {}
func (*webSteerEngine) DeferRecovery()    {}
func (e *webSteerEngine) Wait(ctx context.Context) (context.Context, api.Receipt) {
	e.wait()
	return ctx, api.Receipt{ID: e.id, ChatOwner: e.ChatOwner(), Outcome: "unknown"}
}

func TestWebQueuedSteerReconcilesOriginalReceiptAfterRestart(t *testing.T) {
	const path, webID, nativeID = "/api/v1/conversation/submit", "web-queued-operation", "queued-input"
	selected := &receiptEngine{}
	selected.set("other-runtime", "", "")
	original := &webSteerEngine{}
	original.set(original.ChatOwner(), "", "")
	c := steerClient(t, t.TempDir(), selected)
	b := c.s.services.Backend
	b.ConfigureChat(filepath.Join(c.s.config.Directory, "chat.sqlite"))
	b.SetResidentEngines(func() []api.Engine { return []api.Engine{selected, original} })
	b.ObserveChat(api.Snapshot{ChatOwner: original.ChatOwner(), Items: []api.Item{{ID: "source", ChatOwner: original.ChatOwner(), Kind: "assistant", Status: "completed", Text: "earlier reply"}}})
	quote := &api.QuotedMessage{LocalID: api.ChatID(original.ChatOwner(), "source"), Role: "assistant", Text: "earlier reply"}
	in := api.Submission{ID: nativeID, Text: "private queued text", Quoted: quote}
	request := map[string]any{"id": webID, "args": []api.Submission{in}}
	var atWait []byte
	original.wait = func() {
		var err error
		atWait, err = os.ReadFile(filepath.Join(c.s.config.Directory, "operations.json"))
		if err != nil || bytes.Contains(atWait, []byte(in.Text)) || c.s.UpdateQuiescent() {
			t.Fatal("waiting input was not privately checkpointed or released the update gate", err)
		}
	}
	if !c.claim(t, false) {
		t.Fatal("composer unavailable")
	}
	if w := c.request(path, request); w.Code != 200 || original.id != nativeID || original.calls != 0 || selected.calls != 0 {
		t.Fatalf("quote did not wait on the retained resident: %d %s", w.Code, w.Body)
	}
	var saved map[string]operation
	if err := json.Unmarshal(atWait, &saved); err != nil {
		t.Fatal(err)
	}
	op := saved[webID]
	if op.State != "pending" || op.Native == nil || op.Native.ID != nativeID || op.Native.Owner != original.ChatOwner() || op.Owner != digest(c.cookie.Value) || op.Digest == "" {
		t.Fatal("pending operation lost its original identities")
	}
	for _, outcome := range []string{"accepted", "rejected"} {
		t.Run(outcome, func(t *testing.T) {
			// Reopen only the bytes present inside Wait, before the handler returned.
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "operations.json"), atWait, 0600); err != nil {
				t.Fatal(err)
			}
			current := &receiptEngine{}
			current.set("other-runtime", nativeID, "accepted")
			retained := &waitingSubmissionEngine{receipts: map[string]api.Receipt{}}
			retained.set(original.ChatOwner(), "later-id", "accepted")
			c := steerClient(t, dir, current)
			c.s.services.Backend.SetResidentEngines(func() []api.Engine { return []api.Engine{current, retained} })
			assertReceipt := func(w *httptest.ResponseRecorder, want string) {
				t.Helper()
				var got struct{ Value api.Receipt }
				if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != 200 || err != nil || got.Value.ID != nativeID || got.Value.Outcome != want || got.Value.Pending || strings.Contains(w.Body.String(), original.ChatOwner()) {
					t.Fatalf("want original %s receipt, got %d %s", want, w.Code, w.Body)
				}
			}
			if w := c.request(path, request); w.Code != 409 || !strings.Contains(w.Body.String(), "composer_owned_elsewhere") {
				t.Fatal("duplicate submit bypassed the editor lease")
			}
			if !c.claim(t, false) {
				t.Fatal("composer unavailable after restart")
			}
			changed := in
			changed.Text = "changed"
			if w := c.request(path, map[string]any{"id": webID, "args": []api.Submission{changed}}); w.Code != 409 || !strings.Contains(w.Body.String(), "request_conflict") {
				t.Fatal("changed input inherited the original receipt")
			}
			for _, proof := range []api.Receipt{
				{},
				{ID: "different", ChatOwner: original.ChatOwner(), Outcome: outcome},
				{ID: nativeID, ChatOwner: "other-runtime", Outcome: outcome},
				{ID: nativeID, ChatOwner: original.ChatOwner(), Outcome: "unknown"},
			} {
				retained.receipts[nativeID] = proof
				assertReceipt(webSubmission(c.s, c, webID), "unknown")
				assertReceipt(c.request(path, request), "unknown")
				if c.s.UpdateQuiescent() {
					t.Fatal("unconfirmed receipt released update gate")
				}
			}
			retained.remember(api.Receipt{ID: nativeID, ChatOwner: original.ChatOwner(), Outcome: outcome})
			if outcome == "rejected" && !c.s.UpdateQuiescent() {
				t.Fatal("update gate did not resolve the original rejection")
			}
			assertReceipt(webSubmission(c.s, c, webID), outcome)
			reopened := steerClient(t, dir, current)
			assertReceipt(webSubmission(reopened.s, reopened, webID), outcome)
			if !reopened.claim(t, false) || !reopened.s.UpdateQuiescent() {
				t.Fatal("durably settled operation remained blocked")
			}
			assertReceipt(reopened.request(path, request), outcome)
			if current.calls != 0 || retained.calls != 0 {
				t.Fatal("receipt check replayed a submission")
			}
		})
	}
}

func TestWebQueuedSteerCheckpointFailureDoesNotWaitOrReplay(t *testing.T) {
	const path, webID, nativeID = "/api/v1/conversation/submit", "web-steer-storage-failure", "original-input"
	dir := t.TempDir()
	engine := &webSteerEngine{}
	engine.set(engine.ChatOwner(), "", "")
	c := steerClient(t, dir, engine)
	engine.reserve = func() {
		// The first pending write succeeded. Make storage unavailable for the
		// reservation checkpoint and the handler's final write.
		c.s.config.Directory = filepath.Join(dir, "operations.json")
	}
	engine.wait = func() { t.Fatal("waited without a durable Web receipt target") }
	c.claim(t, false)
	request := map[string]any{"id": webID, "args": []api.Submission{{ID: nativeID, Text: "fixture"}}}
	if w := c.request(path, request); w.Code != 409 || !strings.Contains(w.Body.String(), "operation_unconfirmed") || engine.id != nativeID || engine.calls != 0 || c.s.operations[webID].Native != nil {
		t.Fatalf("failed checkpoint did not preserve the original pending operation: %d %s", w.Code, w.Body)
	}
	// As with a legacy pending entry, the currently selected owner's receipt
	// cannot supply the missing provenance, even with a matching request ID.
	current := &receiptEngine{}
	current.set(engine.ChatOwner(), nativeID, "accepted")
	reopened := steerClient(t, dir, current)
	reopened.claim(t, false)
	if w := reopened.request(path, request); w.Code != 409 || !strings.Contains(w.Body.String(), "operation_unconfirmed") || current.calls != 0 || reopened.s.UpdateQuiescent() {
		t.Fatal("missing owner was guessed or original submission replayed")
	}
}

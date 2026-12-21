package workerpeer

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Independent v0.38.2 layout, including the selected and resolved workspaces.
type legacyStart struct {
	api.TaskStart
	ID, Workspace, Instructions string
}

func TestStartAtLegacyPeerAfterLostResponse(t *testing.T) {
	in := api.WorkStart{TaskStart: api.TaskStart{RequestID: "original", Prompt: "assignment", Machine: "remote", Workspace: "/selected"}, ID: "task-one", Workspace: "/resolved"}
	var mu sync.Mutex
	var receipt api.WorkOperation
	starts := 0
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Action string
			Start  legacyStart
			Query  api.WorkOperationQuery
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch req.Action {
		case "start":
			v := req.Start
			if strings.TrimSpace(v.Instructions) == "" || v.Machine != "" || v.Prompt != in.Prompt || v.Workspace != in.Workspace || v.TaskStart.Workspace != in.TaskStart.Workspace {
				t.Error("legacy Codex start missing its required field or changed the assignment")
				return
			}
			starts++
			receipt = api.WorkOperation{WorkOperationQuery: api.WorkOperationQuery{TaskID: v.ID, RequestID: v.RequestID, Kind: "start", Fingerprint: api.WorkFingerprint(v)}, Outcome: "accepted"}
			panic(http.ErrAbortHandler) // discard the response after the effect
		case "operation":
			if req.Query != receipt.WorkOperationQuery {
				t.Error("lookup did not match legacy receipt")
				return
			}
			_ = json.NewEncoder(w).Encode(Response{Contract: api.WorkerContract, Peer: "legacy", Operation: receipt})
		}
	}))
	defer h.Close()
	c := Connection{Address: h.URL, Peer: "legacy", Token: "fixture"}
	if _, err := Call(t.Context(), c, Request{Action: "start", Start: in}); err == nil {
		t.Fatal("lost response reported success")
	}
	q := api.WorkOperationQuery{TaskID: in.ID, RequestID: in.RequestID, Kind: "start", Fingerprint: StartFingerprint(in)}
	out, err := Call(t.Context(), c, Request{Action: "operation", Query: q})
	mu.Lock()
	defer mu.Unlock()
	if err != nil || out.Operation.WorkOperationQuery != q || out.Operation.Outcome != "accepted" || starts != 1 {
		t.Fatal(out.Operation, err, starts)
	}
}

func TestLegacyPeerStartAfterLostResponseAndReceiverRestart(t *testing.T) {
	s, h, owners := peerFixture(t)
	c := pairFixture(t, s, h, "legacy-source")
	v := legacyStart{TaskStart: api.TaskStart{RequestID: "original", Prompt: "unchanged assignment"}, ID: "task-original", Workspace: t.TempDir(), Instructions: "legacy private instructions"}
	start := func(v legacyStart) Response {
		t.Helper()
		b, err := json.Marshal(struct {
			Contract int
			Action   string
			Start    legacyStart
		}{api.WorkerContract, "start", v})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", Prefix+"call", bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer "+c.Token)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, r)
		var out Response
		if err := json.NewDecoder(rec.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	// The sender never sees this response. Its only evidence is the original query.
	if out := start(v); out.Error != "" || out.Task.Outcome != "accepted" {
		t.Fatal(out.Error, out.Task.Outcome)
	}
	h.Close()
	owner := owners["legacy-source"]
	native := api.WorkStart{TaskStart: v.TaskStart, ID: v.ID, Workspace: v.Workspace}
	if owner.ops[v.RequestID].Fingerprint != api.WorkFingerprint(native) {
		t.Fatal("peer metadata changed the native start intent")
	}
	data, err := os.ReadFile(filepath.Join(s.root, "peers.json"))
	if err != nil || bytes.Contains(data, []byte(v.Instructions)) || bytes.Contains(data, []byte(v.Prompt)) {
		t.Fatal("unexpected peer registry contents", err)
	}
	s, err = Open(s.root, s.factory)
	if err != nil {
		t.Fatal(err)
	}
	reopened := httptest.NewServer(s)
	defer reopened.Close()
	c.Address = reopened.URL
	changed := v
	changed.Instructions = "changed"
	if start(changed).Error == "" {
		t.Fatal("another wire intent replaced the original binding")
	}
	q := api.WorkOperationQuery{TaskID: v.ID, RequestID: v.RequestID, Kind: "start", Fingerprint: api.WorkFingerprint(v)}
	for _, digest := range []string{api.WorkFingerprint(native), api.WorkFingerprint(changed)} {
		wrong := q
		wrong.Fingerprint = digest
		if _, err = Call(t.Context(), c, Request{Action: "operation", Query: wrong}); err == nil {
			t.Fatal("wrong digest read original receipt")
		}
	}
	out, err := Call(t.Context(), c, Request{Action: "operation", Query: q})
	if err != nil || out.Operation.WorkOperationQuery != q || out.Operation.Outcome != "accepted" || owner.starts != 1 {
		t.Fatal(out.Operation, err, owner.starts)
	}
}

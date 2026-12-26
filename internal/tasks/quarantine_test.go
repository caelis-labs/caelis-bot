package tasks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestExistingTaskLedgerRequiresVersionAndRecords(t *testing.T) {
	for _, body := range []string{`null`, `{}`, `{"version":1}`, `{"records":{}}`, `{"version":1,"records":null}`} {
		root := t.TempDir()
		path := filepath.Join(root, "tasks.json")
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		f := newRuntime()
		if _, err := Open(path, filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot); err == nil {
			t.Errorf("incomplete ledger accepted as empty: %s", body)
		}
		if saved, err := os.ReadFile(path); err != nil || string(saved) != body {
			t.Fatal("overwrote unreadable ledger", err)
		}
	}
}

func TestQuarantinedStartCannotBeDispatchedOrAdopted(t *testing.T) {
	root := t.TempDir()
	f := newRuntime()
	f.unknownStart = true
	m := openFixture(t, root, "codex", f)
	in := input("original-request")
	in.Workspace = t.TempDir()
	first, err := m.StartTask(t.Context(), in)
	if err == nil || first.Outcome != "unknown" || f.starts != 1 {
		t.Fatal("expected an unconfirmed original dispatch")
	}
	// The original request and receipt remain, but the provider is missing.
	// Retain even unrecognized fields and formatting during unrelated saves.
	raw, err := json.Marshal(m.state.Records[first.ID])
	if err != nil {
		t.Fatal(err)
	}
	raw = bytes.Replace(raw, []byte(`"provider":"codex"`), []byte(`"extra": { "field" : "<opaque>" }`), 1)
	data := fmt.Sprintf(`{"version":1,"records":{%q:%s}}`, first.ID, raw)
	if err = os.WriteFile(m.path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	native := f.states[first.ID]
	delete(f.states, first.ID)
	for round := range 2 {
		if round == 1 {
			f.states[first.ID] = native // a later projection cannot replace the missing owner
		}
		m = openFixture(t, root, "codex", f)
		if m.NotebookIdle() || m.PauseIfIdle(func() error { return nil }) == nil {
			t.Fatal("isolated receipt authorized idle maintenance or update")
		}
		if err = m.PauseForUpdate(func() error { return nil }); err != nil {
			t.Fatal("explicit handoff cannot preserve the damaged record", err)
		}
		m.ResumeAfterUpdate()
		if got, err := m.StartTask(t.Context(), in); err == nil || got.Outcome != "unknown" || f.starts != 1 {
			t.Fatal("original dispatch replayed or treated as settled", f.starts, got.Outcome, err)
		}
		if _, err := m.ReadTaskRequest(t.Context(), in.RequestID); err == nil || m.state.Records[first.ID] != nil {
			t.Fatal("a later native projection adopted the quarantined task")
		}
	}
	f.unknownStart = false
	healthy := start(t, m, "independent-request")
	m = openFixture(t, root, "codex", f)
	if got := start(t, m, "independent-request"); got.ID != healthy.ID || f.starts != 2 {
		t.Fatal("healthy task lost its receipt")
	}
	if saved, err := os.ReadFile(m.path); err != nil || !bytes.Contains(saved, raw) || !json.Valid(saved) {
		t.Fatal("healthy save altered the isolated record", err)
	}
}

func TestQuarantinedStartRecognizesHistoricalIdentities(t *testing.T) {
	const request = "legacy-request"
	for _, tc := range []struct{ key, machine, body string }{
		{"task-" + hash(request), "", "null"},
		{"task-" + hash("local", request), "", "null"},
		{"task-" + hash("codex", request), "", "null"},
		{"task-" + hash("remote", "machine", request), "machine", "null"},
		{"unbound", "", `{"requests":["legacy-request"]}`},
		{"unbound", "", `{"operations":{"legacy-request":{"kind":"start"}}}`},
		{"unbound", "", `{"operations":{"damaged":{"kind":"start","requestId":"legacy-request"}}}`},
		{"unbound", "", fmt.Sprintf(`{"operations":{"damaged":{"kind":"start","taskId":"task-%s"}}}`, hash("caelis", request))},
		{"unbound", "", fmt.Sprintf(`{"view":{"id":"task-%s"}}`, hash("local", request))},
	} {
		root := t.TempDir()
		path := filepath.Join(root, "tasks.json")
		data := fmt.Sprintf(`{"version":1,"records":{%q:%s,"old":{"view":{"id":"old","status":"completed"},"provider":"caelis"}}}`, tc.key, tc.body)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		f := &remoteFixture{fixtureRuntime: newRuntime()}
		m, err := Open(path, filepath.Join(root, "Tasks"), "caelis", f, f, f.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		if tasks := m.ListTasks(); len(tasks) != 1 || tasks[0].ID != "old" {
			t.Fatal("healthy legacy task unavailable")
		}
		in := api.TaskStart{RequestID: request, Machine: tc.machine, Prompt: "synthetic"}
		got, err := m.StartTask(t.Context(), in)
		if err == nil || got.Outcome != "unknown" || f.starts != 0 || f.prepares != 0 {
			t.Errorf("lost historical start fence: %s %s", tc.key, tc.body)
		}
	}
}

func TestQuarantinedTaskRetainsUncertainFollowup(t *testing.T) {
	for _, record := range []string{
		`"original":null`,
		`"original":{"view":{"id":"original"}}`,
		`"original":{"view":{"id":"original"},"provider":"codex","inputPaths":{"old-followup":["retained"]}}`,
		`"original":{"view":{"id":"original"},"provider":"codex","inputReferences":{"old-followup":[{"id":"retained"}]}}`,
		`"original":{"view":{"id":"original"},"requests":["old-followup"],"requestOutcomes":{"old-followup":"unknown"}}`,
		`"damaged-key":{"view":{"id":"original"},"requests":["old-followup"]}`,
		`"damaged-key":{"operations":{"old-followup":{"kind":"send","taskId":"original","requestId":"old-followup"}}}`,
		`"original":{"view":{"id":"original"},"provider":"codex","requestFingerprints":{"old-followup":"evidence"}}`,
		`"original":{"view":{"id":"original"},"provider":"codex","requestOutcomes":{"old-followup":"unknown"}}`,
		`"original":{"view":{"id":"original"},"provider":"codex","confirmedRequests":{"old-followup":true}}`,
		`"original":{"view":{"id":"original"},"provider":"codex","continuationBases":{"old-followup":"base"}}`,
		`"original":{"view":{"id":"original"},"provider":"codex","userFollowup":"old-followup"}`,
	} {
		root := t.TempDir()
		path := filepath.Join(root, "tasks.json")
		data := fmt.Sprintf(`{"version":1,"records":{%s}}`, record)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		f := newRuntime()
		f.states["original"] = api.WorkState{Task: api.Task{ID: "original", Status: "completed"}, ExecutionKey: "first"}
		m := openFixture(t, root, "codex", f)
		got, err := m.SendTask(t.Context(), api.TaskMessage{ID: "original", RequestID: "old-followup", Prompt: "synthetic"})
		if err == nil || got.Outcome != "unknown" || f.states["original"].ExecutionKey != "first" || len(m.ListTasks()) != 0 {
			t.Errorf("unconfirmed input on %s was settled or replayed: %q", record, got.Outcome)
		}
		// A message receipt is scoped to a specific task. A different,
		// known handle can still use the same request ID.
		healthy := start(t, m, "separate-start")
		in := api.TaskMessage{ID: healthy.ID, RequestID: "old-followup", Prompt: "synthetic"}
		if got, err := m.SendTask(t.Context(), in); err != nil || got.ID != in.ID || got.Outcome != "accepted" {
			t.Errorf("isolated record disabled unrelated task input: %q", got.Outcome)
		}
	}
}

func TestMissingRequestIndexCannotReplayFollowup(t *testing.T) {
	root := t.TempDir()
	f := &messageReceiptRuntime{fixtureRuntime: newRuntime()}
	m := f.open(t, root)
	task := start(t, m, "original-start")
	in := api.TaskMessage{ID: task.ID, RequestID: "original-followup", Prompt: "synthetic"}
	f.result = api.Task{ID: task.ID, Outcome: "unknown"}
	if got, err := m.SendTask(t.Context(), in); err != nil || got.Outcome != "unknown" || f.calls != 1 {
		t.Fatal("missing unconfirmed send", err)
	}
	r := m.state.Records[task.ID]
	if len(r.Requests) != 2 || r.Operations[in.RequestID].RequestID != in.RequestID {
		t.Fatal("fixture needs an indexed original operation")
	}
	r.Requests = r.Requests[:1]
	if err := m.write(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		m = f.open(t, root)
		got, err := m.SendTask(t.Context(), in)
		if f.calls != 1 || err == nil || got.Outcome != "unknown" {
			t.Fatalf("incomplete index allowed %d calls, outcome %q, err %v", f.calls, got.Outcome, err)
		}
		start(t, m, "independent-start")
	}
}

func TestTaskReceiptIndexes(t *testing.T) {
	const id, request = "original-task", "original-request"
	r := &record{View: api.Task{ID: id}, Provider: "codex"}
	if !r.validRequestIndex() {
		t.Fatal("adopted tasks need no input history")
	}
	r.Requests = []string{request}
	if !r.validRequestIndex() {
		t.Fatal("legacy input without native operation was rejected")
	}
	stop := api.WorkOperationQuery{TaskID: id, RequestID: "stop-original", Kind: "stop", Fingerprint: "stop"}
	r.Operations = map[string]api.WorkOperationQuery{stop.RequestID: stop}
	r.RequestOutcomes = map[string]string{stop.RequestID: "accepted"}
	if !r.validRequestIndex() {
		t.Fatal("a stop receipt is independent of input history")
	}
	for _, invalid := range []api.WorkOperationQuery{
		{TaskID: "other-task", RequestID: request, Kind: "send", Fingerprint: "input"},
		{TaskID: id, RequestID: "other-request", Kind: "send", Fingerprint: "input"},
		{TaskID: id, RequestID: request, Kind: "send"},
		{TaskID: id, RequestID: request, Kind: "stop", Fingerprint: "conflict"},
	} {
		r.Operations[request] = invalid
		if r.validRequestIndex() {
			t.Errorf("accepted inconsistent operation %+v", invalid)
		}
	}
}

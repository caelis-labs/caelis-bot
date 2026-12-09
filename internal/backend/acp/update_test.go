package acp

import (
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestUpdateRetainsHistoricalUnknownAndRefusesToStopLiveACPWorker(t *testing.T) {
	opts := fixtureOptions(t, "bridge")
	e := fixtureEngine(t, opts, false)
	original := &session{
		path: opts.Directory + "/acp-workers/task-original.json",
		savedSession: savedSession{
			Version: 1, Session: "original-session", Workspace: opts.Directory, Phase: "unknown",
			Task:       api.Task{ID: "task-original", Status: "unknown", Outcome: "unknown"},
			Operations: map[string]operation{"original-request": {Kind: "start", Outcome: "unknown"}},
		},
	}
	if err := original.save(); err != nil {
		t.Fatal(err)
	}
	e.workers[original.Task.ID] = original
	original.connection, original.active = &connection{}, &turn{}
	if err := e.PrepareDetachForUpdate(t.Context()); err == nil {
		t.Fatal("active process-local Worker was admitted for detach")
	}
	if err := e.DetachForUpdate(t.Context()); err == nil || e.closed || original.active == nil {
		t.Fatal("detach interrupted the active Worker", err)
	}
	original.active = nil
	original.connection.draftState = "idle_background"
	if err := e.PrepareDetachForUpdate(t.Context()); err == nil {
		t.Fatal("transport with native background work was admitted for detach")
	}
	original.connection = nil
	if err := e.PrepareDetachForUpdate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := e.DetachForUpdate(t.Context()); err != nil {
		t.Fatal(err)
	}
	saved, err := readSession(original.path)
	if err != nil || saved.Session != "original-session" || saved.Operations["original-request"].Outcome != "unknown" {
		t.Fatal("original ACP Worker binding or outcome changed", err)
	}
}

func TestUpdateCheckpointsCancelledACPResidentWithoutReplayingInput(t *testing.T) {
	opts := fixtureOptions(t, "")
	e := fixtureEngine(t, opts, false)
	if err := e.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	input := api.Submission{ID: "resident-original", Text: "hold-unconfirmed"}
	r, err := e.Submit(t.Context(), input, nil)
	if err != nil || r.Outcome != "unknown" {
		t.Fatal(r, err)
	}
	if err := e.Interrupt(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := e.PrepareDetachForUpdate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := e.DetachForUpdate(t.Context()); err != nil {
		t.Fatal(err)
	}

	reopened := fixtureEngine(t, opts, false)
	if err := reopened.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	recovered, err := reopened.Submit(t.Context(), input, nil)
	if err != nil || recovered.ID != r.ID || recovered.Outcome != "unknown" || reopened.Snapshot().CanInterrupt {
		t.Fatal("restart changed or resubmitted the original resident input", recovered, err)
	}
}

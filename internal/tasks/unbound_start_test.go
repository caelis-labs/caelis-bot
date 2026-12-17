package tasks

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestLegacyPinnedUnboundStart(t *testing.T) {
	root := t.TempDir()
	f := &terminalFixture{fixtureRuntime: newRuntime()}
	const id = "old-worker"
	unbound := api.WorkState{Task: api.Task{ID: id, Status: "unknown", Outcome: "unknown"}, UnboundStart: true}
	f.states[id] = unbound
	open := func() *Manager {
		t.Helper()
		m, err := Open(filepath.Join(root, "tasks.json"), filepath.Join(root, "Tasks"), "codex", f, f, f.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := open()
	r := m.state.Records[id]
	r.Pinned, r.PinBeforeUnbound, r.UnknownSince = new(true), nil, time.Now().Add(-time.Hour).UnixMilli()
	if err := m.write(); err != nil {
		t.Fatal(err)
	}
	if len(m.TaskPreviews()) != 0 {
		t.Fatal("preview before refresh")
	}
	m = open()
	check := func(visible bool) {
		t.Helper()
		if (len(m.ListTasks()) == 1) != visible || (len(m.TaskPreviews()) == 1) != visible || *m.state.Records[id].Pinned != visible {
			t.Fatal("visibility", visible)
		}
	}
	check(false)
	if rows, err := m.QueryTaskHistory(api.TaskHistoryQuery{Status: "unknown"}); err != nil || len(rows) != 1 || rows[0].ID != id {
		t.Fatal(rows, err)
	}
	if alerts, err := m.ClaimUnknownNotices(); err != nil || len(alerts) != 0 {
		t.Fatal(alerts, err)
	}
	delete(f.states, id)
	m = open()
	check(false)
	f.states[id] = unbound
	m.ObserveChatWorkers([]api.Approval{{TaskID: id, Status: "pending"}}, nil)
	check(true)
	m.ObserveChatWorkers(nil, map[string]bool{id: true})
	check(true)
	m.ObserveChatWorkers(nil, nil)
	check(false)
	for _, mutate := range []func(*api.WorkState){
		func(v *api.WorkState) { v.UnboundStart = false },
		func(v *api.WorkState) { v.Activity = "active" },
		func(v *api.WorkState) { v.PendingUserApprovals = 1 },
		func(v *api.WorkState) { v.StartReceipt = &api.WorkOperation{Pending: true} },
		func(v *api.WorkState) { v.Task.AwaitingInput = true },
		func(v *api.WorkState) { v.TurnKey = "live" },
	} {
		state := unbound
		mutate(&state)
		f.states[id] = state
		check(true)
		f.states[id] = unbound
		check(false)
	}
	state := unbound
	state.ExecutionKey = "reconciled"
	state.Task.Status = "working"
	f.states[id] = state
	check(true)
	f.states[id] = unbound
	check(true)
}

//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/codex"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

type independentCodexFixture struct{ *workerFixture }

func (w *independentCodexFixture) OwnsTask(id string) bool {
	_, ok := w.states[id]
	return ok
}

func TestLocalCodexDelegationDoesNotReplaceUnavailableResident(t *testing.T) {
	t.Run("reopened Worker owner", func(t *testing.T) {
		testLocalCodexDelegation(t, false)
	})
	t.Run("restored resident Session", func(t *testing.T) {
		testLocalCodexDelegation(t, true)
	})
}

func testLocalCodexDelegation(t *testing.T, restoreResident bool) {
	t.Helper()
	root := t.TempDir()
	state := filepath.Join(root, "conversation.json")
	const originalTask = "task-existing-codex"
	const freshTask = "task-fresh-codex"
	if err := localstate.Write(state, map[string]any{
		"version": 1, "threadId": "old-resident-thread",
		"ownerEndpoint": "unix://" + filepath.Join(root, "missing.sock"),
		"ownerProcess":  map[string]any{"pid": 2147483647, "birth": 1},
		"tasks": map[string]any{originalTask: map[string]any{
			"view": map[string]string{"id": originalTask, "status": "unknown", "outcome": "unknown"},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	opts := codex.SessionOptions{Directory: root, StateFile: state, WorkRoot: filepath.Join(root, "Tasks")}
	var original retainedWorker
	if restoreResident {
		original = codex.NewSession(opts)
	} else {
		worker, err := codex.NewRetainedWorkOwner(opts)
		if err != nil {
			t.Fatal(err)
		}
		original = worker
	}
	t.Cleanup(func() { _ = detachRuntimeObserver(context.Background(), original) })

	resident := &workerFixture{runtime: "antigravity", states: map[string]api.WorkState{}}
	independent := &independentCodexFixture{&workerFixture{runtime: "codex", states: map[string]api.WorkState{}}}
	newPool := func() *localWorkers {
		w := workPool(root, "antigravity", map[string]*workerFixture{"antigravity": resident})
		w.defaultRuntime = "conversation"
		if restoreResident {
			w.retainResidentLocked("codex", original)
		} else {
			w.owners["codex"] = original
		}
		w.open = func(runtime string) (retainedWorker, error) {
			if runtime == codexDelegationOwner {
				return independent, nil
			}
			return nil, errors.New("unexpected runtime")
		}
		w.routes[originalTask], w.routes[freshTask] = "codex", "codex"
		return w
	}
	pool := newPool()
	if err := original.Connect(t.Context()); err == nil {
		t.Fatal("fixture must not connect the old owner")
	}
	before, err := os.ReadFile(state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.StartWork(t.Context(), api.WorkStart{ID: originalTask}); err == nil || independent.starts != 0 {
		t.Fatal("old task was redirected to new work", err)
	}
	if _, err := pool.StartWork(t.Context(), api.WorkStart{ID: freshTask, TaskStart: api.TaskStart{RequestID: "fresh-codex-request", Prompt: "fixture"}}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(state)
	if err != nil || !bytes.Equal(before, after) || independent.starts != 1 {
		t.Fatal("new work changed the existing resident binding or started twice", err, independent.starts)
	}

	// Restore the separately loaded Worker owner, and later switch the resident
	// to Codex. Existing task handles must still route to their own ledger.
	pool = newPool()
	pool.owners[codexDelegationOwner] = independent
	activeCodex := &workerSwitchEngine{switchEngine: &switchEngine{testEngine: newTestEngine(), id: "codex"}, task: api.Task{ID: originalTask}}
	pool.SwitchResident("codex", activeCodex)
	if owner, _, err := pool.boundOwner(originalTask); err != nil || owner != activeCodex {
		t.Fatal("old task changed owner after switching", err)
	}
	if owner, _, err := pool.boundOwner(freshTask); err != nil || owner != independent {
		t.Fatal("fresh task lost its separate owner", err)
	}
	if result, err := pool.SendWork(context.Background(), api.TaskMessage{ID: freshTask, Prompt: "continuation"}); err != nil || result.ID != freshTask || independent.sends != 1 {
		t.Fatal("same-Worker continuation was misrouted", result, err)
	}
	states := pool.WorkStates()
	count := 0
	for _, s := range states {
		if s.Task.ID == freshTask && s.Runtime == "codex" {
			count++
		}
	}
	if count != 1 {
		t.Fatal("separate binding changed the product's Codex runtime identity", states)
	}
}

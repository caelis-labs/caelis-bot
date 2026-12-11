package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

func storeWorkerModel(t *testing.T, root, runtime string, value api.WorkExecutionSettings) {
	t.Helper()
	dir, err := providerDirectory(root, runtime)
	if err == nil {
		err = localstate.Write(filepath.Join(dir, "work-execution.json"), value)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestWorkerDefaultFollowsConversationOnlyWhenSelected(t *testing.T) {
	a, _, _ := newSwitchFixture(t, false, nil)
	if got := a.localWork.DefaultRuntime(); got != "conversation" {
		t.Fatal(got)
	}
	if err := a.activateRuntime(t.Context(), api.RuntimeSettings{Runtime: "caelis"}, true); err != nil {
		t.Fatal(err)
	}
	if got := a.localWork.DefaultRuntime(); got != "conversation" {
		t.Fatal(got)
	}

	root := t.TempDir()
	worker := &workerFixture{runtime: "codex", states: map[string]api.WorkState{}}
	resident := &workerFixture{runtime: "caelis", states: map[string]api.WorkState{}}
	pool := workPool(root, "caelis", map[string]*workerFixture{"caelis": resident, "codex": worker})
	if err := pool.SelectFirstRuntime("codex"); err != nil {
		t.Fatal(err)
	}
	selection, err := pool.LocalWorkerSelection()
	if err != nil || selection.Runtime != "codex" || selection.Work.Model != "" {
		t.Fatal(selection, err)
	}
	if _, err := pool.StartWork(t.Context(), api.WorkStart{ID: "new"}); err != nil {
		t.Fatal(err)
	}
	if pool.routes["new"] != "codex" || worker.starts != 1 {
		t.Fatal("provider-only preference routed to the conversation", pool.routes)
	}
	pool.defaultRuntime, pool.loadErr = "conversation", errors.New("force durable reload")
	pool.reloadSettingsLocked()
	if pool.DefaultRuntime() != "codex" {
		t.Fatal("read rewrote provider-only preference")
	}
}

type unavailableModelWorker struct {
	*workerFixture
	catalogReads int
	refusal      error
}

func (w *unavailableModelWorker) Models(context.Context) ([]api.ModelOption, error) {
	w.catalogReads++
	return nil, errors.New("startup must not read a directory")
}

func (w *unavailableModelWorker) StartWork(_ context.Context, in api.WorkStart) (api.Task, error) {
	if in.ExecutionOverride == nil || in.ExecutionOverride.Model != "removed-model" {
		return api.Task{}, errors.New("saved selector was not used")
	}
	return api.Task{Outcome: "rejected"}, w.refusal
}

func TestUnavailableExplicitDefaultRefusesNewWorkAndKeepsOriginalTask(t *testing.T) {
	for _, reason := range []string{"profile_unavailable", "worker_target_unavailable"} {
		root := t.TempDir()
		resident := &workerFixture{runtime: "caelis", states: map[string]api.WorkState{}}
		old := &unavailableModelWorker{workerFixture: &workerFixture{runtime: "codex", states: map[string]api.WorkState{"old": {Task: api.Task{ID: "old"}}}}, refusal: &api.WorkMessageRejection{Code: reason, Cause: errors.New("target could not open the selected model")}}
		pool := workPool(root, "caelis", map[string]*workerFixture{"caelis": resident})
		pool.defaultRuntime = "codex"
		pool.owners["codex"], pool.routes["old"] = old, "codex"
		storeWorkerModel(t, root, "codex", api.WorkExecutionSettings{Model: "removed-model"})
		result, err := pool.StartWork(t.Context(), api.WorkStart{ID: "new"})
		var rejection *api.WorkMessageRejection
		if result.Outcome != "rejected" || !errors.As(err, &rejection) || rejection.Code != reason {
			t.Fatal("the target refusal was lost", result, err)
		}
		if pool.DefaultRuntime() != "codex" || pool.routes["new"] != "codex" || pool.routes["old"] != "codex" || old.catalogReads != 0 || old.starts != 0 || resident.starts != 0 {
			t.Fatal("unavailable target changed original or future routes", pool.routes)
		}
		if _, err := pool.ReadWork(t.Context(), "old"); err != nil {
			t.Fatal(err)
		}
	}
}

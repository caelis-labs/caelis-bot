package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

type profileFixture struct {
	*workerFixture
	startsWith []api.WorkExecutionSettings
}

func (p *profileFixture) Models(context.Context) ([]api.ModelOption, error) {
	return []api.ModelOption{{Model: "hydrogen", Name: "Hydrogen", Efforts: []string{"medium", "high"}, DefaultEffort: "medium"}, {Model: "neon", Name: "Neon", Efforts: []string{"medium", "high"}, DefaultEffort: "high"}}, nil
}
func (p *profileFixture) StartWork(ctx context.Context, in api.WorkStart) (api.Task, error) {
	if in.ExecutionOverride != nil {
		p.startsWith = append(p.startsWith, *in.ExecutionOverride)
	}
	return p.workerFixture.StartWork(ctx, in)
}

func TestWorkerModelProfilesPreserveDefaultAndOriginalOwner(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	codex := &workerFixture{runtime: "codex", states: map[string]api.WorkState{}}
	agy := &profileFixture{workerFixture: &workerFixture{runtime: "antigravity", states: map[string]api.WorkState{}}}
	pool := workPool(root, "codex", map[string]*workerFixture{"codex": codex})
	pool.open = func(id string) (retainedWorker, error) {
		if id == "antigravity" {
			return agy, nil
		}
		return nil, errors.New("unavailable")
	}
	pool.defaultRuntime = "antigravity"
	dir, _ := providerDirectory(root, "antigravity")
	hydrogen := api.WorkerProfileID("antigravity", "hydrogen")
	neon := api.WorkerProfileID("antigravity", "neon")
	settings := api.WorkExecutionSettings{Model: "hydrogen", Profile: hydrogen, Effort: "medium"}
	prefs := filepath.Join(dir, "work-execution.json")
	if err := localstate.WriteConfirmed(prefs, settings); err != nil {
		t.Fatal(err)
	}
	for _, profile := range []string{"", neon} {
		id := "task-" + profile
		in := api.WorkStart{ID: id, TaskStart: api.TaskStart{RequestID: id, Profile: profile}}
		if _, err := pool.BindWork(ctx, in.TaskStart, id, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.StartWork(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	if agy.startsWith[0] != settings || agy.startsWith[1] != (api.WorkExecutionSettings{Model: "neon", Profile: neon, Effort: "high"}) {
		t.Fatalf("execution drifted: %#v", agy.startsWith)
	}
	if pool.DefaultRuntime() != "antigravity" {
		t.Fatal("override changed the default")
	}
	wrong := api.TaskStart{Profile: api.WorkerProfileID("antigravity", "missing")}
	var rejected *api.WorkMessageRejection
	if _, err := pool.BindWork(ctx, wrong, "wrong", ""); !errors.As(err, &rejected) || rejected.Code != "profile_unavailable" {
		t.Fatalf("unavailable profile: %v", err)
	}

	pool.defaultRuntime = "codex"
	if _, err := pool.SendWork(ctx, api.TaskMessage{ID: "task-" + neon, RequestID: "original-continue", Prompt: "continue"}); err != nil {
		t.Fatal(err)
	}
	if agy.sends != 1 || codex.starts != 0 || codex.sends != 0 {
		t.Fatalf("owner changed: agy=%d codex=%d", agy.sends, codex.sends)
	}
}

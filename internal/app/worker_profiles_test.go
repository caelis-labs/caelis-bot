package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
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
		if in.ExecutionOverride.Model == "missing" {
			return api.Task{Outcome: "rejected"}, profileUnavailable()
		}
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
	pool.catalogModels = func(ctx context.Context, runtime string) ([]api.ModelOption, error) {
		if runtime == "antigravity" {
			return agy.Models(ctx)
		}
		return nil, nil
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
	if agy.startsWith[0] != settings || agy.startsWith[1] != (api.WorkExecutionSettings{Model: "neon", Profile: neon}) {
		t.Fatalf("execution drifted: %#v", agy.startsWith)
	}
	if pool.DefaultRuntime() != "antigravity" {
		t.Fatal("override changed the default")
	}
	wrong := api.WorkStart{ID: "wrong", TaskStart: api.TaskStart{Profile: api.WorkerProfileID("antigravity", "missing")}}
	var rejected *api.WorkMessageRejection
	if _, err := pool.StartWork(ctx, wrong); !errors.As(err, &rejected) || rejected.Code != "profile_unavailable" {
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

func TestLocalCodexProfilesUseSettingsCatalogBeforeOpeningExecutionOwner(t *testing.T) {
	root := t.TempDir()
	source := &workerFixture{runtime: "caelis", states: map[string]api.WorkState{}}
	pool := workPool(root, "caelis", map[string]*workerFixture{"caelis": source})
	codexOpens := 0
	pool.open = func(runtime string) (retainedWorker, error) {
		if runtime == "codex" {
			codexOpens++
		}
		return nil, errors.New("synthetic disconnected original execution endpoint")
	}
	pool.catalogModels = func(_ context.Context, runtime string) ([]api.ModelOption, error) {
		if runtime != "codex" {
			return nil, nil
		}
		return []api.ModelOption{{Model: "gpt-6.2-sol", Name: "Sol", DefaultEffort: "high", Efforts: []string{"high"}}}, nil
	}
	profile := api.WorkerProfileID("codex", "gpt-6.2-sol")
	pool.queryCatalog = func(ctx context.Context, _ api.ModelProfileQuery) (api.ModelProfileListing, error) {
		models, err := pool.catalogModels(ctx, "codex")
		return api.ModelProfileListing{Profiles: profilesFor("codex", "Codex", models)}, err
	}
	profiles, err := pool.WorkerModelProfiles(t.Context(), "")
	index := slices.IndexFunc(profiles, func(candidate api.ModelProfile) bool { return candidate.ID == profile })
	if err != nil || index < 0 || profiles[index].Harness != "codex" || profiles[index].Model.Model != "gpt-6.2-sol" {
		t.Fatal("native local Codex profile did not match Settings", profiles, err)
	}
	runtime, execution, err := pool.ResolveWorkerProfile(t.Context(), profile)
	if err != nil || runtime != "codex" || execution != (api.WorkExecutionSettings{Profile: profile, Model: "gpt-6.2-sol"}) {
		t.Fatal("local profile could not resolve before connection", runtime, execution, err)
	}
	if codexOpens != 0 {
		t.Fatal("catalog attempted to connect to the stale Codex execution owner")
	}
}

func TestDelegateDefaultMatchesNewWork(t *testing.T) {
	ctx := t.Context()
	const model = "gpt-6.3-astra"
	worker := &profileFixture{workerFixture: &workerFixture{runtime: "codex", states: map[string]api.WorkState{}}}
	pool := workPool(t.TempDir(), "codex", nil)
	pool.resident = worker
	pool.choices = map[string]api.WorkExecutionSettings{"codex": {Model: model, Effort: "xhigh"}}
	stale := false
	pool.queryCatalog = func(_ context.Context, q api.ModelProfileQuery) (api.ModelProfileListing, error) {
		var listing api.ModelProfileListing
		for _, id := range []string{"caelis", "codex"} {
			if q.Source != "" && id != q.Source {
				continue
			}
			models := []api.ModelOption{{Model: model, Default: true, DefaultEffort: "medium", Efforts: []string{"medium", "xhigh"}}, {Model: "codex-model"}}
			listing.Sources = append(listing.Sources, api.ModelProfileSource{Source: id, Status: "ready", Stale: stale, Count: len(models)})
			listing.Profiles = append(listing.Profiles, profilesFor(id, id, models)...)
		}
		return listing, nil
	}
	read := func(source string) *api.DelegateDefault {
		t.Helper()
		l, err := pool.QueryWorkerModelProfiles(ctx, "", api.ModelProfileQuery{Source: source})
		if err != nil || l.Profiles[0].Model.DefaultEffort != "medium" || !l.Profiles[0].Model.Default {
			t.Fatal(l, err)
		}
		if len(l.Sources) == 2 && l.Sources[0].DelegateDefault != nil {
			t.Fatal("wrong source")
		}
		return l.Sources[len(l.Sources)-1].DelegateDefault
	}
	if read("caelis") != nil {
		t.Fatal("filtered source received codex preferences")
	}
	for _, tc := range []struct{ runtime, model, effort string }{{"codex", model, "xhigh"}, {"conversation", "codex-model", ""}} {
		pool.defaultRuntime = tc.runtime
		d := read("")
		if d == nil || d.Status != "resolved" || d.Profile != api.WorkerProfileID("codex", tc.model) || d.Model != tc.model || d.Effort != tc.effort || *read("codex") != *d {
			t.Fatal(d)
		}
		in := api.WorkStart{ID: tc.runtime, TaskStart: api.TaskStart{RequestID: tc.runtime}}
		if _, err := pool.BindWork(ctx, in.TaskStart, in.ID, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.StartWork(ctx, in); err != nil {
			t.Fatal(err)
		}
		got := worker.startsWith[len(worker.startsWith)-1]
		if got.Model != d.Model || got.Effort != d.Effort {
			t.Fatal(got, d)
		}
	}
	pool.defaultRuntime = "codex"
	stale = true
	if got := read(""); got == nil || *got != (api.DelegateDefault{Status: "unavailable"}) {
		t.Fatal(got)
	}
	stale = false
	for _, v := range []api.WorkExecutionSettings{{Model: "retired"}, {Model: model, Effort: "invalid"}, {}} {
		pool.choices["codex"] = v
		want := "unavailable"
		if v.Model == "" {
			want = "runtime"
		}
		if got := read(""); got == nil || *got != (api.DelegateDefault{Status: want}) {
			t.Fatal(got)
		}
	}
}

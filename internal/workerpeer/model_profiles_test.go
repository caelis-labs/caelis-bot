package workerpeer

import (
	"context"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type profileTarget struct {
	profile  api.ModelProfile
	effort   string
	resolved int
}

func (p *profileTarget) WorkerModelProfiles(context.Context, string) ([]api.ModelProfile, error) {
	return []api.ModelProfile{p.profile}, nil
}
func (p *profileTarget) ResolveWorkerProfile(_ context.Context, id string) (string, api.WorkExecutionSettings, error) {
	p.resolved++
	if id != p.profile.ID {
		return "", api.WorkExecutionSettings{}, errors.New("not on the target")
	}
	return p.profile.Harness, api.WorkExecutionSettings{Model: p.profile.Model.Model, Profile: id, Effort: p.effort}, nil
}

type profileOwner struct {
	*fixtureOwner
	admitted *api.WorkExecutionSettings
}

func (o *profileOwner) StartWork(ctx context.Context, in api.WorkStart) (api.Task, error) {
	o.admitted = in.ExecutionOverride
	return o.fixtureOwner.StartWork(ctx, in)
}

func TestPeerModelProfilesAreFrozenByTarget(t *testing.T) {
	root := t.TempDir()
	owner := &profileOwner{fixtureOwner: newFixtureOwner()}
	factory := func(_ context.Context, source, harness, dir string) (Owner, string, *api.WorkExecutionSettings, error) {
		if harness == "" {
			harness = "caelis"
		}
		return owner, harness, &api.WorkExecutionSettings{Model: "different-default"}, nil
	}
	srv, err := Open(root, factory)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	httpSrv := httptest.NewServer(srv)
	defer httpSrv.Close()
	connection := pairFixture(t, srv, httpSrv, "profile-origin")
	id := api.WorkerProfileID("codex", "target-model")
	catalog := &profileTarget{profile: api.ModelProfile{ID: id, Harness: "codex", Model: api.ModelOption{Model: "target-model"}}, effort: "medium"}
	srv.ConfigureModelProfiles(catalog)
	discovered, err := Call(ctx, connection, Request{Action: ModelProfiles})
	if err != nil || !discovered.ProfileSupport || len(discovered.Profiles) != 1 || discovered.Profiles[0].ID != id {
		t.Fatalf("discovery: %+v %v", discovered, err)
	}
	in := api.WorkStart{ID: "job", TaskStart: api.TaskStart{RequestID: "original-request", Prompt: "synthetic", Profile: id}}
	wrong := in
	wrong.Profile = api.WorkerProfileID("codex", "missing")
	if _, err := Call(ctx, connection, Request{Action: PrepareProfile, ID: wrong.ID, Runtime: "codex", Start: wrong}); err == nil {
		t.Fatal("unknown profile prepared")
	}
	prepared, err := Call(ctx, connection, Request{Action: PrepareProfile, ID: in.ID, Runtime: "codex", Start: in})
	if err != nil || prepared.Task.Profile != id {
		t.Fatalf("prepare: %+v %v", prepared, err)
	}
	in.Workspace = prepared.Task.Workspace
	if !filepath.IsAbs(in.Workspace) {
		t.Fatal("peer did not allocate a workspace")
	}
	// The peer host can restart and change preferences between preparation and
	// dispatch. Both the original harness and reviewed model remain frozen.
	catalog.effort = "high"
	reopened, err := Open(root, factory)
	if err != nil {
		t.Fatal(err)
	}
	reopened.ConfigureModelProfiles(catalog)
	other := httptest.NewServer(reopened)
	defer other.Close()
	connection.Address = other.URL
	if _, err := Call(ctx, connection, Request{Action: "start", Runtime: "codex", Start: in}); err == nil {
		t.Fatal("legacy start silently consumed an override")
	}
	if _, err := Call(ctx, connection, Request{Action: StartProfile, Runtime: "codex", Start: in}); err != nil {
		t.Fatal(err)
	}
	if owner.starts != 1 || owner.admitted == nil || owner.admitted.Model != "target-model" || owner.admitted.Effort != "medium" || catalog.resolved != 2 {
		t.Fatalf("dispatch drifted: starts=%d setting=%+v resolutions=%d", owner.starts, owner.admitted, catalog.resolved)
	}
	if _, err := Call(ctx, connection, Request{Action: StartProfile, Runtime: "codex", Start: in}); err != nil || owner.starts != 1 {
		t.Fatalf("duplicate dispatch: %d %v", owner.starts, err)
	}
}

func TestPeerWithoutModelProfilesCannotStartOverride(t *testing.T) {
	server, httpServer, owners := peerFixture(t)
	connection := pairFixture(t, server, httpServer, "old-peer-client")
	profile := api.WorkerProfileID("codex", "target-model")
	in := api.WorkStart{ID: "job", TaskStart: api.TaskStart{RequestID: "original-request", Prompt: "synthetic", Profile: profile}}
	if _, err := Call(t.Context(), connection, Request{Action: PrepareProfile, ID: in.ID, Runtime: "codex", Start: in}); err == nil {
		t.Fatal("unsupported request passed")
	}
	if _, err := Call(t.Context(), connection, Request{Action: StartProfile, Runtime: "codex", Start: in}); err == nil {
		t.Fatal("unsupported start passed")
	}
	if len(owners) != 0 {
		t.Fatal("unsupported override constructed an executable owner")
	}
}

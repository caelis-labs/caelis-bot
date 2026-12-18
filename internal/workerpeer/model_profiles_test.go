package workerpeer

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type profileTarget struct {
	profile  api.ModelProfile
	quota    *api.ModelSourceQuota
	effort   string
	resolved int
	listed   int
	empty    bool
	queries  []api.ModelProfileQuery
}

func (p *profileTarget) WorkerModelProfiles(context.Context, string) ([]api.ModelProfile, error) {
	p.listed++
	if p.empty {
		return nil, nil
	}
	return []api.ModelProfile{p.profile}, nil
}
func (p *profileTarget) QueryWorkerModelProfiles(ctx context.Context, machine string, q api.ModelProfileQuery) (api.ModelProfileListing, error) {
	p.queries = append(p.queries, q)
	if q.Source != "" && q.Source != p.profile.Harness {
		return api.ModelProfileListing{}, errors.New("wrong source")
	}
	models, err := p.WorkerModelProfiles(ctx, machine)
	return api.ModelProfileListing{Profiles: models, Sources: []api.ModelProfileSource{{Source: p.profile.Harness, Count: len(models), Quota: p.quota}}}, err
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
	catalog := &profileTarget{
		profile: api.ModelProfile{ID: id, Harness: "codex", Model: api.ModelOption{Model: "target-model"}},
		quota: &api.ModelSourceQuota{
			Source:     "codex",
			ObservedAt: "2026-12-18T01:00:00Z",
			Groups: []api.QuotaGroup{{
				ID:      "codex",
				Name:    "Codex",
				Windows: []api.QuotaWindow{{ID: "codex:primary", Window: "5h", WindowMinutes: 300, RemainingPercent: 64}},
			}},
		},
		effort: "medium",
	}
	srv.ConfigureModelProfiles(catalog)
	query := api.ModelProfileQuery{Source: "codex", Refresh: true}
	discovered, err := Call(ctx, connection, Request{Action: ScopedModelProfiles, ProfileQuery: &query})
	if err != nil || !discovered.ProfileSupport || len(discovered.Profiles) != 1 || discovered.Profiles[0].ID != id ||
		len(catalog.queries) != 1 || catalog.queries[0] != query ||
		len(discovered.ProfileSources) != 1 || discovered.ProfileSources[0].Quota == nil ||
		len(discovered.ProfileSources[0].Quota.Groups) != 1 ||
		discovered.ProfileSources[0].Quota.Groups[0].Windows[0].RemainingPercent != 64 {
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

func TestPeerTaskEffortFrozenByDestination(t *testing.T) {
	for _, profile := range []string{"", api.WorkerProfileID("codex", "chosen")} {
		t.Run("profile-"+profile, func(t *testing.T) {
			owner := &profileOwner{fixtureOwner: newFixtureOwner()}
			saved := api.WorkExecutionSettings{Model: "default", Effort: "normal"}
			srv, err := Open(t.TempDir(), func(context.Context, string, string, string) (Owner, string, *api.WorkExecutionSettings, error) {
				return owner, "codex", &saved, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			srv.ConfigureModelProfiles(&profileTarget{profile: api.ModelProfile{ID: profile, Harness: "codex", Model: api.ModelOption{Model: "chosen"}}, effort: "normal"})
			h := httptest.NewServer(srv)
			defer h.Close()
			conn := pairFixture(t, srv, h, "effort-origin")
			in := api.WorkStart{ID: "effort-job", TaskStart: api.TaskStart{RequestID: "effort-request", Prompt: "test", Profile: profile, Effort: "deep"}}
			prepared, err := Call(t.Context(), conn, Request{Action: PrepareEffort, Runtime: "codex", ID: in.ID, Start: in})
			if err != nil {
				t.Fatal(err)
			}
			in.Workspace = prepared.Task.Workspace
			if saved.Effort != "normal" {
				t.Fatal("modified peer preference")
			}
			saved.Model = "later"
			start := Request{Action: StartEffort, Runtime: "codex", Start: in}
			wrong := start
			wrong.Start.Effort = "normal"
			if _, err := Call(t.Context(), conn, wrong); err == nil {
				t.Fatal("changed effort passed")
			}
			wrong = start
			wrong.Action = StartProfile
			if _, err := Call(t.Context(), conn, wrong); err == nil {
				t.Fatal("legacy action passed")
			}
			if _, err := Call(t.Context(), conn, start); err != nil {
				t.Fatal(err)
			}
			model := "default"
			if profile != "" {
				model = "chosen"
			}
			if owner.starts != 1 || owner.admitted == nil || owner.admitted.Model != model || owner.admitted.Effort != "deep" || owner.ops[in.RequestID].Fingerprint != api.WorkFingerprint(in) {
				t.Fatal(owner.starts, owner.admitted, owner.ops)
			}
		})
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

// The source-side parser in main 11ff8d32 accepted only these opaque handles.
func legacySourceHarness(profile string) string {
	first, rest, ok := strings.Cut(profile, ":")
	if !ok {
		return ""
	}
	harness := first
	if first == "acp" {
		harness, rest, ok = strings.Cut(rest, ":")
		if !ok || harness != "antigravity" {
			return ""
		}
	} else if first != "codex" && first != "caelis" {
		return ""
	}
	if len(rest) != 16 {
		return ""
	}
	if _, err := hex.DecodeString(rest); err != nil {
		return ""
	}
	return harness
}

func TestLegacyPeerListsSelectsAndStartsOnNewTarget(t *testing.T) {
	root := t.TempDir()
	owner := &profileOwner{fixtureOwner: newFixtureOwner()}
	factory := func(_ context.Context, _, harness, _ string) (Owner, string, *api.WorkExecutionSettings, error) {
		return owner, harness, nil, nil
	}
	catalog := &profileTarget{profile: api.ModelProfile{ID: api.WorkerProfileID("codex", "requested-model"),
		Harness: "codex", Model: api.ModelOption{Model: "requested-model"}}}
	open := func() (*Server, *httptest.Server) {
		t.Helper()
		s, err := Open(root, factory)
		if err != nil {
			t.Fatal(err)
		}
		s.ConfigureModelProfiles(catalog)
		h := httptest.NewServer(s)
		t.Cleanup(h.Close)
		return s, h
	}
	s, h := open()
	ctx := t.Context()
	connection := pairFixture(t, s, h, "legacy-client")
	another := pairFixture(t, s, h, "other-client")
	list, err := Call(ctx, connection, Request{Action: ModelProfiles}) // Legacy wire has no profileQuery.
	if err != nil || !list.ProfileSupport || len(list.Profiles) != 1 {
		t.Fatal(list, err)
	}
	profile := list.Profiles[0].ID
	harness := legacySourceHarness(profile)
	if harness != "codex" {
		t.Fatalf("11ff8d32 source refused the advertised handle %q before contacting the target", profile)
	}
	catalog.empty = true
	empty, err := Call(ctx, connection, Request{Action: ModelProfiles})
	if err != nil || len(empty.Profiles) != 0 {
		t.Fatalf("temporary catalog returned unexpected entries: %+v, %v", empty, err)
	}
	catalog.empty = false
	_, restarted := open()
	connection.Address, another.Address = restarted.URL, restarted.URL
	in := api.WorkStart{ID: "legacy-job", TaskStart: api.TaskStart{RequestID: "legacy-original", Prompt: "synthetic", Profile: profile}}
	prep := Request{Action: PrepareProfile, ID: in.ID, Runtime: harness, Start: in}
	if _, err := Call(ctx, another, prep); err == nil {
		t.Fatal("another source resolved a handle it never listed")
	}
	prepared, err := Call(ctx, connection, prep)
	if err != nil || prepared.Task.Profile != profile {
		t.Fatal(prepared, err)
	}
	in.Workspace = prepared.Task.Workspace
	reply, err := Call(ctx, connection, Request{Action: StartProfile, Runtime: harness, Start: in})
	if err != nil || reply.Task.Outcome != "accepted" || owner.starts != 1 || owner.admitted == nil ||
		owner.admitted.Model != "requested-model" || owner.admitted.Profile != profile || catalog.listed != 2 {
		t.Fatalf("legacy choice drifted or enumerated again: reply=%+v error=%v selected=%+v lists=%d", reply.Task, err, owner.admitted, catalog.listed)
	}
}

package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func profilesFor(harness, label string, models []api.ModelOption) []api.ModelProfile {
	out := make([]api.ModelProfile, 0, len(models))
	for _, model := range models {
		model.Profile = api.WorkerProfileID(harness, model.Model)
		name := model.Name
		if name == "" {
			name = model.Model
		}
		out = append(out, api.ModelProfile{ID: model.Profile, DisplayName: name + " (" + label + ")", Harness: harness, Model: model})
	}
	return out
}

func profileUnavailable() error {
	return &api.WorkMessageRejection{Code: "profile_unavailable", Cause: errors.New("The selected model profile is unavailable. Read profiles for the target source and use the exact returned profile.")}
}

func (w *localWorkers) modelsFromCatalog(ctx context.Context, runtime string) ([]api.ModelOption, error) {
	if w.catalogModels == nil {
		return nil, errors.New("model catalog unavailable")
	}
	return w.catalogModels(ctx, runtime)
}

func (w *localWorkers) WorkerModelProfiles(ctx context.Context, _ string) ([]api.ModelProfile, error) {
	listing, err := w.QueryWorkerModelProfiles(ctx, "", api.ModelProfileQuery{})
	return listing.Profiles, err
}

func (w *localWorkers) QueryWorkerModelProfiles(ctx context.Context, machine string, q api.ModelProfileQuery) (api.ModelProfileListing, error) {
	if w.queryCatalog == nil {
		return api.ModelProfileListing{}, errors.New("Worker model profiles are unavailable")
	}
	listing, err := w.queryCatalog(ctx, q)
	if err == nil && machine == "" {
		w.markDelegateDefault(ctx, &listing)
	}
	return listing, err
}

// Resolve only the selected source. Never start an inactive execution owner
// or substitute the catalog recommendation for a workspace-dependent default.
func (w *localWorkers) markDelegateDefault(ctx context.Context, listing *api.ModelProfileListing) {
	w.settingsMu.Lock()
	w.mu.Lock()
	w.reloadSettingsLocked()
	runtime := w.defaultRuntime
	follow := runtime == "conversation"
	var owner api.WorkRuntime
	if follow {
		runtime, owner = w.admissionOwnerLocked(ctx)
	}
	w.mu.Unlock()
	i := slices.IndexFunc(listing.Sources, func(s api.ModelProfileSource) bool { return s.Source == runtime })
	if i < 0 {
		w.settingsMu.Unlock()
		return
	}
	source := &listing.Sources[i]
	work, err := w.defaultWorkModel()
	w.settingsMu.Unlock()
	if err != nil {
		return
	}
	if source.Status == "catalog_pending" {
		return
	}
	d := &api.DelegateDefault{Status: "unavailable"}
	source.DelegateDefault = d
	if source.Status != "ready" || source.Stale || source.Refreshing {
		return
	}
	if follow {
		reader, ok := owner.(conversationExecutionReader)
		if !ok {
			return
		}
		work, err = reader.ConversationExecution(ctx)
		if err != nil || work.Model == "" {
			return
		}
	}
	if work.Model == "" {
		d.Status = "runtime"
		return
	}
	for _, p := range listing.Profiles {
		if p.Harness != runtime || p.Model.Model != work.Model {
			continue
		}
		if work.Effort != "" && api.ValidateWorkExecution(work, []api.ModelOption{p.Model}) != nil {
			return
		}
		*d = api.DelegateDefault{Status: "resolved", Profile: p.ID, Model: work.Model, Effort: work.Effort}
		return
	}
}

const coldCatalogBudget = 750 * time.Millisecond

func (s *runtimeSetup) queryModelProfiles(ctx context.Context, q api.ModelProfileQuery) (api.ModelProfileListing, error) {
	intent := catalogOverview
	var ids []string
	if q.Source != "" {
		if _, ok := s.catalogAdapters[q.Source]; !ok {
			return api.ModelProfileListing{}, errors.New("unknown model catalog source")
		}
		ids = []string{q.Source}
		if q.Refresh {
			intent = catalogRefresh
		}
	} else {
		if q.Refresh {
			return api.ModelProfileListing{}, errors.New("choose a single model catalog source to refresh")
		}
		for id := range s.catalogAdapters {
			ids = append(ids, id)
		}
		slices.Sort(ids)
	}
	type group struct {
		source       api.ModelProfileSource
		profiles     []api.ModelProfile
		quotaProfile api.RuntimeSettings
		quotaScope   string
		key          string
	}
	groups := make([]group, len(ids))
	var queries sync.WaitGroup
	for i, id := range ids {
		queries.Go(func() {
			adapter := s.catalogAdapters[id]
			source := api.ModelProfileSource{Source: id, Name: adapter.name, Status: "unavailable"}
			p, err := s.Profile(id)
			var profiles []api.ModelProfile
			var quotaProfile api.RuntimeSettings
			var quotaScope, key string
			if err == nil {
				key = adapter.key(p)
				wait, cancel := context.WithTimeout(ctx, coldCatalogBudget)
				state, catalogErr := s.modelCatalog(wait, p, intent)
				cancel()
				if errors.Is(catalogErr, context.DeadlineExceeded) && ctx.Err() == nil {
					source.Status, source.Refreshing = "catalog_pending", true
				}
				if catalogErr == nil {
					source.Status, source.UpdatedAt = state.State, state.CatalogUpdatedAt
					source.Stale, source.Refreshing = state.CatalogStale, state.CatalogRefreshing

					if state.State == "ready" {
						models, _ := setupModelOptions(state.Models)
						profiles = profilesFor(id, adapter.name, models)
					}
					if adapter.quota != nil && p.Runtime == id && validSetup(p) == nil {
						if state.State == "missing" || state.State == "login" || state.State == "incompatible" || id == "codex" && (state.State != "ready" || state.AccountType != "chatgpt") {
							s.quotas.Invalidate(id)
						} else {
							quotaProfile = p
							quotaScope = s.quotaScope(p, adapter)
							s.readSourceQuota(ctx, p, adapter, listQuotaBudget, q.Refresh)
						}
					}
				}
			}
			source.Count = len(profiles)
			groups[i] = group{source, profiles, quotaProfile, quotaScope, key}
		})
	}
	queries.Wait()
	out := api.ModelProfileListing{Profiles: []api.ModelProfile{}, Sources: make([]api.ModelProfileSource, 0, len(groups))}
	for _, group := range groups {
		id := group.source.Source
		if current, err := s.Profile(id); err != nil || group.key != s.catalogAdapters[id].key(current) {
			group.source = api.ModelProfileSource{Source: id, Name: group.source.Name, Status: "catalog_pending"}
			group.profiles = nil
			group.quotaProfile = api.RuntimeSettings{}
		}
		if p := group.quotaProfile; p.Runtime != "" {
			scope := s.quotaScope(p, s.catalogAdapters[p.Runtime])
			if scope == group.quotaScope {
				group.source.Quota = s.quotas.cached(p.Runtime, scope)
			}
		}
		out.Profiles = append(out.Profiles, group.profiles...)
		out.Sources = append(out.Sources, group.source)
	}
	return out, ctx.Err()
}

func (w *localWorkers) ResolveWorkerProfile(_ context.Context, id string) (string, api.WorkExecutionSettings, error) {
	runtime := api.WorkerProfileHarness(id)
	if !api.SupportedWorkerHarness(runtime) {
		return "", api.WorkExecutionSettings{}, profileUnavailable()
	}
	saved, err := w.savedWorkExecution(runtime)
	if err != nil {
		return "", api.WorkExecutionSettings{}, err
	}
	_, model := api.WorkerProfileTarget(id)
	if saved.Model != "" && api.WorkerProfileMatches(id, runtime, saved.Model) {
		saved.Profile = id
		return runtime, saved, nil
	}
	if model != "" {
		return runtime, api.WorkExecutionSettings{Profile: id, Model: model}, nil
	}
	return "", api.WorkExecutionSettings{}, profileUnavailable()
}

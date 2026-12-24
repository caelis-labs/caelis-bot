package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/caelisruntime"
	"github.com/caelis-labs/caelis-bot/internal/modelcatalog"
)

type catalogIntent int

const (
	catalogRead catalogIntent = iota
	catalogRefresh
	catalogOverview
)

// An adapter with a discovery identity creates temporary sessions to enumerate
// its models. All such adapters use the same on-demand snapshot policy.
type catalogAdapter struct {
	name          string
	inspect       func(context.Context, api.RuntimeSettings) (api.SetupState, error)
	identity      func(api.RuntimeSettings) string
	validate      func(context.Context, api.RuntimeSettings, api.WorkExecutionSettings) error
	quotaTimeout  time.Duration
	quotaIdentity func(api.RuntimeSettings) string
	quota         func(context.Context, api.RuntimeSettings) (*api.ModelSourceQuota, error)
}

func (s *runtimeSetup) modelCatalogAdapters() map[string]catalogAdapter {
	return map[string]catalogAdapter{
		"caelis": {name: "Caelis", inspect: func(ctx context.Context, p api.RuntimeSettings) (api.SetupState, error) {
			return s.inspectNative(ctx, p, false)
		}},
		"codex": {
			name: "Codex",
			inspect: func(ctx context.Context, p api.RuntimeSettings) (api.SetupState, error) {
				return s.inspectNative(ctx, p, true)
			},
			quotaTimeout:  codexQuotaTimeout,
			quotaIdentity: func(p api.RuntimeSettings) string { return s.codex.QuotaIdentity(p.CLIPath) },
			quota: func(ctx context.Context, p api.RuntimeSettings) (*api.ModelSourceQuota, error) {
				return s.codex.ReadQuota(ctx, p.CLIPath)
			},
		},
		acp.Antigravity: s.acpCatalogAdapter("Antigravity", acp.AntigravityAgent),
	}
}

func (s *runtimeSetup) acpCatalogAdapter(name string, agent func(string) acp.Agent) catalogAdapter {
	adapter := catalogAdapter{name: name, identity: func(p api.RuntimeSettings) string {
		return agent(p.CLIPath).CatalogIdentity()
	}, inspect: func(ctx context.Context, p api.RuntimeSettings) (api.SetupState, error) {
		return acp.Inspect(ctx, agent(p.CLIPath), filepath.Join(s.app.root, "providers", p.Runtime, "discovery"))
	}, validate: func(ctx context.Context, p api.RuntimeSettings, work api.WorkExecutionSettings) error {
		return acp.ValidateExecution(ctx, agent(p.CLIPath), filepath.Join(s.app.root, "providers", p.Runtime, "discovery"), work)
	}}
	if acp.SupportsQuota(agent("")) {
		adapter.quotaTimeout = antigravityQuotaTimeout
		adapter.quotaIdentity = adapter.identity
		adapter.quota = func(ctx context.Context, p api.RuntimeSettings) (*api.ModelSourceQuota, error) {
			return acp.ReadAntigravityQuota(ctx, agent(p.CLIPath))
		}
	}
	return adapter
}

func (s *runtimeSetup) quotaScope(p api.RuntimeSettings, adapter catalogAdapter) string {
	current, err := s.Profile(p.Runtime)
	if err != nil || current != p || adapter.quotaIdentity == nil {
		return ""
	}
	return adapter.quotaIdentity(current)
}

func (s *runtimeSetup) readSourceQuota(ctx context.Context, p api.RuntimeSettings, adapter catalogAdapter, waitBudget time.Duration, force bool) *api.ModelSourceQuota {
	if s.quotas == nil || adapter.quota == nil || adapter.quotaIdentity == nil {
		return nil
	}
	timeout := adapter.quotaTimeout
	if timeout <= 0 {
		timeout = codexQuotaTimeout
	}
	return s.quotas.Read(ctx, p.Runtime, func() string {
		return s.quotaScope(p, adapter)
	}, timeout, waitBudget, force, func(fetchCtx context.Context) (*api.ModelSourceQuota, error) {
		return adapter.quota(fetchCtx, p)
	})
}

func (a catalogAdapter) key(p api.RuntimeSettings) string {
	var identity string
	switch {
	case a.identity != nil:
		identity = a.identity(p)
	case a.quotaIdentity != nil:
		identity = a.quotaIdentity(p)
	default:
		// Fingerprint replacement and credential/config writes without reading secrets.
		dir, err := caelisruntime.Store(p.CaelisStore)
		if err != nil {
			return ""
		}
		identity = dir
		for _, file := range []string{"config.json", "runtime/service/discovery.json", "runtime/service/auth.token", "providers/chatgpt/auth.json", "providers/grok/auth.json"} {
			if info, err := os.Stat(filepath.Join(dir, file)); err == nil {
				identity += fmt.Sprintf(":%s:%d:%d", file, info.ModTime().UnixNano(), info.Size())
			}
		}
	}
	if info, err := os.Stat(p.CLIPath); err == nil && identity != "" {
		identity += fmt.Sprintf(":%d:%d", info.ModTime().UnixNano(), info.Size())
	}
	if identity == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(p.CLIPath + "\x00" + identity))
	return hex.EncodeToString(sum[:])
}

func (s *runtimeSetup) validateWorkerSelection(ctx context.Context, runtime string, work api.WorkExecutionSettings) (bool, error) {
	adapter := s.catalogAdapters[runtime]
	if adapter.validate == nil {
		return false, nil
	}
	p, err := s.Profile(runtime)
	if err != nil {
		return true, err
	}
	identity := adapter.key(p)
	if identity == "" {
		return true, profileUnavailable()
	}
	if err := adapter.validate(ctx, p, work); err != nil {
		if ctx.Err() != nil {
			return true, ctx.Err()
		}
		return true, &api.SetupBlockedError{Code: "worker_model_parameters_unavailable", Message: s.app.text("selectAvailableModel")}
	}
	current, err := s.Profile(runtime)
	if err != nil {
		return true, err
	}
	if current != p || adapter.key(current) != identity {
		return true, &api.SetupBlockedError{Code: "worker_configuration_changed", Message: s.app.text("selectAvailableModel")}
	}
	return true, nil
}

func (s *runtimeSetup) modelCatalog(ctx context.Context, p api.RuntimeSettings, intent catalogIntent) (api.SetupState, error) {
	adapter, ok := s.catalogAdapters[p.Runtime]
	if !ok {
		return api.SetupState{}, errors.New("unknown model catalog source")
	}
	ctx, cancel := context.WithTimeout(ctx, setupReadBudget)
	defer cancel()
	if p.Runtime == "codex" && s.codex != nil {
		// The active login is owned by the requesting setup client.
		if login := s.codex.DeviceLogin(ctx); login != nil && (login.State == "pending" || login.State == "unknown" || login.State == "other-session") {
			intent = catalogRefresh
		}
	}
	state, err := s.discoveredCatalog(ctx, p, adapter, intent)
	if p.Runtime == "codex" && s.codex != nil {
		state.Login = s.codex.DeviceLogin(ctx)
	}
	if err != nil {
		return state, err
	}
	state.Settings = p
	state.Models = slices.Clone(state.Models)
	for i := range state.Models {
		if m := state.Models[i].Parameters; m != nil && m.Model != "" {
			// A fixture or cached snapshot may share its model metadata with readers.
			model := *m
			model.Efforts = slices.Clone(m.Efforts)
			model.ServiceTiers = slices.Clone(m.ServiceTiers)
			if m.ImageInput != nil {
				enabled := *m.ImageInput
				model.ImageInput = &enabled
			}
			model.Profile = api.WorkerProfileID(p.Runtime, model.Model)
			state.Models[i].Parameters = &model
		}
	}
	if state.State == "ready" || state.State == "models" {
		dir, _ := providerDirectory(s.app.root, p.Runtime)
		prefs, err := backend.LoadExecutionSettings(filepath.Join(dir, "execution.json"), api.ExecutionSettings{})
		if err != nil && !os.IsNotExist(err) {
			return state, err
		}
		applySetupSelection(&state, prefs)
	}
	return state, nil
}

// warmModels runs only on an application event. The quota readers can
// finish even when a model catalog is slow or its first waiter leaves.
func (s *runtimeSetup) warmModels(ctx context.Context) {
	var reads sync.WaitGroup
	for id, adapter := range s.catalogAdapters {
		reads.Go(func() { _, _ = s.InspectSaved(ctx, id) })
		if adapter.quota != nil {
			reads.Go(func() { _, _ = s.ModelSourceQuota(ctx, id) })
		}
	}
	reads.Wait()
}

func (s *runtimeSetup) invalidateNative(source string) {
	if s.nativeCatalogs != nil {
		s.nativeCatalogs.Invalidate(source)
	}
	s.quotas.Invalidate(source)
}

// A deadline on a listing limits only its waiter. Settings can join the same
// flight to completion. Mutations and shutdown cancel the owning operation.
func (s *runtimeSetup) discoveredCatalog(ctx context.Context, p api.RuntimeSettings, adapter catalogAdapter, intent catalogIntent) (api.SetupState, error) {
	store := s.catalogs
	if adapter.identity == nil {
		store = s.nativeCatalogs
	}
	state := api.SetupState{State: "catalog_pending", AgentName: adapter.name, Models: []api.SetupChoice{}}
	key := adapter.key(p)
	if store == nil || key == "" {
		state.State = "unavailable"
		return state, nil
	}
	saved, _ := s.Profile(p.Runtime)
	done := store.Refresh(p.Runtime, key, intent == catalogRefresh, setupReadBudget, func(loadCtx context.Context) (api.SetupState, error) {
		result, err := adapter.inspect(loadCtx, p)
		if current, _ := s.Profile(p.Runtime); current != saved || adapter.key(p) != key {
			return api.SetupState{}, errors.New("model catalog source changed")
		}
		result.Login, result.SelectedExecution, result.SelectedModel = nil, nil, ""
		result.Settings = api.RuntimeSettings{}
		if adapter.identity != nil {
			result.Message, result.Installation.Message = "", ""
		}
		if err != nil {
			return api.SetupState{}, err
		}
		if result.State != "ready" && result.State != "models" {
			err = errors.New("model discovery unavailable")
			switch result.State {
			case "login", "missing", "incompatible", "service":
				err = modelcatalog.ErrUnavailable
			}
		}
		return result, err
	})
	snapshot, err := store.Read(ctx, p.Runtime, key)
	if err != nil {
		return state, err
	}
	// A listing or Settings preview can use the previous observation immediately.
	if snapshot.Refreshing && (intent != catalogOverview || snapshot.Observed.IsZero()) {
		select {
		case <-done:
		case <-ctx.Done():
			return state, ctx.Err()
		}
		snapshot, err = store.Read(ctx, p.Runtime, key)
		if err != nil {
			return state, err
		}
	}
	if current, _ := s.Profile(p.Runtime); current != saved || adapter.key(p) != key {
		return state, errors.New("model catalog source changed")
	}
	if !snapshot.Observed.IsZero() {
		state = snapshot.Value
		state.CatalogUpdatedAt = snapshot.Observed.UTC().Format(time.RFC3339Nano)
		state.CatalogStale = snapshot.Failed || snapshot.Refreshing
	} else if snapshot.Attempt.State != "" {
		state = snapshot.Attempt
	} else if snapshot.Failed {
		state.State = "unavailable"
		if adapter.identity == nil {
			return state, errors.New("native model inspection failed")
		}
	}
	state.CatalogRefreshing = snapshot.Refreshing
	return state, nil
}

func (s *runtimeSetup) workerCatalog(ctx context.Context, runtime string) ([]api.ModelOption, error) {
	return s.SetupModels(ctx, runtime)
}

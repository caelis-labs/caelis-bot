package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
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
			quotaIdentity: s.codexQuotaIdentity,
			quota:         s.readCodexQuota,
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
		adapter.quotaIdentity = func(p api.RuntimeSettings) string {
			return agent(p.CLIPath).CatalogIdentity()
		}
		adapter.quota = func(ctx context.Context, p api.RuntimeSettings) (*api.ModelSourceQuota, error) {
			return acp.ReadAntigravityQuota(ctx, agent(p.CLIPath))
		}
	}
	return adapter
}

type codexResidentQuota interface {
	Quota(context.Context) (*api.ModelSourceQuota, bool)
	QuotaIdentity() (string, bool)
}

func (s *runtimeSetup) activeCodexResident(p api.RuntimeSettings) codexResidentQuota {
	active := s.app.Backend.RuntimeSettings()
	if active.Runtime != "codex" || active.CLIPath != p.CLIPath {
		return nil
	}
	resident, ok := s.app.currentEngine().(codexResidentQuota)
	if !ok {
		return nil
	}
	return resident
}

func (s *runtimeSetup) codexQuotaIdentity(p api.RuntimeSettings) string {
	if resident := s.activeCodexResident(p); resident != nil {
		if id, ok := resident.QuotaIdentity(); ok {
			return id
		}
	}
	if s.codex == nil {
		return ""
	}
	return s.codex.QuotaIdentity(p.CLIPath)
}

func (s *runtimeSetup) readCodexQuota(ctx context.Context, p api.RuntimeSettings) (*api.ModelSourceQuota, error) {
	if resident := s.activeCodexResident(p); resident != nil {
		if quota, handled := resident.Quota(ctx); handled {
			return quota, nil
		}
	}
	if s.codex == nil {
		return nil, nil
	}
	return s.codex.ReadQuota(ctx, p.CLIPath)
}

func (s *runtimeSetup) listQuotaWait() time.Duration {
	if s.listQuotaBudget > 0 {
		return s.listQuotaBudget
	}
	return defaultListQuotaBudget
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
		return adapter.quotaIdentity(p)
	}, timeout, waitBudget, force, func(fetchCtx context.Context) (*api.ModelSourceQuota, error) {
		return adapter.quota(fetchCtx, p)
	})
}

func (a catalogAdapter) key(p api.RuntimeSettings) string {
	identity := a.identity(p)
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
	var state api.SetupState
	var err error
	if adapter.identity == nil {
		state, err = adapter.inspect(ctx, p)
		if err == nil && (state.State == "ready" || state.State == "models") {
			state.CatalogUpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		}
	} else {
		state, err = s.discoveredCatalog(ctx, p, adapter, intent)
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

func (s *runtimeSetup) discoveredCatalog(ctx context.Context, p api.RuntimeSettings, adapter catalogAdapter, intent catalogIntent) (api.SetupState, error) {
	state := api.SetupState{State: "catalog_pending", AgentName: adapter.name, Models: []api.SetupChoice{}}
	if s.catalogs == nil {
		state.State = "unavailable"
		return state, nil
	}
	key := adapter.key(p)
	if key == "" {
		state.State = "unavailable"
		return state, nil
	}
	snapshot, err := s.catalogs.Read(ctx, p.Runtime, key)
	if err != nil {
		return state, err
	}
	if intent == catalogRefresh || intent == catalogRead && snapshot.Observed.IsZero() {
		done := s.catalogs.Refresh(p.Runtime, key, intent == catalogRefresh, setupReadBudget, func(ctx context.Context) (api.SetupState, error) {
			result, err := adapter.inspect(ctx, p)
			if adapter.key(p) != key {
				return api.SetupState{}, errors.New("model catalog source changed")
			}
			result.Login, result.SelectedExecution, result.SelectedModel = nil, nil, ""
			result.Settings = api.RuntimeSettings{}
			result.Message, result.Installation.Message = "", ""
			if err == nil && result.State != "ready" && result.State != "models" {
				err = errors.New("model discovery unavailable")
			}
			return result, err
		})
		select {
		case <-ctx.Done():
			return state, ctx.Err()
		case <-done:
		}
		snapshot, err = s.catalogs.Read(ctx, p.Runtime, adapter.key(p))
		if err != nil {
			return state, err
		}
	}
	if intent != catalogRefresh && !snapshot.Observed.IsZero() && adapter.key(p) != key {
		return state, nil
	}
	if !snapshot.Observed.IsZero() {
		state = snapshot.Value
		state.CatalogUpdatedAt = snapshot.Observed.UTC().Format(time.RFC3339Nano)
	} else if snapshot.Attempt.State != "" {
		state = snapshot.Attempt
	} else if snapshot.Failed {
		state.State = "unavailable"
	}
	state.CatalogRefreshing = snapshot.Refreshing
	state.CatalogStale = snapshot.Failed && !snapshot.Observed.IsZero()
	return state, nil
}

func (s *runtimeSetup) workerCatalog(ctx context.Context, runtime string) ([]api.ModelOption, error) {
	return s.SetupModels(ctx, runtime)
}

package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/acp"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis"
	"github.com/caelis-labs/caelis-bot/internal/backend/codex"
)

func catalogIdentity(profile api.RuntimeSettings) string {
	identity := []string{profile.CLIPath, profile.CaelisStore}
	switch profile.Runtime {
	case "codex":
		identity = append(identity, codex.CatalogIdentity())
	case acp.Antigravity:
		identity = append(identity, acp.AntigravityAgent(profile.CLIPath).CatalogIdentity())
	case "caelis":
		scope, principal := caelis.CatalogIdentity(profile)
		key := hashCatalogIdentity(append(identity, scope))
		if principal == "" {
			return key + ":"
		}
		return key + ":" + hashCatalogIdentity([]string{principal})
	}
	return hashCatalogIdentity(identity)
}

func hashCatalogIdentity(identity []string) string {
	sum := sha256.Sum256([]byte(strings.Join(identity, "\x00")))
	return hex.EncodeToString(sum[:])
}

func (s *runtimeSetup) invalidateModelCatalog(runtime string) {
	if s.catalogs != nil {
		s.catalogs.Invalidate(runtime, false)
	}
}

func (s *runtimeSetup) refreshCatalog(p api.RuntimeSettings, force bool) <-chan struct{} {
	if s.catalogs == nil {
		return nil
	}
	identity := catalogIdentity(p)
	return s.catalogs.Refresh(p.Runtime, identity, force, setupReadBudget, func(ctx context.Context) (api.SetupState, error) {
		state, err := s.inspectCatalog(ctx, p)
		if catalogIdentity(p) != identity {
			return api.SetupState{}, errors.New("model catalog source changed")
		}
		// The database stores model metadata, never credentials or device codes.
		state.Login, state.SelectedExecution, state.SelectedModel = nil, nil, ""
		state.Message, state.Installation.Message = "", ""
		if state.State == "unavailable" || state.State == "service" || state.State == "incompatible" || state.LoginPending {
			err = errors.New("model catalog unavailable")
		}
		return state, err
	})
}

func (s *runtimeSetup) observeCatalogs(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		for _, runtime := range api.WorkerHarnesses {
			p, err := s.Profile(runtime)
			if err == nil && (s.discoverDefaultCatalogs && s.app.HasRuntimeChoice() || p.CLIPath != "" || p.CaelisStore != "") {
				s.refreshCatalog(p, false)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *runtimeSetup) readCatalog(ctx context.Context, p api.RuntimeSettings) (api.SetupState, error) {
	state := api.SetupState{Settings: p, State: "catalog_pending", Models: []api.SetupChoice{}}
	if s.catalogs == nil {
		state.State = "unavailable"
		return state, nil
	}
	snapshot, err := s.catalogs.Read(ctx, p.Runtime, catalogIdentity(p))
	if err != nil {
		return state, err
	}
	if !snapshot.Observed.IsZero() {
		state = snapshot.Value
		state.CatalogUpdatedAt = snapshot.Observed.UTC().Format(time.RFC3339Nano)
	} else if snapshot.Attempt.State != "" {
		state = snapshot.Attempt
		if state.State != "service" && state.State != "incompatible" {
			state.State = "unavailable"
		}
	} else if snapshot.Failed {
		state.State = "unavailable"
	}
	state.CatalogRefreshing = snapshot.Refreshing
	state.CatalogStale = snapshot.Failed && !snapshot.Observed.IsZero()
	state.Settings = p
	if p.Runtime == "codex" {
		state.Login, state.LoginPending = s.codex.LoginStatus(ctx)
		if state.LoginPending {
			state.State, state.Models = "login", []api.SetupChoice{}
			state.Installation.Installed = true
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

func (s *runtimeSetup) workerCatalog(ctx context.Context, runtime string) ([]api.ModelOption, error) {
	p, err := s.Profile(runtime)
	if err != nil {
		return nil, err
	}
	state, err := s.readCatalog(ctx, p)
	if err != nil {
		return nil, err
	}
	if state.State == "catalog_pending" || state.State == "unavailable" {
		return nil, &api.SetupBlockedError{Code: "worker_catalog_unavailable", Message: s.app.text("workerCatalogUnavailable")}
	}
	models, _ := setupModelOptions(state.Models)
	return models, nil
}

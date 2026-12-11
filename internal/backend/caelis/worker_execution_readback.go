package caelis

import (
	"context"
	"errors"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

// Native provider sessions expose their model through presentation. Managed
// ACP sessions keep the selected profile in the session's controller placement.
func readNativeWorkerExecution(ctx context.Context, c *client, sid string, requested wire.SessionProfile) (api.WorkExecutionSettings, string, error) {
	if strings.HasPrefix(requested.Model, "acp:") {
		return readNativeACPWorkerExecution(ctx, c, sid)
	}
	var options wire.PresentationSnapshot
	if err := c.json(ctx, "GET", "/sessions/"+idPath(sid)+"/presentation", nil, &options, "", ""); err != nil {
		return api.WorkExecutionSettings{}, "", err
	}
	incomplete := errors.New("Caelis native Worker execution readback is incomplete")
	if options.Models == nil || options.ConfigOptions == nil {
		return api.WorkExecutionSettings{}, "", incomplete
	}
	var actual api.WorkExecutionSettings
	seen := map[string]bool{}
	for _, option := range *options.ConfigOptions {
		key := value(option.Category)
		if option.Id == "service_tier" {
			key = option.Id
		}
		switch key {
		case "model", "thought_level", "service_tier":
			selected, ok := option.CurrentValue.(string)
			if !ok || selected == "" || option.Type != "select" || seen[key] {
				return api.WorkExecutionSettings{}, "", incomplete
			}
			seen[key] = true
			switch key {
			case "model":
				actual.Model = selected
			case "thought_level":
				actual.Effort = selected
			case "service_tier":
				switch selected {
				case "fast":
					actual.ServiceTier = "priority"
				case "default":
				default:
					return api.WorkExecutionSettings{}, "", incomplete
				}
			}
		}
	}
	if actual.Model == "" || actual.Model != options.Models.CurrentModelId {
		return api.WorkExecutionSettings{}, "", incomplete
	}
	if actual.Effort == "" && value(requested.ReasoningEffort) == "none" {
		// When the presentation has no reasoning control, the native
		// session status can still report its effective effort.
		var status wire.StatusSnapshot
		if err := c.json(ctx, "GET", "/sessions/"+idPath(sid)+"/status", nil, &status, "", ""); err != nil {
			return api.WorkExecutionSettings{}, "", err
		}
		if value(status.Session.Id) == sid {
			actual.Effort = value(status.ModelStatus.ReasoningEffort)
		}
	}
	actual.Profile = api.WorkerProfileID("caelis", actual.Model)
	return actual, workerPresentationModelName(options.Models, actual.Model), nil
}

// The provider catalog and presentation can be empty on an ACP-only Host.
func readNativeACPWorkerExecution(ctx context.Context, c *client, sid string) (api.WorkExecutionSettings, string, error) {
	var state wire.SessionState
	path := "/sessions/" + idPath(sid)
	if err := c.json(ctx, "GET", path+"/state", nil, &state, "", ""); err != nil {
		return api.WorkExecutionSettings{}, "", err
	}
	if state.SessionId != sid {
		return api.WorkExecutionSettings{}, "", errors.New("Caelis native Worker session state did not match")
	}
	placement := state.Controller.Placement
	if state.Controller.Kind != wire.ControllerKindAcp || placement == nil || placement.Kind != wire.PlacementKindAgent {
		return api.WorkExecutionSettings{}, "", nil // The current session did not select an ACP agent.
	}
	actual := api.WorkExecutionSettings{Model: value(placement.ProfileId), Effort: value(placement.ReasoningEffort)}
	tierFound := false
	for option, raw := range placement.SessionConfigValues {
		// Core classifies the ACP option by its normalized ID, and stores
		// the actual wire choice under the Agent's original option ID.
		if strings.NewReplacer("_", "", "-", "", " ", "").Replace(strings.ToLower(strings.TrimSpace(option))) != "servicetier" {
			continue
		}
		tier, ok := raw.(string)
		if !ok || tierFound {
			return api.WorkExecutionSettings{}, "", errors.New("Caelis native Worker speed readback is incomplete")
		}
		tierFound = true
		switch tier {
		case "fast", "priority":
			actual.ServiceTier = "priority"
		case "default", "standard":
		default:
			return api.WorkExecutionSettings{}, "", errors.New("Caelis native Worker speed is unsupported")
		}
	}
	return actual, value(placement.Model), nil
}

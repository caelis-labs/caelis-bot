package caelis

import (
	"context"
	"errors"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

// Ordinary native Sessions expose execution choices through presentation.
// Their configuration resource owns plugin selection.
func readNativeWorkerExecution(ctx context.Context, c *client, sid, requestedEffort string, catalog *api.ModelOption) (api.WorkExecutionSettings, error) {
	var options wire.PresentationSnapshot
	if err := c.json(ctx, "GET", "/sessions/"+idPath(sid)+"/presentation", nil, &options, "", ""); err != nil {
		return api.WorkExecutionSettings{}, err
	}
	incomplete := errors.New("Caelis native Worker execution readback is incomplete")
	if options.Models == nil || options.ConfigOptions == nil {
		return api.WorkExecutionSettings{}, incomplete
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
				return api.WorkExecutionSettings{}, incomplete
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
					return api.WorkExecutionSettings{}, incomplete
				}
			}
		}
	}
	if actual.Model == "" || actual.Model != options.Models.CurrentModelId {
		return api.WorkExecutionSettings{}, incomplete
	}
	// Core can omit the thought-level selector for a model with no reasoning
	// controls. Confirm the fixed value on the exact model before accepting it.
	if actual.Effort == "" && requestedEffort == "none" {
		var models []api.ModelOption
		if catalog != nil {
			models = []api.ModelOption{*catalog}
		} else {
			// Older prepared Workers have no frozen catalog entry.
			rows, err := rawCatalog(ctx, c, "model")
			if err != nil {
				return api.WorkExecutionSettings{}, err
			}
			models = modelOptions(rows)
		}
		for _, model := range models {
			if model.Model == actual.Model && model.DefaultEffort == requestedEffort &&
				len(model.Efforts) == 1 && model.Efforts[0] == requestedEffort {
				actual.Effort = requestedEffort
				break
			}
		}
	}
	actual.Profile = api.WorkerProfileID("caelis", actual.Model)
	return actual, nil
}

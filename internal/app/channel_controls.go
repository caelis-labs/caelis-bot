package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

func (a *Application) channelControls() textchannel.ResidentControls {
	return textchannel.ResidentControls{
		Current: a.channelSelection,
		Models:  a.channelModels,
		Apply: func(ctx context.Context, original textchannel.ResidentSelection, v api.WorkExecutionSettings) error {
			return a.setup.applySelectedModel(ctx, &original, original.Runtime, v)
		},
		Running: func() int {
			a.mu.Lock()
			manager := a.tasks
			a.mu.Unlock()
			if manager == nil {
				return 0
			}
			return manager.RunningCount()
		},
		Windows: func(ctx context.Context) []api.SubscriptionWindow {
			engine := a.currentEngine()
			if source, ok := engine.(interface {
				SubscriptionWindows(context.Context) []api.SubscriptionWindow
			}); ok {
				if windows := source.SubscriptionWindows(ctx); engine == a.currentEngine() {
					return windows
				}
			}
			return nil
		},
	}
}

func (a *Application) channelSelection(ctx context.Context) (textchannel.ResidentSelection, error) {
	revision := a.conversationSelections.committed.Load()
	engine := a.currentEngine()
	runtime := a.Backend.RuntimeSettings().Runtime
	if source, ok := engine.(interface {
		ConversationExecution(context.Context) (api.WorkExecutionSettings, error)
	}); ok {
		v, err := source.ConversationExecution(ctx)
		if err == nil && v.Model != "" && engine == a.currentEngine() && revision == a.conversationSelections.committed.Load() {
			return textchannel.ResidentSelection{Runtime: runtime, Revision: revision, Execution: v}, nil
		}
	}
	return textchannel.ResidentSelection{}, errors.New("resident model unavailable")
}

func (a *Application) channelModels(ctx context.Context, id string) ([]api.ModelOption, error) {
	p, err := a.setup.Profile(id)
	if err != nil {
		return nil, err
	}
	state, err := a.setup.modelCatalog(ctx, p, catalogRead)
	if err != nil || state.State != "ready" {
		return nil, errors.New("resident catalog unavailable")
	}
	models, _ := setupModelOptions(state.Models)
	if id == "caelis" && !state.ResidentACP {
		models = slices.DeleteFunc(models, func(m api.ModelOption) bool { return strings.HasPrefix(m.Model, "acp:") })
	}
	return models, nil
}

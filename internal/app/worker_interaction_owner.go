package app

import (
	"context"
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
)

// Delivery follows the same binding as completion reports. If a retained
// resident is absent, the original pending card survives until reconnect.
func (a *Application) interactionResident(task string) *bot.Runtime {
	a.mu.Lock()
	manager, single := a.tasks, a.companion
	a.mu.Unlock()
	var provider string
	if manager != nil {
		provider = manager.InteractionProvider(task)
	}
	a.residentMu.RLock()
	defer a.residentMu.RUnlock()
	if len(a.residents) == 0 {
		return single
	}
	if manager != nil {
		if entry := a.residents[provider]; entry != nil {
			return entry.bot
		}
	}
	return nil
}

// A tool invocation belongs to the resident whose bridge registered it.
// The model cannot select a provider or redirect an original request.
type residentInteractions struct {
	*Application
	resident *bot.Runtime
}

func (p residentInteractions) owns(task string) bool {
	return p.interactionResident(task) == p.resident
}

func (p residentInteractions) WorkerApprovals() []api.Approval {
	return slices.DeleteFunc(p.Application.WorkerApprovals(), func(a api.Approval) bool { return !p.owns(a.TaskID) })
}

func (p residentInteractions) WorkerQuestions() []api.WorkerQuestion {
	return slices.DeleteFunc(p.Application.WorkerQuestions(), func(q api.WorkerQuestion) bool { return !p.owns(q.TaskID) })
}

func (p residentInteractions) DecideWorkerApproval(ctx context.Context, d api.Decision) (api.Approval, error) {
	return p.decideWorkerApproval(ctx, d, p.owns)
}

func (p residentInteractions) PresentWorkerApproval(ctx context.Context, id string) (api.Receipt, error) {
	return p.presentWorkerApproval(ctx, id, p.owns)
}

func (p residentInteractions) AnswerWorkerQuestion(ctx context.Context, id, value, request string) (api.Receipt, error) {
	return p.answerBoundQuestion(ctx, id, value, request, p.owns)
}

func (p residentInteractions) PresentWorkerQuestion(ctx context.Context, id string, presentation *api.QuestionPresentation) (api.Receipt, error) {
	return p.presentWorkerQuestion(ctx, id, presentation, p.owns)
}

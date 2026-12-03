package backend

import (
	"context"
	"errors"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
	"slices"
)

func (s *Service) ConfigureWorkerTaskView(v api.WorkerTaskViewer) { s.workerView = v }
func (s *Service) ConfigureWorkerQuestions(read func(string) []api.QuestionCard) {
	s.workerQuestions = read
}

func (s *Service) WorkerTasks() []api.Task {
	if s.workerView == nil {
		return []api.Task{}
	}
	tasks := slices.Clone(s.workerView.ListTasks())
	if s.machines != nil {
		names := map[string]string{}
		for _, machine := range s.machines.Machines() {
			names[machine.ID] = machine.Name
		}
		for i := range tasks {
			if name := names[tasks[i].Machine]; name != "" {
				tasks[i].MachineName = name
			}
		}
	}
	return tasks
}
func (s *Service) WorkerTaskConversation(ctx context.Context, id string) (api.TaskConversation, error) {
	if s.workerView == nil {
		return api.TaskConversation{}, errors.New("worker_view_unavailable")
	}
	return s.workerView.ReadTaskConversation(workerread.WithHistory(ctx), id)
}
func (s *Service) WorkerTaskObservation(ctx context.Context, id string) (api.WorkerTaskObservation, error) {
	if s.workerView == nil {
		return api.WorkerTaskObservation{}, errors.New("worker_view_unavailable")
	}
	v, err := s.workerView.ObserveTask(ctx, id)
	if v.Items == nil {
		v.Items = []api.Item{}
	}
	out := api.WorkerTaskObservation{Task: v.State.Task, Items: v.Items, Revision: v.Revision}
	if v.State.Runtime != "" {
		out.Task.Runtime = v.State.Runtime
	} else if out.Task.Runtime == "" {
		out.Task.Runtime = v.Owner.Runtime
	}
	if controls, ok := s.workerView.(workerWorkbenchControls); ok {
		out.PendingFollowup = controls.WorkerPendingFollowup(id)
	}
	if err != nil {
		return out, err
	}
	if s.workerQuestions != nil {
		out.Questions = s.workerQuestions(id)
	}
	// Remote approval IDs have already been scoped by the machine route.
	out.Approvals = v.Approvals
	out.Items = s.workerInteractionItems(ctx, id, out.Items, out.Approvals, out.Questions)
	if v.State.Activity == "active" {
		out.ActiveTurnKey = v.State.TurnKey
	}
	out.CanContinue = out.PendingFollowup == "" && v.Owner.Observe && v.State.Activity == "idle" && !v.State.StopPending &&
		!hasPendingWorkerQuestion(out.Questions) && !slices.ContainsFunc(out.Approvals, func(a api.Approval) bool { return a.Status == "pending" })
	if v.Owner.Reconcile {
		out.StopToken = api.WorkerStopToken(v.State)
	}
	return out, nil
}

type workerWorkbenchControls interface {
	WorkerPendingFollowup(string) string
	SendTask(context.Context, api.TaskMessage) (api.Task, error)
	StopTaskAt(context.Context, string, string) (api.Task, error)
	ReconcileTaskRequest(context.Context, string, string) (api.WorkOperation, error)
}

// ContinueWorkerTask routes an explicit human action through the existing
// Manager and native receipt. The same request is never replayed by the UI.
func (s *Service) ContinueWorkerTask(ctx context.Context, id, request, text string) api.Receipt {
	v, ok := s.workerView.(workerWorkbenchControls)
	if !ok || s.workerQuestions != nil && hasPendingWorkerQuestion(s.workerQuestions(id)) {
		return api.Receipt{ID: request, Outcome: "rejected"}
	}
	defer s.beginUserActivity()()
	in := api.TaskMessage{ID: id, RequestID: request, Prompt: text}
	task, err := v.SendTask(api.WithWorkerUserMessage(ctx, in), in)
	return api.Receipt{ID: request, Outcome: workbenchOutcome(task, err)}
}

func (s *Service) StopWorkerTask(ctx context.Context, id, token string) string {
	v, ok := s.workerView.(workerWorkbenchControls)
	if !ok {
		return "rejected"
	}
	defer s.beginUserActivity()()
	task, err := v.StopTaskAt(ctx, id, token)
	outcome := workbenchOutcome(task, err)
	if err == nil && outcome == "unknown" {
		return "requested"
	}
	return outcome
}

func (s *Service) WorkerTaskReceipt(ctx context.Context, id, request string) api.Receipt {
	v, ok := s.workerView.(workerWorkbenchControls)
	if !ok {
		return api.Receipt{ID: request, Outcome: "unknown"}
	}
	op, err := v.ReconcileTaskRequest(ctx, id, request)
	if err != nil {
		return api.Receipt{ID: request, Outcome: "unknown"}
	}
	return api.Receipt{ID: request, Outcome: op.Outcome}
}

func hasPendingWorkerQuestion(cards []api.QuestionCard) bool {
	return slices.ContainsFunc(cards, func(card api.QuestionCard) bool {
		return card.State == "" || card.State == "dispatching" || card.State == "unknown"
	})
}

func workbenchOutcome(task api.Task, err error) string {
	var rejected *api.WorkMessageRejection
	switch {
	case task.Outcome == "rejected" || task.Outcome == "conflicted" || errors.As(err, &rejected):
		return "rejected"
	case task.Outcome == "accepted" && err == nil:
		return "accepted"
	default:
		return "unknown"
	}
}

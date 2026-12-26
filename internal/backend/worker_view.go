package backend

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

func (s *Service) ConfigureWorkerTaskView(v api.WorkerTaskViewer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.workerView = v
}

// Capture the view without holding mu across callbacks to the task owner.
func (s *Service) workerTaskView() api.WorkerTaskViewer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.workerView
}

func (s *Service) ConfigureWorkerQuestions(read func(string) []api.QuestionCard, pending func() map[string]bool) {
	s.workerQuestions = read
	s.workerPendingInputs = pending
}

func (s *Service) ConfigureWorkerTaskApprovals(read func() []api.Approval) {
	s.workerTaskApprovals = read
}

func (s *Service) WorkerTasks() []api.Task {
	view := s.workerTaskView()
	if view == nil {
		return []api.Task{}
	}
	tasks := slices.Clone(view.ListTasks())
	names := map[string]string{}
	if s.machines != nil {
		for _, machine := range s.machines.Machines() {
			names[machine.ID] = machine.Name
		}
	}
	var pending map[string]bool
	if s.workerPendingInputs != nil {
		pending = s.workerPendingInputs()
	}
	blocked := map[string]bool{}
	if len(tasks) > 0 && s.workerTaskApprovals != nil {
		for _, approval := range s.workerTaskApprovals() {
			if approval.TaskID != "" && blocksWorkerSteer(approval) {
				blocked[approval.TaskID] = true
			}
		}
	}
	for i := range tasks {
		task := &tasks[i]
		task.Result = "" // The original text is read through the history page, not the watchlist.
		if name := names[task.Machine]; name != "" {
			task.MachineName = name
		}
		// An async question can outlive its native turn. A native approval can
		// block a Worker whose adapter still reports that turn as running.
		running := task.Status == "running" || task.Status == "working"
		task.AwaitingInput = task.AwaitingInput || blocked[task.ID] || !running && pending[task.ID]
	}
	return tasks
}
func (s *Service) WorkerTaskConversation(ctx context.Context, id string) (api.TaskConversation, error) {
	view := s.workerTaskView()
	if view == nil {
		return api.TaskConversation{}, errors.New("worker_view_unavailable")
	}
	conversation, err := view.ReadTaskConversation(workerread.WithHistory(ctx), id)
	if err == nil {
		s.presentWorkerConversation(ctx, view, id, &conversation)
	}
	return conversation, err
}

// WorkerTaskHistory reads a window from the original transcript without
// changing the model-facing result contract or acknowledging native read state.
func (s *Service) WorkerTaskHistory(ctx context.Context, id, before string) (api.TaskConversation, error) {
	view := s.workerTaskView()
	if view == nil || len(before) > 4096 {
		return api.TaskConversation{}, errors.New("worker_view_unavailable")
	}
	conversation, err := view.ReadTaskConversation(workerread.WithPage(ctx, before), id)
	if err == nil {
		s.presentWorkerConversation(ctx, view, id, &conversation)
	}
	return conversation, err
}

// ConfigureWorkerReads is wired only to the native desktop.
func ConfigureWorkerReads(s *Service, register func(api.Task, api.Item) *api.WorkerReadFile) {
	s.registerRead = register
}

func (s *Service) presentReads(ctx context.Context, view api.WorkerTaskViewer, id string, items []api.Item) {
	var task api.Task
	for i, item := range items {
		if item.WorkerTool == nil {
			continue
		}
		if item.WorkerReadLocation == "" && item.WorkerTool.ReadFile == nil {
			continue
		}
		// Never accept a reference supplied by a peer, or infer a location from
		// a title, a basename, a shell action or generated prose.
		tool := *item.WorkerTool
		tool.ReadFile = nil
		items[i].WorkerTool = &tool
		if s.registerRead == nil || api.SetupAccess(ctx) != "native" || item.WorkerReadLocation == "" ||
			tool.Kind != "read" || item.Status != "completed" || item.ID == "" || item.TurnKey == "" {
			continue
		}
		if task.ID == "" {
			task.ID = id
			if owner, ok := view.(interface{ LocalWorkerWorkspace(string) string }); ok {
				task.Workspace = owner.LocalWorkerWorkspace(id)
			}
		}
		if task.Workspace != "" {
			tool.ReadFile = s.registerRead(task, item)
		}
	}
}

func (s *Service) presentWorkerConversation(ctx context.Context, view api.WorkerTaskViewer, id string, conversation *api.TaskConversation) {
	if conversation == nil || conversation.History == nil || len(conversation.History.Items) == 0 {
		return
	}
	items := slices.Clone(conversation.History.Items)
	for i := range items {
		items[i] = presentInlineChatLinks(items[i])
	}
	s.presentReads(ctx, view, id, items)
	conversation.History.Items = items
}

func (s *Service) WorkerTaskObservation(ctx context.Context, id string) (api.WorkerTaskObservation, error) {
	view := s.workerTaskView()
	if view == nil {
		return api.WorkerTaskObservation{}, errors.New("worker_view_unavailable")
	}
	v, err := view.ObserveTask(ctx, id)
	if v.Items == nil {
		v.Items = []api.Item{}
	}
	out := api.WorkerTaskObservation{Task: v.State.Task, Items: v.Items, Revision: v.Revision}
	if v.State.Runtime != "" {
		out.Task.Runtime = v.State.Runtime
	} else if out.Task.Runtime == "" {
		out.Task.Runtime = v.Owner.Runtime
	}
	controls, _ := view.(workerWorkbenchControls)
	if controls != nil {
		out.PendingFollowup = controls.WorkerPendingFollowup(id)
	}
	if receipts, ok := view.(interface{ WorkerFollowupReceipt(string) *api.Receipt }); ok {
		out.FollowupReceipt = receipts.WorkerFollowupReceipt(id)
	}
	if err != nil {
		return out, err
	}
	if out.FollowupReceipt == nil && out.PendingFollowup != "" {
		for _, receipt := range v.State.InputReceiptList() {
			if receipt.TaskID == id && receipt.RequestID == out.PendingFollowup && receipt.Kind == "send" && (receipt.Outcome == "unknown" || receipt.Outcome == "sent") {
				out.FollowupReceipt = &api.Receipt{ID: receipt.RequestID, Outcome: receipt.Outcome, Pending: receipt.Outcome == "unknown" && receipt.Pending}
				break
			}
		}
	}
	if out.FollowupReceipt == nil && out.PendingFollowup != "" {
		out.FollowupReceipt = new(workerTaskReceipt(ctx, controls, id, out.PendingFollowup, true))
	}
	if s.workerQuestions != nil {
		out.Questions = s.workerQuestions(id)
	}
	// Native details and choices stay with the resident Bot. Only a current
	// task-bound website can be opened through the user's original ID.
	for _, card := range v.Approvals {
		challenge := card.URL != "" && card.ID != "" && card.Owner == "task" && card.TaskID == id &&
			card.Status == "pending" && !card.HistoryOnly && (card.Available == nil || *card.Available)
		out.Approvals = append(out.Approvals, api.WorkerApprovalStatus{ID: card.ID, Status: card.Status, URLChallenge: challenge})
	}
	out.Items = slices.Clone(s.workerInteractionItems(ctx, id, out.Items, v.Approvals, out.Questions))
	for i := range out.Items {
		out.Items[i] = presentInlineChatLinks(out.Items[i])
	}
	s.presentReads(ctx, view, id, out.Items)
	if v.State.Activity == "active" {
		out.ActiveTurnKey = v.State.TurnKey
	}
	idle := v.State.Activity == "idle" &&
		!slices.ContainsFunc(v.Approvals, func(a api.Approval) bool { return a.Status == "pending" && !a.HistoryOnly })
	// Session-scoped input can remain available while the old foreground
	// stops. The adapter owns ordering against the cancellation write.
	sessionInput := out.Task.CanPromptWhileActive && v.State.SteerToken == ""
	ready := v.Owner.Observe && !hasPendingWorkerQuestion(out.Questions)
	if ready && v.Owner.Reconcile && (out.PendingFollowup == "" || out.Task.CanPromptWhileActive) && v.State.Task.StatusCurrent &&
		!slices.ContainsFunc(v.Approvals, blocksWorkerSteer) {
		out.SteerToken = v.State.CurrentSteerToken()
	}
	out.CanContinue = ready && (sessionInput || !v.State.StopPending && out.PendingFollowup == "" && idle || out.SteerToken != "")
	if v.Owner.Reconcile {
		out.StopToken = api.WorkerStopToken(v.State)
	}
	return out, nil
}

// WorkerTaskUpdates is stateless. Each checkpoint describes only the caller's
// previous bounded display rows and never selects another owner or a mutation.
func (s *Service) WorkerTaskUpdates(ctx context.Context, id string, known map[string]string) (api.WorkerTaskChanges, error) {
	if len(known) > 512 {
		return api.WorkerTaskChanges{}, errors.New("worker_observation_checkpoint_invalid")
	}
	observation, err := s.WorkerTaskObservation(ctx, id)
	if err != nil {
		return api.WorkerTaskChanges{}, err
	}
	rows := make([]api.WorkerTaskRow, 0, len(observation.Items))
	changed := []api.Item{}
	for _, item := range observation.Items {
		revision := api.WorkFingerprint(item)
		rows = append(rows, api.WorkerTaskRow{ID: item.ID, Revision: revision})
		if known[item.ID] != revision {
			changed = append(changed, item)
		}
	}
	observation.Task.Result = "" // The legacy aggregate can contain the whole transcript.
	observation.Items = changed
	return api.WorkerTaskChanges{Observation: observation, Rows: rows}, nil
}

type workerWorkbenchControls interface {
	WorkerPendingFollowup(string) string
	SendTask(context.Context, api.TaskMessage) (api.Task, error)
	StopTaskAt(context.Context, string, string) (api.Task, error)
	ReconcileTaskRequest(context.Context, string, string) (api.WorkOperation, error)
}

func ConfigureWorkerDrafts(s *Service, resolve func(string, []string) ([]api.InputFile, error)) {
	s.workerDrafts = resolve
}

// SendWorkerAttachments accepts only opaque selections from this task. Keep
// the original steer target and the same human-input receipt path.
func (s *Service) SendWorkerAttachments(ctx context.Context, id, request, text, token string, ids []string) api.Receipt {
	refused := api.Receipt{ID: request, Outcome: "rejected", Rejection: "worker_attachments_unavailable"}
	if s.workerDrafts == nil || id == "" || len(ids) == 0 || len(ids) > 8 {
		return refused
	}
	files, err := s.workerDrafts(id, ids)
	if err != nil || len(files) != len(ids) {
		return refused
	}
	// The Task Manager and native adapters require a nonempty prompt.
	if text == "" {
		text = "[Attachments]"
	}
	return s.sendWorkerInput(ctx, api.TaskMessage{ID: id, RequestID: request, Prompt: text, SteerToken: token, Files: files})
}

// ContinueWorkerTask routes an explicit human action through the existing
// Manager and native receipt. The same request is never replayed by the UI.
func (s *Service) ContinueWorkerTask(ctx context.Context, id, request, text string) api.Receipt {
	return s.sendWorkerInput(ctx, api.TaskMessage{ID: id, RequestID: request, Prompt: text})
}

// SteerWorkerTask requires the target the user observed before submitting.
// A missing target cannot fall back to the ordinary continuation operation.
func (s *Service) SteerWorkerTask(ctx context.Context, id, request, text, token string) api.Receipt {
	if token == "" {
		return api.Receipt{ID: request, Outcome: "rejected", Rejection: "worker_turn_changed"}
	}
	return s.sendWorkerInput(ctx, api.TaskMessage{ID: id, RequestID: request, Prompt: text, SteerToken: token})
}

func (s *Service) sendWorkerInput(ctx context.Context, in api.TaskMessage) api.Receipt {
	id, request := in.ID, in.RequestID
	v, ok := s.workerTaskView().(workerWorkbenchControls)
	if !ok || s.workerQuestions != nil && hasPendingWorkerQuestion(s.workerQuestions(id)) {
		return api.Receipt{ID: request, Outcome: "rejected"}
	}
	if in.SteerToken != "" && s.workerTaskApprovals != nil && slices.ContainsFunc(s.workerTaskApprovals(), func(a api.Approval) bool {
		return a.TaskID == id && blocksWorkerSteer(a)
	}) {
		return api.Receipt{ID: request, Outcome: "rejected", Rejection: "worker_turn_changed"}
	}
	defer s.beginInteraction()()
	task, err := v.SendTask(api.WithWorkerUserMessage(ctx, in), in)
	outcome := workbenchOutcome(task, err)
	if outcome == "sent" {
		return api.Receipt{ID: request, Outcome: "sent"}
	}
	if outcome == "unknown" && task.InputPending {
		return api.Receipt{ID: request, Outcome: outcome, Pending: true}
	}
	if outcome == "unknown" && ctx.Err() == nil {
		return workerTaskReceipt(ctx, v, id, request, true)
	}
	receipt := api.Receipt{ID: request, Outcome: outcome}
	var rejection *api.WorkMessageRejection
	if outcome == "rejected" {
		receipt.Rejection = task.InputRejection
		if errors.As(err, &rejection) && rejection.Code != "" {
			receipt.Rejection = rejection.Code
		}
	}
	return receipt
}

func (s *Service) StopWorkerTask(ctx context.Context, id, token string) string {
	v, ok := s.workerTaskView().(workerWorkbenchControls)
	if !ok {
		return "rejected"
	}
	defer s.beginInteraction()()
	task, err := v.StopTaskAt(ctx, id, token)
	outcome := workbenchOutcome(task, err)
	if err == nil && outcome == "unknown" {
		return "requested"
	}
	return outcome
}

func (s *Service) WorkerTaskReceipt(ctx context.Context, id, request string) api.Receipt {
	v, _ := s.workerTaskView().(workerWorkbenchControls)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Timeline checks can target the original start as well as a send.
	return workerTaskReceipt(ctx, v, id, request, false)
}

func workerTaskReceipt(ctx context.Context, v workerWorkbenchControls, id, request string, followupOnly bool) api.Receipt {
	unconfirmed := api.Receipt{ID: request, Outcome: "unknown", CheckIssue: "unavailable"}
	if v == nil || id == "" || request == "" {
		return unconfirmed
	}
	op, err := v.ReconcileTaskRequest(ctx, id, request)
	if err != nil {
		if !errors.Is(err, api.ErrWorkOperationIdentity) && !errors.Is(err, api.ErrWorkOperationUnsupported) {
			unconfirmed.CheckIssue = "failed"
		}
		return unconfirmed
	}
	if op.TaskID != id || op.RequestID != request || op.Kind != "send" && (followupOnly || op.Kind != "start") {
		return unconfirmed
	}
	switch op.Outcome {
	case "accepted", "sent", "rejected", "conflicted", "unknown":
	default:
		return unconfirmed
	}
	return api.Receipt{ID: request, Outcome: op.Outcome, Pending: op.Outcome == "unknown" && op.Pending, Rejection: op.Rejection}
}

func blocksWorkerSteer(a api.Approval) bool {
	return !a.HistoryOnly && (a.Status == "pending" || a.Status == "sending")
}

func hasPendingWorkerQuestion(cards []api.QuestionCard) bool {
	now := time.Now().Unix()
	return slices.ContainsFunc(cards, func(card api.QuestionCard) bool { return card.InInteractionQueue(now) })
}

func workbenchOutcome(task api.Task, err error) string {
	var rejected *api.WorkMessageRejection
	switch {
	case task.Outcome == "rejected" || task.Outcome == "conflicted" || errors.As(err, &rejected):
		return "rejected"
	case (task.Outcome == "accepted" || task.Outcome == "sent") && err == nil:
		return task.Outcome
	default:
		return "unknown"
	}
}

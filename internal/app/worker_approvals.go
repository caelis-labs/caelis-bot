package app

import (
	"context"
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// WorkerApprovals is the Bot-facing view of the original Runtime requests.
// Keep the Runtime projection intact. The Bot needs the same operation details
// and native choices that the Runtime used to request approval.
func (a *Application) WorkerApprovals() []api.Approval {
	out := []api.Approval{}
	for _, native := range uniqueWorkerApprovals(a.allApprovalSnapshot().Approvals) {
		if native.Status == "pending" && !canNotifyWorkerApproval(native) {
			continue
		}
		v := native
		v.NativeID = ""
		v.Sections = slices.Clone(native.Sections)
		v.Choices = slices.Clone(native.Choices)
		v.Questions = slices.Clone(native.Questions)
		for i := range v.Questions {
			v.Questions[i].Options = slices.Clone(native.Questions[i].Options)
		}
		out = append(out, v)
	}
	return out
}

func (a *Application) DecideWorkerApproval(ctx context.Context, d api.Decision) (api.Approval, error) {
	return a.decideWorkerApproval(ctx, d, nil)
}

func (a *Application) decideWorkerApproval(ctx context.Context, d api.Decision, owns func(string) bool) (api.Approval, error) {
	var current *api.Approval
	for _, native := range uniqueWorkerApprovals(a.allApprovalSnapshot().Approvals) {
		if native.ID == d.ID {
			copy := native
			current = &copy
			break
		}
	}
	if current == nil || owns != nil && !owns(current.TaskID) {
		return api.Approval{}, api.DecisionValidationError{Message: "original Worker approval is unavailable"}
	}
	if current.HistoryOnly || current.Status != "pending" {
		for _, v := range a.WorkerApprovals() {
			if v.ID == d.ID && v.TaskID == current.TaskID {
				return v, nil
			}
		}
		return api.Approval{}, api.DecisionValidationError{Message: "original Worker approval is unavailable"}
	}
	if !canNotifyWorkerApproval(*current) {
		return api.Approval{}, api.DecisionValidationError{Message: "original Worker approval is unavailable"}
	}
	offered := false
	for _, c := range current.Choices {
		if c.ID == d.Choice {
			offered = true
			break
		}
	}
	if !offered {
		return api.Approval{}, api.DecisionValidationError{Message: "choice is not offered by the original request"}
	}
	err := a.Backend.DecideWorkerApproval(ctx, d)
	for _, v := range a.WorkerApprovals() {
		if v.ID == d.ID && v.TaskID == current.TaskID {
			return v, err
		}
	}
	if err == nil {
		// The native request may disappear between the committed write and the
		// next snapshot. Only the write receipt is known at this point.
		return api.Approval{ID: d.ID, Owner: "task", Status: "sent"}, nil
	}
	return api.Approval{ID: d.ID, Owner: "task", Status: "unknown"}, err
}

func (a *Application) PresentWorkerApproval(ctx context.Context, id string) (api.Receipt, error) {
	return api.Receipt{ID: id, Outcome: "rejected", Message: "Worker approvals are handled by the Bot"}, nil
}

func (a *Application) presentWorkerApproval(ctx context.Context, id string, owns func(string) bool) (api.Receipt, error) {
	return api.Receipt{ID: id, Outcome: "rejected", Message: "Worker approvals are handled by the Bot"}, nil
}

func (a *Application) channelSnapshot() api.Snapshot {
	return withoutWorkerApprovals(a.approvalsForNotifications(a.Backend.Snapshot()))
}

// Worker approvals belong to the Bot interaction port. They are never part of
// the user-facing conversation snapshot or notification stream.
func withoutWorkerApprovals(snapshot api.Snapshot) api.Snapshot {
	snapshot.Approvals = slices.DeleteFunc(slices.Clone(snapshot.Approvals), func(card api.Approval) bool {
		return card.Owner == "task"
	})
	return snapshot
}

// Phone and OS notifications suppress requests already delivered to the Bot.
// The desktop inbox keeps the original card available while it is pending.
func (a *Application) approvalsForNotifications(snapshot api.Snapshot) api.Snapshot {
	snapshot.Approvals = slices.DeleteFunc(slices.Clone(snapshot.Approvals), a.suppressApprovalNotification)
	return snapshot
}

func (a *Application) suppressApprovalNotification(card api.Approval) bool {
	if card.Owner != "task" {
		return false
	}
	resident := a.interactionResident(card.TaskID)
	return resident != nil && resident.AcceptedSystemMessage(workerInteractionMessage("approval", approvalEvent(card))) &&
		!a.textControl.PresentedApproval(card)
}

// A host report wakes the resident Bot once per original pending Worker
// request. A dispatching/unknown receipt is never replayed after a crash.
func (a *Application) observeWorkerApprovalNotice(ctx context.Context, snapshot api.Snapshot) {
	for _, approval := range uniqueWorkerApprovals(snapshot.Approvals) {
		if !canNotifyWorkerApproval(approval) {
			continue
		}
		a.deliverWorkerInteraction(ctx, "approval", approvalEvent(approval), func() bool {
			return slices.ContainsFunc(uniqueWorkerApprovals(a.allApprovalSnapshot().Approvals), func(current api.Approval) bool {
				return current.ID == approval.ID && current.TaskID == approval.TaskID &&
					canNotifyWorkerApproval(current) && approvalEvent(current) == approvalEvent(approval)
			})
		})
	}
}

// Bind the original Runtime projection to the Bot wakeup. The Bot reads the
// current approval through interactions before deciding, so the event carries
// only identity and a digest of the complete original projection.
func approvalEvent(a api.Approval) api.InteractionEvent {
	digest := api.WorkFingerprint(struct {
		Owner, NativeID, Action, Target, Details, URL string
		Command                                       *api.ApprovalCommand
		Choices                                       []api.Choice
		Questions                                     []api.Question
		Sections                                      []api.ApprovalSection
		Description                                   string
	}{a.Owner, a.NativeID, a.Action, a.Target, a.Details, a.URL, a.Command, a.Choices, a.Questions, a.Sections, a.Description})
	return api.InteractionEvent{Handle: a.ID, NativeID: a.ID, Task: a.TaskID, Turn: a.TurnKey, RequestDigest: digest}
}

// A handle has to identify one native card across active, retained and
// remote owners. An ambiguous match cannot authorize any bridge operation.
func uniqueWorkerApprovals(cards []api.Approval) []api.Approval {
	seen := make(map[string]string, len(cards))
	ambiguous := make(map[string]bool)
	var unique []api.Approval
	for _, card := range cards {
		if card.Owner != "task" || card.ID == "" {
			continue
		}
		digest := approvalEvent(card).RequestDigest
		if previous, ok := seen[card.ID]; ok {
			if previous != digest {
				ambiguous[card.ID] = true
			}
			continue
		}
		seen[card.ID] = digest
		unique = append(unique, card)
	}
	return slices.DeleteFunc(unique, func(card api.Approval) bool { return ambiguous[card.ID] })
}

func canNotifyWorkerApproval(approval api.Approval) bool {
	return approval.ID != "" && approval.Status == "pending" && !approval.HistoryOnly &&
		(approval.Available == nil || *approval.Available) && approval.Owner == "task"
}

func (a *Application) deliverWorkerInteraction(ctx context.Context, kind string, event api.InteractionEvent, pending func() bool) {
	resident := a.interactionResident(event.Task)
	if resident == nil {
		return
	}
	_, err := resident.SubmitSystemWhen(ctx, workerInteractionMessage(kind, event), func() bool {
		return a.interactionResident(event.Task) == resident && pending()
	})
	if err != nil && a.host.ReportError != nil {
		a.host.ReportError(err)
	}
}

func workerInteractionMessage(kind string, event api.InteractionEvent) api.SystemMessage {
	source := api.SystemWorkerApproval
	if kind == "question" {
		source = api.SystemWorkerQuestion
	}
	return api.SystemMessage{ID: api.WorkerInteractionMessageID(kind, event.NativeID), Source: source, Interaction: &event}
}

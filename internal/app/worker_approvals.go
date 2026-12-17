package app

import (
	"context"
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// WorkerApprovals gives the resident Bot the exact offered choices for
// coordinatable Worker requests. Requests with opaque or marked-secret data
// stay on the user's native card instead.
func (a *Application) WorkerApprovals() []api.Approval {
	out := []api.Approval{}
	for _, native := range a.allApprovalSnapshot().Approvals {
		if native.ID == "" || !native.GuardianEligible() ||
			native.Status == "pending" && native.Available != nil && !*native.Available {
			continue
		}
		v := native
		v.Details, v.URL = "", ""
		if native.Command != nil {
			v.Action = "execute"
			command := *native.Command
			if command.WaitMsBeforeAsync != nil {
				wait := *command.WaitMsBeforeAsync
				command.WaitMsBeforeAsync = &wait
			}
			v.Command = &command
		}
		v.Sections = append([]api.ApprovalSection(nil), native.Sections...)
		v.Choices = append([]api.Choice(nil), native.Choices...)
		for i := range v.Choices {
			v.Choices[i].Details = ""
		}
		v.Questions = append([]api.Question(nil), native.Questions...)
		for i := range v.Questions {
			v.Questions[i].Options = append([]api.Choice(nil), native.Questions[i].Options...)
			for j := range v.Questions[i].Options {
				v.Questions[i].Options[j].Details = ""
			}
		}
		out = append(out, v)
	}
	return out
}

func (a *Application) DecideWorkerApproval(ctx context.Context, d api.Decision) (api.Approval, error) {
	var current *api.Approval
	for _, native := range a.allApprovalSnapshot().Approvals {
		if native.ID == d.ID && native.GuardianEligible() {
			copy := native
			current = &copy
			break
		}
	}
	if current == nil {
		return api.Approval{}, api.DecisionValidationError{Message: "original Worker approval is unavailable"}
	}
	if current.HistoryOnly || current.Status != "pending" {
		for _, v := range a.WorkerApprovals() {
			if v.ID == d.ID {
				return v, nil
			}
		}
		return api.Approval{}, api.DecisionValidationError{Message: "original Worker approval is unavailable"}
	}
	if !canNotifyWorkerApproval(*current) {
		return api.Approval{}, api.DecisionValidationError{Message: "original Worker approval is unavailable"}
	}
	if current.URL != "" {
		return api.Approval{}, api.DecisionValidationError{Message: "this approval requires direct user interaction"}
	}
	for _, q := range current.Questions {
		if q.Secret {
			return api.Approval{}, api.DecisionValidationError{Message: "this approval contains a marked-secret field and requires direct user interaction"}
		}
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
		if v.ID == d.ID {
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
	if err := ctx.Err(); err != nil {
		return api.Receipt{}, err
	}
	for _, card := range a.allApprovalSnapshot().Approvals {
		if card.ID == id && canNotifyWorkerApproval(card) {
			if err := a.textControl.PresentWorkerApproval(card); err != nil {
				return api.Receipt{}, err
			}
			return api.Receipt{ID: id, Outcome: "accepted"}, nil
		}
	}
	return api.Receipt{ID: id, Outcome: "rejected"}, nil
}

func (a *Application) channelSnapshot() api.Snapshot {
	return a.approvalsForNotifications(a.Backend.Snapshot())
}

// Phone and OS notifications suppress requests already delivered to the Bot.
// The desktop inbox keeps the original card available while it is pending.
func (a *Application) approvalsForNotifications(snapshot api.Snapshot) api.Snapshot {
	snapshot.Approvals = slices.DeleteFunc(slices.Clone(snapshot.Approvals), a.suppressApprovalNotification)
	return snapshot
}

func (a *Application) suppressApprovalNotification(card api.Approval) bool {
	if !card.GuardianEligible() || card.Action == "permission" && card.Target == "" {
		return false
	}
	a.mu.Lock()
	resident := a.companion
	a.mu.Unlock()
	return resident != nil && resident.SystemReceipt(api.WorkerInteractionMessageID("approval", card.ID)).Outcome == "accepted" &&
		!a.textControl.PresentedApproval(card)
}

// A host report wakes the resident Bot once per original pending Worker
// request. A dispatching/unknown receipt is never replayed after a crash.
func (a *Application) observeWorkerApprovalNotice(ctx context.Context, snapshot api.Snapshot) {
	if !snapshot.CanSend {
		return
	}
	for _, approval := range snapshot.Approvals {
		if !canNotifyWorkerApproval(approval) {
			continue
		}
		a.deliverWorkerInteraction(ctx, "approval", approvalEvent(approval), func() bool {
			return slices.ContainsFunc(a.allApprovalSnapshot().Approvals, func(current api.Approval) bool {
				return current.ID == approval.ID && current.TaskID == approval.TaskID &&
					canNotifyWorkerApproval(current) && approvalEvent(current) == approvalEvent(approval)
			})
		})
	}
}

// Bind the original action and choices, excluding volatile availability,
// observation timestamps and localized card presentation. The private
// details remain on the original card and never enter the notice.
func approvalEvent(a api.Approval) api.InteractionEvent {
	digest := api.WorkFingerprint(struct {
		Owner, NativeID, Action, Target, Details, URL string
		Command                                       *api.ApprovalCommand
		Choices                                       []api.Choice
		Questions                                     []api.Question
	}{a.Owner, a.NativeID, a.Action, a.Target, a.Details, a.URL, a.Command, a.Choices, a.Questions})
	return api.InteractionEvent{Handle: a.ID, NativeID: a.ID, Task: a.TaskID, Turn: a.TurnKey, RequestDigest: digest}
}

func canNotifyWorkerApproval(approval api.Approval) bool {
	return approval.ID != "" && approval.Status == "pending" && !approval.HistoryOnly &&
		(approval.Available == nil || *approval.Available) && approval.GuardianEligible()
}

func (a *Application) deliverWorkerInteraction(ctx context.Context, kind string, event api.InteractionEvent, pending func() bool) {
	a.mu.Lock()
	resident := a.companion
	a.mu.Unlock()
	if resident == nil {
		return
	}
	source := api.SystemWorkerApproval
	if kind == "question" {
		source = api.SystemWorkerQuestion
	}
	_, err := resident.SubmitSystemWhen(ctx, api.SystemMessage{ID: api.WorkerInteractionMessageID(kind, event.NativeID), Source: source, Interaction: &event}, pending)
	if err != nil && a.host.ReportError != nil {
		a.host.ReportError(err)
	}
}

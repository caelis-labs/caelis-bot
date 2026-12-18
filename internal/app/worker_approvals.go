package app

import (
	"context"
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// A restricted request is built from an allowlist. Never redact a copy of
// the original: even the title, option labels and question IDs can be private.
func (a *Application) WorkerApprovals() []api.Approval {
	out := []api.Approval{}
	for _, native := range uniqueWorkerApprovals(a.allApprovalSnapshot().Approvals) {
		if native.Status == "pending" && !canNotifyWorkerApproval(native) {
			continue
		}
		if reason := native.WorkerRestriction(); reason != "" {
			if canNotifyWorkerApproval(native) {
				out = append(out, api.Approval{ID: native.ID, Owner: "task", TaskID: native.TaskID, Status: "pending", UserOnlyReason: reason})
			}
			continue
		}
		v := native
		v.NativeID, v.ChannelDisclosure = "", nil
		if native.Command != nil {
			v.Action = "execute"
			command := *native.Command
			if command.BypassSandbox != nil {
				command.BypassSandbox = new(*command.BypassSandbox)
			}
			if command.WaitMsBeforeAsync != nil {
				command.WaitMsBeforeAsync = new(*command.WaitMsBeforeAsync)
			}
			v.Command = &command
		}
		// ACP stores the original envelope in the desktop disclosure only.
		v.Sections = slices.DeleteFunc(slices.Clone(native.Sections), func(section api.ApprovalSection) bool {
			return section.TitleKey == "chat.approvalDetails"
		})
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
		if native.ID == d.ID && native.GuardianEligible() {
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
			if v.ID == d.ID && v.TaskID == current.TaskID && v.GuardianEligible() {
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
		if v.ID == d.ID && v.TaskID == current.TaskID && v.GuardianEligible() {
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
	return a.presentWorkerApproval(ctx, id, nil)
}

func (a *Application) presentWorkerApproval(ctx context.Context, id string, owns func(string) bool) (api.Receipt, error) {
	if err := ctx.Err(); err != nil {
		return api.Receipt{}, err
	}
	for _, card := range uniqueWorkerApprovals(a.allApprovalSnapshot().Approvals) {
		if card.ID == id && canNotifyWorkerApproval(card) && (owns == nil || owns(card.TaskID)) {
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

// Bind the original action and choices, excluding volatile availability,
// observation timestamps and localized card presentation. The private
// details remain on the original card and never enter the notice.
func approvalEvent(a api.Approval) api.InteractionEvent {
	var sections []api.ApprovalSection
	for _, section := range a.Sections {
		if section.TitleKey != "chat.approvalDetails" {
			sections = append(sections, section)
		}
	}
	digest := api.WorkFingerprint(struct {
		Owner, NativeID, Action, Target, Details, URL string
		Command                                       *api.ApprovalCommand
		Choices                                       []api.Choice
		Questions                                     []api.Question
		Sections                                      []api.ApprovalSection `json:",omitempty"`
		Description                                   string                `json:",omitempty"`
	}{a.Owner, a.NativeID, a.Action, a.Target, a.Details, a.URL, a.Command, a.Choices, a.Questions, sections, a.Description})
	return api.InteractionEvent{Handle: a.ID, NativeID: a.ID, Task: a.TaskID, Turn: a.TurnKey, RequestDigest: digest, UserOnlyReason: a.WorkerRestriction()}
}

// A handle has to identify one native card across active, retained and
// remote owners. An ambiguous match cannot authorize any bridge operation.
func uniqueWorkerApprovals(cards []api.Approval) []api.Approval {
	counts := make(map[string]int, len(cards))
	for _, card := range cards {
		counts[card.ID]++
	}
	var unique []api.Approval
	for _, card := range cards {
		if card.Owner == "task" && card.ID != "" && counts[card.ID] == 1 {
			unique = append(unique, card)
		}
	}
	return unique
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

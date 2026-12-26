package api

import (
	"maps"
	"slices"
)

// Clone detaches a host snapshot from its publisher. Both the publisher and
// each consumer can update their own nested values. JSON is the renderer
// projection and deliberately omits private routing, file and approval facts.
func (v Snapshot) Clone() Snapshot {
	v.InputSources = slices.Clone(v.InputSources)
	v.ScheduledSources = slices.Clone(v.ScheduledSources)
	v.ReportSources = slices.Clone(v.ReportSources)
	v.ChatLinkRepairs = cloneItems(v.ChatLinkRepairs)
	v.Items = cloneItems(v.Items)
	v.Activity = copyPointer(v.Activity)
	v.Approvals = slices.Clone(v.Approvals)
	for i := range v.Approvals {
		v.Approvals[i].detach()
	}
	if v.InteractionQuestions != nil {
		v.InteractionQuestions = new(cloneQuestionCards(*v.InteractionQuestions))
	}
	v.Reviews = slices.Clone(v.Reviews)
	v.References = slices.Clone(v.References)
	v.QuotedReceipt = copyPointer(v.QuotedReceipt)
	v.WorkerStatuses = maps.Clone(v.WorkerStatuses)
	return v
}

func copyPointer[T any](p *T) *T {
	if p == nil {
		return nil
	}
	return new(*p)
}

func cloneItems(src []Item) []Item {
	items := slices.Clone(src)
	for i := range items {
		item := &items[i]
		item.Activity = copyPointer(item.Activity)
		item.Artifacts = slices.Clone(item.Artifacts)
		item.WorkerTool = cloneWorkerTool(item.WorkerTool)
		item.Screen = copyPointer(item.Screen)
		if item.Screen != nil {
			item.Screen.Images = slices.Clone(item.Screen.Images)
		}
		item.Media = copyPointer(item.Media)
		if item.Media != nil {
			item.Media.Images = slices.Clone(item.Media.Images)
			item.Media.AttachmentOrder = slices.Clone(item.Media.AttachmentOrder)
			item.Media.InputIndices = slices.Clone(item.Media.InputIndices)
		}
		item.Links = slices.Clone(item.Links)
		for j := range item.Links {
			link := &item.Links[j]
			link.Image = copyPointer(link.Image)
			link.Source = copyPointer(link.Source)
		}
		item.ImageOutput = copyPointer(item.ImageOutput)
		item.Quoted = copyPointer(item.Quoted)
		item.Task = copyPointer(item.Task)
		item.QuestionCards = cloneQuestionCards(item.QuestionCards)
		item.QuestionReply = copyPointer(item.QuestionReply)
		item.RemoteCommand = copyPointer(item.RemoteCommand)
		item.AsyncQuestions = slices.Clone(item.AsyncQuestions)
		for j := range item.AsyncQuestions {
			q := &item.AsyncQuestions[j]
			q.Options = slices.Clone(q.Options)
		}
	}
	return items
}

func cloneQuestionCards(src []QuestionCard) []QuestionCard {
	cards := slices.Clone(src)
	for i := range cards {
		cards[i].Options = slices.Clone(cards[i].Options)
	}
	return cards
}

func cloneWorkerTool(src *WorkerTool) *WorkerTool {
	t := copyPointer(src)
	if t == nil {
		return nil
	}
	t.ReadFile = copyPointer(t.ReadFile)
	t.Caelis = copyPointer(t.Caelis)
	t.ExitCode = copyPointer(t.ExitCode)
	t.Plan = slices.Clone(t.Plan)
	t.Diffs = slices.Clone(t.Diffs)
	for i := range t.Diffs {
		diff := &t.Diffs[i]
		diff.Before = copyPointer(diff.Before)
		diff.Stats = copyPointer(diff.Stats)
	}
	return t
}

func (a *Approval) detach() {
	a.ChannelDisclosure = copyPointer(a.ChannelDisclosure)
	if a.ChannelDisclosure != nil {
		a.ChannelDisclosure.Grants = maps.Clone(a.ChannelDisclosure.Grants)
	}
	a.Available = copyPointer(a.Available)
	a.Sections = slices.Clone(a.Sections)
	a.Command = copyPointer(a.Command)
	if a.Command != nil {
		a.Command.BypassSandbox = copyPointer(a.Command.BypassSandbox)
		a.Command.WaitMsBeforeAsync = copyPointer(a.Command.WaitMsBeforeAsync)
	}
	a.Resolution = copyPointer(a.Resolution)
	a.Choices = slices.Clone(a.Choices)
	a.Questions = slices.Clone(a.Questions)
	for i := range a.Questions {
		q := &a.Questions[i]
		q.Options = slices.Clone(q.Options)
	}
}

package api

// RecentItems selects the latest input boundary without copying history.
// Callers must clone the result before exposing it or changing nested fields.
// Steering retains earlier activity in the same turn for the pet's work state.
func RecentItems(items []Item, currentTurn string) []Item {
	start := 0
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == "user" || items[i].Kind == "activation" {
			start = i
			break
		}
	}
	if currentTurn != "" {
		for i := 0; i < start; i++ {
			if items[i].TurnKey == currentTurn {
				start = i
				break
			}
		}
	}
	return items[start:]
}

// RecentView keeps current-turn activity and route evidence, without
// traversing older messages or the historical link-repair backlog.
func (v Snapshot) RecentView() Snapshot {
	v.Items = RecentItems(v.Items, v.CurrentTurn)
	v.ChatLinkRepairs = nil
	v = v.Clone()
	// Only the full chat observer retains files. A pet poll can display
	// image handles without acquiring the ability to open native sources.
	for i := range v.Items {
		item := &v.Items[i]
		item.ImageOutput = nil
		for j := range item.Links {
			item.Links[j].Source = nil
		}
	}
	return v
}

// ComposerView publishes interaction state without transcripts, route
// evidence, review details or the native approval catalog.
func (v Snapshot) ComposerView() Snapshot {
	v.Items = []Item{}
	v.Reviews = []Review{}
	v.ChatLinkRepairs = nil
	v.InputSources, v.ScheduledSources, v.ReportSources = nil, nil, nil
	v.RuntimeOwner, v.ChatOwner = "", ""
	v.LastReceipt.ChatOwner, v.LastReceipt.Replayed = "", false
	approvals := v.Approvals
	v.Approvals = []Approval{}
	v = v.Clone()
	if q := v.QuotedReceipt; q != nil {
		q.ChatOwner, q.Replayed = "", false
	}
	for _, a := range approvals {
		if a.Owner != "task" && a.Status != "resolved" {
			v.Approvals = append(v.Approvals, Approval{Status: a.Status})
		}
	}
	return v
}

// InspectInput reads the published conversation for reply routing and
// outbox placement only. The adapter calls read exactly once, synchronously
// and without its locks. Never retain or modify the borrowed slices. Native
// admission and decisions always revalidate against the live target.
func InspectInput(source interface{ Snapshot() Snapshot }, read func(Snapshot)) {
	if pub, ok := source.(interface{ InspectInput(func(Snapshot)) }); ok {
		pub.InspectInput(read)
		return
	}
	read(source.Snapshot())
}

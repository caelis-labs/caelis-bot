package caelis

import (
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestRecentSnapshotFiltersBeforeCloneAndRetainsPrivateReceipts(t *testing.T) {
	source := api.Snapshot{Revision: 9, CurrentTurn: "current", Phase: "unknown", RuntimeOwner: "owner",
		LastReceipt:  api.Receipt{ID: "original", Outcome: "unknown"},
		InputSources: []api.InputSource{{RuntimeOwner: "owner", TurnKey: "current", RequestID: "request"}},
		Approvals:    []api.Approval{{ID: "pending", NativeID: "native", TaskID: "task", Status: "pending"}},
		Items: []api.Item{
			{ID: "old", Kind: "user", TurnKey: "old", Details: strings.Repeat("synthetic", 10000)},
			{ID: "tool", Kind: "activity", TurnKey: "current", Activity: &api.Activity{Kind: "read"}},
			{ID: "steer", Kind: "user", TurnKey: "current"},
			{ID: "reply", Kind: "assistant", TurnKey: "current", Text: "answer"},
		}}
	s := &Session{}
	s.cached.Store(&source)
	got := s.RecentSnapshot()
	if got.Revision != 9 || got.LastReceipt != source.LastReceipt || got.Phase != "unknown" || len(got.Items) != 3 || got.Items[0].ID != "tool" || got.Approvals[0].NativeID != "native" || got.InputSources[0] != source.InputSources[0] {
		t.Fatal("preview changed native facts", got)
	}
	got.Items[0].Activity.Kind = "mutated"
	got.Approvals[0].Status = "resolved"
	got.InputSources[0].RequestID = "mutated"
	if source.Items[1].Activity.Kind != "read" || source.Approvals[0].Status != "pending" || source.InputSources[0].RequestID != "request" {
		t.Fatal("preview mutated the published snapshot")
	}
	source.Revision = 1
	source.CurrentTurn = "replacement"
	source.Items = []api.Item{{ID: "new", Kind: "assistant", TurnKey: "replacement"}}
	s.cached.Store(&source)
	if next := s.RecentSnapshot(); next.Revision != 1 || len(next.Items) != 1 || next.Items[0].ID != "new" {
		t.Fatal("revision replacement reused earlier projection")
	}
}

func BenchmarkRecentSnapshot(b *testing.B) {
	source := api.Snapshot{Revision: 9, CurrentTurn: "current"}
	for range 100 {
		source.Items = append(source.Items, api.Item{Kind: "assistant", TurnKey: "old", Details: strings.Repeat("synthetic ", 2000)})
	}
	source.Items = append(source.Items, api.Item{Kind: "user", TurnKey: "current", Text: "request"}, api.Item{Kind: "assistant", TurnKey: "current", Text: "answer"})
	s := &Session{}
	s.cached.Store(&source)
	s.mu.Lock() // Exercise the same published snapshot in both cases.
	defer s.mu.Unlock()
	b.Run("full_cached_snapshot", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			s.Snapshot()
		}
	})
	b.Run("filter_before_clone", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			s.RecentSnapshot()
		}
	})
}

func TestPublishedPromptProjectionKeepsOwnedMetadata(t *testing.T) {
	original := api.Snapshot{Revision: 4, CurrentTurn: "turn", LastReceipt: api.Receipt{ChatOwner: "chat", Replayed: true},
		Items:     []api.Item{{ID: "ask", Kind: "user", TurnKey: "turn", ChatOwner: "chat", AsyncCallID: "id", AsyncQuestions: []api.AsyncQuestion{{Options: []string{"first"}}}}},
		Approvals: []api.Approval{{NativeID: "request", TaskID: "task", FileChange: true, DiffOmitted: true, ChannelDisclosure: &api.ApprovalDisclosure{Tool: "check", Grants: map[string]string{"grant": "source"}}}}}
	s := &Session{}
	s.cached.Store(&original)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, read := range []func() api.Snapshot{s.Snapshot, s.RecentSnapshot} {
		got := read()
		if len(got.Items) != 1 || got.Items[0].ChatOwner != "chat" || got.Items[0].AsyncCallID != "id" || got.LastReceipt != original.LastReceipt || got.Approvals[0].ChannelDisclosure == nil || !got.Approvals[0].FileChange || !got.Approvals[0].DiffOmitted {
			t.Fatal("private source evidence lost")
		}
		got.Items[0].AsyncQuestions[0].Options[0] = "changed"
		got.Approvals[0].ChannelDisclosure.Grants["grant"] = "changed"
		if original.Items[0].AsyncQuestions[0].Options[0] != "first" || original.Approvals[0].ChannelDisclosure.Grants["grant"] != "source" {
			t.Fatal("subscriber mutated cached metadata")
		}
	}
}

func TestComposerQuickReadKeepsInteractionStateDuringPublication(t *testing.T) {
	v := api.Snapshot{Revision: 9, CurrentTurn: "turn", CanSteer: true, Connection: "ready", LastReceipt: api.Receipt{ID: "prompt", Pending: true},
		Approvals: []api.Approval{
			{Status: "pending", Action: "private"},
			{Status: "pending", Owner: "task", Action: "private Worker command"},
			{Status: "resolved"},
		},
		Items: []api.Item{{Text: "full message"}}, References: []api.Reference{{Name: "reference"}}, InputSources: []api.InputSource{{RequestID: "private"}}}
	s := &Session{}
	s.cached.Store(&v)
	s.mu.Lock()
	defer s.mu.Unlock()
	got := s.ComposerSnapshot()
	if got.Revision != v.Revision || got.LastReceipt.ID != "prompt" || !got.LastReceipt.Pending || !got.CanSteer || len(got.Items) != 0 || len(got.InputSources) != 0 || len(got.Approvals) != 1 || got.Approvals[0].Action != "" || got.Approvals[0].Status != "pending" {
		t.Fatal("incorrect composer projection")
	}
	got.References[0].Name = "changed"
	got.Approvals[0].Status = "changed"
	if v.References[0].Name != "reference" || v.Approvals[0].Status != "pending" {
		t.Fatal("composer aliased published state")
	}
}

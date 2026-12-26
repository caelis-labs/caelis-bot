package codex

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestFullSnapshotDetachesHostMetadata(t *testing.T) {
	s := NewSession(SessionOptions{StateFile: t.TempDir() + "/binding.json"})
	defer s.cancelLife()
	s.binding.ThreadID = "private-thread"
	attachment := &api.ChatImageSource{Name: "private-image"}
	s.state.Items = []api.Item{{
		ID: "reply", Kind: "assistant", AsyncCallID: "private-call",
		AsyncQuestions: []api.AsyncQuestion{{Title: "private-title", Options: []string{"private-option"}}},
		ImageOutput:    attachment, Links: []api.ChatLink{{Source: attachment}},
	}}
	s.state.ChatLinkRepairs = []api.Item{{ID: "fixed", Artifacts: []api.Artifact{{ID: "private-repair"}}}}
	s.state.Approvals = []api.Approval{{ID: "pending", TaskID: "private-task", NativeID: "private-native", FileChange: true, DiffOmitted: true, Owner: "task"}}
	got := s.Snapshot()
	check := func(v api.Snapshot) {
		t.Helper()
		if len(v.Items) != 1 || len(v.Approvals) != 1 || len(v.ChatLinkRepairs) != 1 || len(v.ChatLinkRepairs[0].Artifacts) != 1 {
			t.Fatal("missing projection metadata")
		}
		item, card := v.Items[0], v.Approvals[0]
		if item.AsyncCallID != "private-call" || len(item.AsyncQuestions) != 1 || item.AsyncQuestions[0].Title != "private-title" || item.AsyncQuestions[0].Options[0] != "private-option" ||
			item.ImageOutput == nil || item.ImageOutput.Name != "private-image" || item.Links[0].Source == nil || item.Links[0].Source.Name != "private-image" ||
			v.ChatLinkRepairs[0].Artifacts[0].ID != "private-repair" || card.TaskID != "private-task" || card.NativeID != "private-native" || !card.FileChange || !card.DiffOmitted {
			t.Fatal("snapshot lost host metadata or a reader mutated the published state")
		}
	}
	check(got)
	data, err := json.Marshal(got)
	if err != nil || strings.Contains(string(data), "private-") {
		t.Fatal("host-only metadata crossed the JSON boundary", err)
	}
	got.Items[0].AsyncQuestions[0].Title = "changed"
	got.Items[0].AsyncQuestions[0].Options[0] = "changed"
	got.Items[0].ImageOutput.Name = "changed"
	got.Items[0].Links[0].Source.Name = "changed"
	got.ChatLinkRepairs[0].Artifacts[0].ID = "changed"
	got.Approvals[0].NativeID = "changed"
	// A busy native writer forces a read from the last published snapshot.
	s.mu.Lock()
	cached := s.Snapshot()
	s.mu.Unlock()
	check(cached)
	check(s.state)
}

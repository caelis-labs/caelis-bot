package caelis

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func TestFeedReusesOnlyVerifiedTranscript(t *testing.T) {
	s := fixtureSession(t, nil)
	seedResidentTurns(s, receiptBatch+1)
	s.state.StoreID = "store"
	s.state.packed = true
	v := s.state.Views["main"]
	const op = "original-0"
	now := time.Now()
	check := func(name string) *api.Snapshot {
		t.Helper()
		now = now.Add(time.Second)
		if err := s.publishProjectionLocked(wire.SessionFeedDelivery{Kind: "sync"}, now); err != nil {
			t.Fatal(err)
		}
		got := s.cached.Load()
		if want := s.snapshotLocked(); !reflect.DeepEqual(*got, want) {
			t.Fatalf("%s: reused different input evidence or status", name)
		}
		return got
	}
	old := check("initial")
	v.Cursor = "next"
	v.Seen.add("event")
	v.State.Run.Active = pointer(true)
	active := check("new head")
	if &old.Items[0] != &active.Items[0] || len(old.InputSources) == 0 || &old.InputSources[0] != &active.InputSources[0] || old.Phase == active.Phase {
		t.Fatal("unchanged history was rebuilt or the new run state was hidden")
	}
	v.State.Run.Active = pointer(false)
	v.Items[1].Text = "edited"
	check("edited assistant item")
	v.InputScopes[op] = inputScope{InstanceID: "other", SessionID: "main", TurnID: op}
	check("changed input source")
	v.State.SessionId = "other"
	check("non-owner state")
	v.State.SessionId = "main"
	s.state.PrincipalID = "changed"
	check("changed chat owner")
	s.state.ContextInputs = map[string]int{op: 1}
	check("new input prefix")
	s.state.ContextInputs[op] = 2
	check("changed input prefix")
	s.state.AttachmentCaptions = map[string]string{op: "selected"}
	check("attachment caption")
	s.state.AttachmentCaptions[op] = "changed"
	check("changed caption")
	delete(s.state.Operations, op)
	s.state.Operations["replacement"] = journal{Path: "/sessions/main/prompt", TurnID: op, Outcome: "unknown", PendingInput: &pendingInput{}}
	check("pending instead of committed")
	s.state.Operations["replacement"].PendingInput.VisibleIDs = []string{op}
	check("in-place pending input change")
	s.state.Operations["replacement"] = journal{Path: "/sessions/main/prompt", TurnID: op, Outcome: "accepted"}
	accepted := check("later receipt")
	s.state.Operations["replacement"] = journal{Path: "/sessions/main/prompt", TurnID: op, Outcome: "committed", HostNotice: true}
	notice := check("notice")
	check("notice again")
	if old.Items[0].RequestID != op || old.Items[1].Text == "edited" ||
		accepted.Items[0].Kind != "user" || s.historyCache["main"].projected.items[0].Kind != "user" {
		t.Fatal("another publication mutated an earlier snapshot")
	}
	if len(notice.Items) != len(accepted.Items)-1 || notice.Items[0].Kind != "assistant" || len(notice.ReportSources) != 1 {
		t.Fatal("hidden notice or its private receipt was projected incorrectly")
	}
	// A transient update can be published without a matching checkpoint.
	v.Items[1].Text = "stream"
	if err := s.publishProjectionLocked(proseDelivery(3), now.Add(70*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if got := s.cached.Load(); got.Items[0].Text != "stream" || notice.Items[0].Text != "edited" {
		t.Fatal("a transient event used the last checkpoint")
	}
	check("after transient")
}

func BenchmarkCheckpointedFeedProjection(b *testing.B) {
	for _, n := range []int{1024, 8192, 16384} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			s := fixtureSession(b, nil)
			seedResidentTurns(s, n)
			v := s.state.Views["main"]
			for i := range 8 * n {
				v.Seen.add(fmt.Sprintf("event-%d", i))
			}
			if _, err := s.encodeBindingLocked(); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				v.Seen.add(fmt.Sprintf("extra-%d", i))
				if _, err := s.encodeBindingLocked(); err != nil {
					b.Fatal(err)
				}
				s.publishLocked(s.makeSnapshotLocked(s.historyCache["main"]))
			}
			b.StopTimer()
			if !reflect.DeepEqual(*s.cached.Load(), s.snapshotLocked()) {
				b.Fatal("different projection")
			}
		})
	}
}

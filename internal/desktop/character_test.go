package desktop

import (
	"context"
	"encoding/base64"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type characterDriver struct {
	fakeDriver
	states []string
}

func TestAnimatedPackedMaskKeepsPixelOrder(t *testing.T) {
	s, d, _ := setup()
	packed := make([]byte, int(BaseWidth*BaseHeight)/8)
	want := map[int]bool{0: true, 7: true, 8: true, 179: true, 180: true, 43199: true}
	for i := range want {
		packed[i/8] |= 1 << (i % 8)
	}
	if err := s.SetPackedHitMask(context.Background(), base64.StdEncoding.EncodeToString(packed)); err != nil {
		t.Fatal(err)
	}
	for i, pixel := range d.hit {
		if (pixel == 1) != want[i] {
			t.Fatalf("pixel %d changed during packed transport", i)
		}
	}
	if s.SetPackedHitMask(context.Background(), "bad") == nil {
		t.Fatal("invalid packed mask accepted")
	}
}

func (d *characterDriver) activity(value string) { d.states = append(d.states, value) }
func TestCharacterConsumesFactsWithoutRepeatingAttention(t *testing.T) {
	s := newService(&memoryStore{value: defaults()})
	d := &characterDriver{fakeDriver: fakeDriver{displays: []Rect{{0, 0, 1440, 900}}}}
	s.start(d)
	s.observeCharacter(api.Snapshot{CanInterrupt: true})
	v := api.Snapshot{CanInterrupt: true, Approvals: []api.Approval{{Status: "pending"}}}
	s.observeCharacter(v)
	s.observeCharacter(v)
	if s.CharacterActivity() != "waiting" || len(d.states) != 2 {
		t.Fatal("pending approval did not override working exactly once")
	}
	v.Approvals[0].Status = "resolved"
	s.observeCharacter(v)
	s.observeCharacter(api.Snapshot{Phase: "completed"})
	if s.CharacterActivity() != "idle" || d.stopped {
		t.Fatal("character facts changed native lifecycle")
	}
	s.shutdown()
	s.observeCharacter(v)
	if len(d.states) != 4 {
		t.Fatal("character updated after shutdown")
	}
}

func TestCharacterWakesForNewMessagesWithoutExposingContent(t *testing.T) {
	s := newService(&memoryStore{value: defaults()})
	d := &characterDriver{fakeDriver: fakeDriver{displays: []Rect{{0, 0, 1440, 900}}}}
	s.start(d)
	defer s.shutdown()
	v := api.Snapshot{Connection: "ready", Phase: "completed"}
	s.observeCharacter(v)
	start := len(d.states)
	for _, item := range []api.Item{{ID: "in", Kind: "user"}, {ID: "out", Kind: "assistant"}} {
		v.Items = append(v.Items, item)
		s.observeCharacter(v)
		s.observeCharacter(v)
	}
	v.Items = append(v.Items, api.Item{ID: "history", Kind: "assistant", ChatHistoryOnly: true})
	s.observeCharacter(v)
	if got := d.states[start:]; len(got) != 2 || got[0] != "idle" || got[1] != "idle" {
		t.Fatal(got)
	}
	v.Phase = "working"
	s.observeCharacter(v)
	if s.CharacterActivity() != "working" {
		t.Fatal("non-interruptible work appeared idle")
	}
}

func TestDreamCharacterYieldsToApprovalAndRecovery(t *testing.T) {
	v := api.Snapshot{Maintenance: "dreaming", Connection: "ready", Phase: "working", CanInterrupt: true}
	if characterActivity(v) != "dreaming" {
		t.Fatal("missing nap")
	}
	v.Approvals = []api.Approval{{Status: "pending"}}
	if characterActivity(v) != "waiting" {
		t.Fatal("nap masked approval")
	}
	v.Approvals = nil
	for _, phase := range []string{"completed", "interrupting", "unknown", "failed"} {
		v.Phase = phase
		if characterActivity(v) == "dreaming" {
			t.Fatal("stale nap", phase)
		}
	}
}

func TestCharacterStaysAwakeWhileAnUnpinnedWorkerIsActive(t *testing.T) {
	s := newService(&memoryStore{value: defaults()})
	d := &characterDriver{fakeDriver: fakeDriver{displays: []Rect{{0, 0, 1440, 900}}}}
	s.start(d)
	defer s.shutdown()
	s.observeWorkerActivity(true)
	s.observeTasks(nil)
	s.observeCharacter(api.Snapshot{Connection: "ready", Phase: "completed", Items: []api.Item{{Kind: "assistant", ID: "still-active"}}})
	s.observeWorkerActivity(true)
	if s.CharacterActivity() != "working" || len(d.states) != 1 {
		t.Fatal(d.states)
	}
	s.observeCharacter(api.Snapshot{Approvals: []api.Approval{{Status: "pending"}}})
	s.observeWorkerActivity(false)
	s.observeWorkerActivity(true)
	if s.CharacterActivity() != "waiting" || len(d.states) != 2 {
		t.Fatal(d.states)
	}
	s.observeCharacter(api.Snapshot{Phase: "completed"})
	if s.CharacterActivity() != "working" {
		t.Fatal(d.states)
	}
	s.observeWorkerActivity(false)
	if s.CharacterActivity() != "idle" || len(d.states) != 4 {
		t.Fatal(d.states)
	}
	for _, phase := range []string{"working", "sending", "interrupting"} {
		s.observeCharacter(api.Snapshot{Connection: "ready", Phase: phase})
		s.observeWorkerActivity(true)
		s.observeWorkerActivity(false)
		if s.CharacterActivity() != "working" {
			t.Fatal(phase, d.states)
		}
	}
}

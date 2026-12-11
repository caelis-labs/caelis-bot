package weixin

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

func (f *deliveryFixture) presentQuestion() (api.Item, api.Item) {
	f.t.Helper()
	original := api.Item{
		ID: "worker-question", TurnKey: "worker-turn", Kind: "assistant",
		Status: "completed", AsyncCallID: "worker-question-call",
		AsyncQuestions: []api.AsyncQuestion{{Title: "Choose a deployment region", Options: []string{"East", "West"}}},
	}
	control := f.b.host.TextControl
	registered, err := control.AsyncWorkCard(original, "worker-runtime", "worker-task")
	if err != nil || len(registered.QuestionCards) != 1 {
		f.t.Fatal(registered.QuestionCards, err)
	}
	published, err := control.PresentWorkerQuestion(registered.QuestionCards[0].ShortID, nil, "runtime")
	if err != nil {
		f.t.Fatal(err)
	}
	published.SeenAt = f.now.UnixMicro() + 1
	return original, published
}

func (f *deliveryFixture) reopenQuestionLedger() {
	f.t.Helper()
	control, err := textchannel.Open(f.root, func(context.Context, api.Decision) error { return nil })
	if err != nil {
		f.t.Fatal(err)
	}
	f.b.host.TextControl = control
	f.reopen()
}

func TestWeixinQuestionRecoversFirstDeliveryAfterSnapshotGap(t *testing.T) {
	f := newDeliveryFixture(t)
	_, card := f.presentQuestion()
	f.snapshot.Items = []api.Item{card}
	f.b.state.Window.Used = windowSendLimit
	f.poll()
	if len(f.b.state.Delivery.Queue) != 1 || len(f.sent()) != 0 {
		t.Fatal("expected one queued question with no attempt", f.b.state.Delivery.Queue, f.sent())
	}
	f.snapshot.Items = nil
	f.poll()
	f.reopenQuestionLedger()

	f.window("new-window")
	f.add("progress", "Progress during the snapshot gap", progressPriority)
	f.poll()
	assertDeliveryTexts(t, f, "Progress during the snapshot gap")

	f.snapshot.Items = append(f.snapshot.Items, card, card)
	f.poll()
	sent := f.sent()
	if len(sent) != 2 || !strings.Contains(sent[1], "/answer Q1") || !strings.Contains(sent[1], "[2] West") {
		t.Fatal("original pending card did not get its first delivery", sent)
	}
	f.reopenQuestionLedger()
	recoverDelivery(f, "refresh-question")
	if strings.Count(strings.Join(f.sent(), "\n"), "/answer Q1") != 1 {
		t.Fatal("duplicate publication or refresh sent the question again", f.sent())
	}
	questions := f.b.host.TextControl.ChannelQuestions(card.ID)
	if len(questions) != 1 || questions[0].State != "" {
		t.Fatal("the Weixin send changed the original question lifecycle", questions)
	}
}

func TestWeixinQuestionClosesDuringSnapshotGap(t *testing.T) {
	f := newDeliveryFixture(t)
	original, card := f.presentQuestion()
	f.snapshot.Items = []api.Item{card}
	f.b.state.Window.Used = windowSendLimit
	f.poll()
	key := f.b.state.Delivery.Queue[0].Key
	f.snapshot.Items = nil
	f.poll()
	f.reopenQuestionLedger()
	f.workers = []api.WorkState{{
		Task: api.Task{ID: "worker-task"}, Runtime: "worker-runtime",
		TaskEnded: true, AsyncQuestions: []api.Item{original},
	}}
	f.poll()
	questions := f.b.host.TextControl.ChannelQuestions(card.ID)
	if len(questions) != 1 || questions[0].State != "expired" || questions[0].Reason != "task_completed" {
		t.Fatal("original Worker closure was not committed", questions)
	}
	if len(f.b.state.Delivery.Queue) != 0 || f.b.state.Outputs[key].State != "obsolete" {
		t.Fatal("closed question was not retired", f.b.state.Delivery.Queue, f.b.state.Outputs[key])
	}

	f.snapshot.Items = []api.Item{card, card}
	recoverDelivery(f, "refresh-closed")
	if strings.Contains(strings.Join(f.sent(), "\n"), "/answer") {
		t.Fatal("stale publication revived a closed question", f.sent())
	}
}

func TestWeixinQuestionWaitsForPublicationAtSendAdmission(t *testing.T) {
	f := newDeliveryFixture(t)
	_, card := f.presentQuestion()
	f.snapshot.Items = []api.Item{card}
	read := f.b.host.Snapshot
	calls := 0
	f.b.host.Snapshot = func() api.Snapshot {
		s := read()
		calls++
		if calls >= 3 {
			// The initial and selection snapshots include the card. The last
			// read before an HTTP intent is reserved temporarily omits it.
			s.Items = nil
		}
		return s
	}
	f.poll()
	if calls < 3 || len(f.sent()) != 0 || f.used() != 0 {
		t.Fatal("disappearing publication consumed a send attempt", calls, f.sent())
	}
	f.b.host.Snapshot = read
	f.reopenQuestionLedger()
	f.poll()
	if len(f.sent()) != 1 || !strings.Contains(f.sent()[0], "/answer Q1") {
		t.Fatal("missing publication at admission lost the original card", f.sent())
	}
}

func TestWeixinQuestionNeverRepeatsAnAttemptAfterSnapshotGap(t *testing.T) {
	for _, tc := range []struct{ state, response string }{
		{"accepted", `{"ret":0}`}, {"unknown", "malformed response"}, {"rejected", `{"ret":42}`},
	} {
		t.Run(tc.state, func(t *testing.T) {
			f := newDeliveryFixture(t)
			_, card := f.presentQuestion()
			f.snapshot.Items = []api.Item{card}
			f.b.observeInteractions(f.b.host.Snapshot())
			key := f.b.state.Delivery.Queue[0].Key + ":0"
			f.hook = func(string) string { return tc.response }
			f.poll()
			original := f.b.state.Outputs[key]
			if original.State != tc.state || original.Attempts != 1 {
				t.Fatal("missing original send attempt", original, f.sent())
			}

			f.snapshot.Items = nil
			f.poll()
			f.reopenQuestionLedger()
			f.snapshot.Items = []api.Item{card, card}
			recoverDelivery(f, "refresh-attempted")
			if strings.Count(strings.Join(f.sent(), "\n"), "/answer Q1") != 1 || !reflect.DeepEqual(original, f.b.state.Outputs[key]) {
				t.Fatal("attempt replayed or receipt changed", f.sent(), f.b.state.Outputs[key])
			}
		})
	}
}

func TestWeixinQuestionRestoresLegacyOmissionWithoutAnAttempt(t *testing.T) {
	f := newDeliveryFixture(t)
	_, card := f.presentQuestion()
	f.snapshot.Items = []api.Item{card}
	f.b.observeInteractions(f.b.host.Snapshot())
	key := f.b.state.Delivery.Queue[0].Key
	f.b.state.Delivery.Queue = nil
	f.b.state.Outputs[key] = outbound{State: "obsolete", Reason: "interaction_changed"}
	if err := f.b.saveLocked(); err != nil {
		t.Fatal(err)
	}
	f.reopenQuestionLedger()
	f.poll()
	if len(f.sent()) != 1 || !strings.Contains(f.sent()[0], "/answer Q1") {
		t.Fatal("legacy omission permanently suppressed an unattempted pending question", f.sent())
	}
}

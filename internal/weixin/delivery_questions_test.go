package weixin

import (
	"reflect"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestQuestionFieldAttemptUsesNativeBinding(t *testing.T) {
	f := newDeliveryFixture(t)
	_, card := f.presentQuestion()
	field := card.QuestionCards[0]
	// Q numbers are recycled. A previous native binding must not claim the
	// same printable Q number, and recycling cannot overwrite its receipt.
	previous := outbound{State: "accepted", Attempts: 1, ClientID: "answered-previous-card"}
	f.b.state.Outputs["old-card:0"] = previous
	f.b.recordQuestionAttemptLocked("old-card", "previous-native-binding", []string{field.ShortID})
	f.snapshot.Items = []api.Item{card}
	f.poll()
	f.reopenQuestionLedger()
	recoverDelivery(f, "repeat")
	if strings.Count(strings.Join(f.sent(), "\n"), "/answer "+field.ShortID) != 1 ||
		!reflect.DeepEqual(f.b.state.Outputs["old-card:0"], previous) ||
		f.b.state.Outputs[questionAttemptKey(field.ShortID)].QuestionBinding != field.Binding {
		t.Fatal("recycled short number blocked the new card, replayed it, or replaced the original receipt", f.sent())
	}
}

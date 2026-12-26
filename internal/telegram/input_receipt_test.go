package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
	tg "github.com/mymmrac/telego"
)

func TestTelegramReceiptOutlivesCachedControlReply(t *testing.T) {
	for _, previous := range []string{"handled", "dispatching", "unknown", "accepted", "rejected"} {
		t.Run(previous, func(t *testing.T) {
			calls := 0
			control, err := textchannel.Open(t.TempDir(), func(context.Context, api.Decision) error {
				calls++
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			// Model a cache eviction while Telegram was offline. The short ID
			// now refers to a different pending request with the same choices.
			current := api.Approval{ID: "new", Owner: "worker", TurnKey: "next", Status: "pending",
				Choices: []api.Choice{{ID: "allow", Label: "Allow", Scope: "once"}, {ID: "deny", Label: "Deny"}}}
			_, short, err := control.Card(current)
			if err != nil {
				t.Fatal(err)
			}
			if err := control.BindCard("telegram", "10", "40", current); err != nil {
				t.Fatal(err)
			}
			b, c := testBridge(t, Host{TextControl: control, Snapshot: func() api.Snapshot {
				return api.Snapshot{Connection: "ready", Approvals: []api.Approval{current}}
			}})
			paired(b)
			// A crash between saving the original receipt and draining the
			// queue can leave both in the same checkpoint.
			command := message(41, 10, 20, "/approve "+short+" 1")
			reply := message(42, 10, 20, "1")
			reply.Message.ReplyToMessage = &tg.Message{MessageID: 40}
			for _, u := range []tg.Update{command, reply} {
				b.state.Inputs[b.inputIDLocked(u.Message.MessageID)] = previous
				b.state.Ingress = append(b.state.Ingress, b.queuedUpdateLocked(u))
			}
			if err := b.saveLocked(); err != nil {
				t.Fatal(err)
			}
			next, err := Open(filepath.Dir(b.path), b.host)
			if err != nil {
				t.Fatal(err)
			}
			defer next.Close()
			if len(next.state.Ingress) != 2 {
				t.Fatal("original messages lost")
			}
			for _, u := range next.state.Ingress {
				if !next.input(t.Context(), c, u) || calls != 0 || control.DecisionState(current.ID) != "" ||
					next.state.Inputs[next.inputIDLocked(u.Message.MessageID)] != previous || len(c.texts) != 0 {
					t.Fatal("redelivery changed the original receipt or authorized a new request")
				}
			}
			if !next.input(t.Context(), c, message(43, 10, 20, command.Message.Text)) || calls != 1 {
				t.Fatal("fresh owner decision was blocked")
			}
		})
	}
}

func TestTelegramDuplicateControlMirrorsOnlyStoredFeedback(t *testing.T) {
	control, err := textchannel.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, c := testBridge(t, Host{TextControl: control})
	paired(b)
	b.noticeBaselineReady = true
	u := message(44, 10, 20, "/approve A1 1")
	request := b.inputIDLocked(44)
	b.state.Inputs[request] = "handled"
	control.Publish(textchannel.Inbound{Channel: "telegram", Conversation: "10", ID: request}, "original feedback")
	if !b.input(t.Context(), c, u) || !b.input(t.Context(), c, u) || len(c.texts) != 1 || c.texts[0] != "original feedback" {
		t.Fatal("cached feedback was lost, replaced or mirrored twice")
	}
}

func TestDamagedInputReceiptNeverResubmitsOriginal(t *testing.T) {
	for _, value := range []string{`null`, `""`, `" "`} {
		t.Run(value, func(t *testing.T) {
			calls := 0
			h := Host{Submit: func(_ context.Context, in api.Submission, _ []api.InputFile) (api.Receipt, error) {
				calls++
				return api.Receipt{ID: in.ID, Outcome: "unknown"}, nil
			}}
			b, f := testBridge(t, h)
			paired(b)
			u := message(2, 10, 20, "original input")
			b.input(t.Context(), f, u)
			if calls != 1 || b.state.Inputs["telegram:123:2"] != "unknown" {
				t.Fatal("missing original receipt")
			}
			data, err := os.ReadFile(b.path)
			if err != nil {
				t.Fatal(err)
			}
			var raw map[string]json.RawMessage
			if err = json.Unmarshal(data, &raw); err != nil {
				t.Fatal(err)
			}
			raw["inputs"] = json.RawMessage(`{"telegram:123:2":` + value + `}`)
			damaged, err := json.Marshal(raw)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(b.path, damaged, 0600); err != nil {
				t.Fatal(err)
			}
			restored, err := Open(filepath.Dir(b.path), b.host)
			defer restored.Close()
			if err == nil {
				restored.input(t.Context(), f, u)
				t.Fatalf("damaged input accepted, submissions = %d", calls)
			}
			if restored.saveLocked() == nil {
				t.Fatal("damaged checkpoint was writable")
			}
			if got, err := os.ReadFile(b.path); err != nil || !bytes.Equal(got, damaged) {
				t.Fatal("damaged checkpoint changed", err)
			}
		})
	}
}

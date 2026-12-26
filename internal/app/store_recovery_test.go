package app

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/botmemory"
	"github.com/caelis-labs/caelis-bot/internal/eventplan"
	"github.com/caelis-labs/caelis-bot/internal/plugins"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
	"github.com/caelis-labs/caelis-bot/internal/telegram"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

// A syntactically valid, incomplete document must not inherit new-store
// defaults. Exercise the public open paths with the oldest required fields.
func TestPartialStoresKeepOriginalEvidence(t *testing.T) {
	for _, test := range []struct {
		file, minimal string
		open          func(string) error
	}{
		{"telegram.json", `{"version":1,"inputs":{},"messages":{}}`, func(root string) error {
			b, err := telegram.Open(root, telegram.Host{})
			if b != nil {
				b.Close()
			}
			return err
		}},
		{"text-channel-control.json", `{"Version":1,"Origins":{},"Prompts":{},"Claims":{},"Replies":{}}`, func(root string) error {
			_, err := textchannel.Open(root, nil)
			return err
		}},
		{"reply-destinations.json", `{"inputs":{},"routes":{}}`, func(root string) error {
			_, err := replyroute.Open(root)
			return err
		}},
		{"index.json", `{"version":1,"botId":"owner","receipts":[]}`, func(root string) error {
			m, err := botmemory.Open(t.Context(), root, "owner")
			if m != nil {
				_ = m.Close()
			}
			return err
		}},
		{"state.json", `{"Version":1,"Installed":{}}`, func(root string) error {
			_, err := plugins.Open(root)
			return err
		}},
		{"events.json", `{"version":3}`, func(root string) error {
			e, err := eventplan.Open(filepath.Join(root, "events.json"), time.Now())
			if e != nil {
				e.Close()
			}
			return err
		}},
	} {
		t.Run(test.file, func(t *testing.T) {
			check := func(t *testing.T, data []byte, valid bool) {
				t.Helper()
				root := t.TempDir()
				path := filepath.Join(root, test.file)
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
				err := test.open(root)
				if valid {
					if err != nil {
						t.Fatal("rejected complete legacy state", err)
					}
					return
				}
				if err == nil {
					t.Error("partial store opened as a new or complete store")
				}
				if got, err := os.ReadFile(path); err != nil || string(got) != string(data) {
					t.Error("original evidence replaced", err)
				}
			}
			check(t, []byte(test.minimal), true)
			var fields map[string]json.RawMessage
			if err := json.Unmarshal([]byte(test.minimal), &fields); err != nil {
				t.Fatal(err)
			}
			for key := range fields {
				t.Run("missing-"+key, func(t *testing.T) {
					partial := maps.Clone(fields)
					delete(partial, key)
					data, err := json.Marshal(partial)
					if err != nil {
						t.Fatal(err)
					}
					check(t, data, false)
				})
			}
		})
	}
}

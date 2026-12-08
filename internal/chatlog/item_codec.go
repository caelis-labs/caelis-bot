package chatlog

import (
	"encoding/json"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// source is private SQLite provenance. The shared API Item's JSON projection
// omits native ownership, including when the same item is sent to a renderer.
type storedItem struct {
	api.Item
	Source      string `json:"chatSource,omitempty"`
	HistoryOnly bool   `json:"chatHistoryOnly,omitempty"`
}

func encodeItem(item api.Item) []byte {
	body, _ := json.Marshal(storedItem{Item: item, Source: item.ChatOwner, HistoryOnly: item.ChatHistoryOnly})
	return body
}

func decodeItem(body []byte, item *api.Item) error {
	var row storedItem
	if err := json.Unmarshal(body, &row); err != nil {
		return err
	}
	*item = row.Item
	item.ChatOwner, item.ChatHistoryOnly = row.Source, row.HistoryOnly
	return nil
}

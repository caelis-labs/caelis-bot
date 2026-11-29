package chatlog

import (
	"context"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Find reads a displayed message or its original request ID. On a cache miss,
// older history remains addressable without loading or traversing native turns.
func (l *Log) Find(ctx context.Context, id string) (api.Item, error) {
	l.mu.Lock()
	for _, item := range l.items {
		if _, waiting := l.pendingInputs[key(item)]; waiting {
			continue
		}
		if item.ID == id || (item.RequestID != "" && (item.RequestID == id || "outgoing:"+item.RequestID == id)) {
			l.mu.Unlock()
			return copyItem(item), nil
		}
	}
	l.mu.Unlock()
	db, err := l.open(ctx)
	if err != nil {
		return api.Item{}, err
	}
	defer db.Close()
	var body []byte
	err = db.QueryRowContext(ctx, `SELECT body FROM messages WHERE id=? OR id=? OR json_extract(body,'$.id')=? ORDER BY id=? DESC LIMIT 1`,
		id, "input:"+strings.TrimPrefix(id, "outgoing:"), id, id).Scan(&body)
	var item api.Item
	if err == nil {
		err = decodeItem(body, &item)
	}
	return item, err
}

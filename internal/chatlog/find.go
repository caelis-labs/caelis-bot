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
	var aliasOwner string
	err = db.QueryRowContext(ctx, `SELECT body,
		COALESCE((SELECT source FROM chat_message_aliases WHERE id=? AND message=messages.id),'')
		FROM messages WHERE id=? OR id=? OR id=(SELECT message FROM chat_message_aliases WHERE id=?)
			OR json_extract(body,'$.id')=? ORDER BY id=? DESC LIMIT 1`,
		id, id, "input:"+strings.TrimPrefix(id, "outgoing:"), id, id, id).Scan(&body, &aliasOwner)
	var item api.Item
	if err == nil {
		err = decodeItem(body, &item)
	}
	if err == nil && aliasOwner != "" && !api.IsCaelisChatOwner(item.ChatOwner) {
		// Until Core confirms the durable owner, an existing reference can
		// still use the exact legacy owner it already held.
		item.ChatOwner = aliasOwner
	}
	return item, err
}

package chatlog

import (
	"context"
	"database/sql"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/google/uuid"
)

type legacyChatItem struct {
	key, id, owner string
}

// Older Bot builds displayed the same native item unscoped or under a
// per-process Host hash. Core allocates a random UUID for each gateway turn.
// Match the full native item key inside that turn, including the message ID;
// never compare bodies or merge two durable owners.
func caelisNativeItem(item api.Item) string {
	id := api.NativeChatID(item.ChatOwner, item.ID)
	switch item.Kind {
	case "assistant", "user":
		turn := strings.TrimPrefix(item.TurnKey, "turn-")
		if len(turn) != 36 || turn == item.TurnKey {
			return ""
		}
		parsed, err := uuid.Parse(turn)
		if err != nil || parsed.Version() != 4 || parsed.Variant() != uuid.RFC4122 || parsed.String() != turn {
			return ""
		}
		base := item.TurnKey + "/" + item.Kind
		if id == base || strings.HasPrefix(id, base+"/") {
			return id
		}
	case "tool":
		// Native resource keys include the original Session and resource ID.
		if strings.HasPrefix(id, "resource:") && len(item.Artifacts) == 1 && item.Artifacts[0].ID == id {
			return id
		}
	}
	return ""
}

func prepareCaelisReplay(ctx context.Context, db *sql.DB) (map[string]legacyChatItem, error) {
	var ready bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='caelis_chat_replay')`).Scan(&ready); err != nil {
		return nil, err
	}
	if !ready {
		if err := migrateCaelisReplay(ctx, db); err != nil {
			return nil, err
		}
	}
	rows, err := db.QueryContext(ctx, `SELECT r.native, r.message, m.body FROM caelis_chat_replay r JOIN messages m ON m.id=r.message`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	legacy := map[string]legacyChatItem{}
	for rows.Next() {
		var native, key string
		var body []byte
		if err := rows.Scan(&native, &key, &body); err != nil {
			return nil, err
		}
		var item api.Item
		if decodeItem(body, &item) == nil {
			legacy[native] = legacyChatItem{key: key, id: item.ID, owner: item.ChatOwner}
		}
	}
	return legacy, rows.Err()
}

func migrateCaelisReplay(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		CREATE TABLE caelis_chat_replay (native TEXT PRIMARY KEY, message TEXT NOT NULL);`); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, body FROM messages
		WHERE id GLOB 'turn-*' OR id GLOB 'chat:*:turn-*' OR id GLOB 'resource:*'
		   OR id GLOB 'chat:*:resource:*' OR id GLOB 'input:*' ORDER BY rowid`)
	if err != nil {
		return err
	}
	type record struct {
		key  string
		item api.Item
	}
	groups := map[string][]record{}
	for rows.Next() {
		var row record
		var body []byte
		if err := rows.Scan(&row.key, &body); err != nil {
			rows.Close()
			return err
		}
		if decodeItem(body, &row.item) != nil || api.IsCaelisChatOwner(row.item.ChatOwner) {
			continue
		}
		if native := caelisNativeItem(row.item); native != "" {
			groups[native] = append(groups[native], row)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for native, records := range groups {
		original := records[0]
		if _, err := tx.ExecContext(ctx, `INSERT INTO caelis_chat_replay VALUES(?,?)`, native, original.key); err != nil {
			return err
		}
		for _, duplicate := range records[1:] {
			// Keep the first observed position and display ID. If only a later
			// copy reached completion, retain its settled content.
			if original.item.Status == "inProgress" && duplicate.item.Status == "completed" {
				original.item.Text, original.item.Status = duplicate.item.Text, duplicate.item.Status
			}
			preserveCaelisDisplay(&original.item, duplicate.item)
			if _, err := tx.ExecContext(ctx, `INSERT INTO chat_message_aliases(id,message,source) VALUES(?,?,?)`, duplicate.item.ID, original.key, duplicate.item.ChatOwner); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE id=?`, duplicate.key); err != nil {
				return err
			}
		}
		if len(records) > 1 {
			if _, err := tx.ExecContext(ctx, `UPDATE messages SET body=? WHERE id=?`, encodeItem(original.item), original.key); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func preserveCaelisDisplay(item *api.Item, old api.Item) {
	if item.ChatText == "" && item.Text == old.Text {
		item.ChatText, item.Links = old.ChatText, old.Links
	}
	if item.Quoted == nil {
		item.Quoted = old.Quoted
	}
	if item.Media == nil {
		item.Media = old.Media
	}
	if len(item.Artifacts) == 0 {
		item.Artifacts = old.Artifacts
	}
}

func (l *Log) bindCaelisReplay(item api.Item) api.Item {
	native := caelisNativeItem(item)
	old, ok := l.caelisReplay[native]
	if !ok || api.IsCaelisChatOwner(old.owner) && old.owner != item.ChatOwner {
		return item
	}
	old.owner = item.ChatOwner
	l.caelisReplay[native] = old
	l.caelisAliases[old.key] = item.ID
	item.ID = old.id
	return item
}

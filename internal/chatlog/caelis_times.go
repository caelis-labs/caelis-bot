package chatlog

import (
	"context"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// RepairCaelisUserTimes fixes the rows whose display IDs could have been
// replaced by a 0.28.1 replay reservation. The reader is read-only and receives
// only native message identities. Run the bounded traversal once per owner.
func (l *Log) RepairCaelisUserTimes(ctx context.Context, owner string, read func(context.Context, string, map[string]struct{}) (map[string]int64, error)) error {
	if err := l.flush(ctx); err != nil {
		return err
	}
	targets, err := l.caelisTimeTargets(ctx, owner)
	if err != nil || targets == nil {
		return err
	}
	var times map[string]int64
	if len(targets) != 0 {
		ids := make(map[string]struct{}, len(targets))
		for id := range targets {
			ids[id] = struct{}{}
		}
		times, err = read(ctx, owner, ids)
		if err != nil {
			return err
		}
	}
	return l.persistCaelisUserTimes(ctx, owner, targets, times)
}

func (l *Log) caelisTimeTargets(ctx context.Context, owner string) (map[string]string, error) {
	l.flushMu.Lock()
	defer l.flushMu.Unlock()
	db, err := l.open(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS caelis_chat_times_checked(owner TEXT PRIMARY KEY)`); err != nil {
		return nil, err
	}
	var checked bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM caelis_chat_times_checked WHERE owner=?)`, owner).Scan(&checked); err != nil || checked {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id,body FROM messages
		WHERE CASE WHEN json_valid(body) THEN json_extract(body,'$.chatSource')=?
		  AND json_extract(body,'$.kind')='user' AND json_extract(body,'$.seenAt')>0 END`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	targets := map[string]string{}
	for rows.Next() {
		var storageKey string
		var body []byte
		if err := rows.Scan(&storageKey, &body); err != nil {
			return nil, err
		}
		var item api.Item
		if decodeItem(body, &item) == nil {
			if native := caelisNativeItem(item); native != "" && api.ChatID(owner, native) == item.ID {
				targets[native] = storageKey
			}
		}
	}
	return targets, rows.Err()
}

func (l *Log) persistCaelisUserTimes(ctx context.Context, owner string, targets map[string]string, times map[string]int64) error {
	l.flushMu.Lock()
	defer l.flushMu.Unlock()
	db, err := l.open(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for native, at := range times {
		if targets[native] == "" || at <= 0 {
			continue
		}
		_, err := tx.ExecContext(ctx, `UPDATE messages SET body=CAST(json_set(body,'$.seenAt',?) AS BLOB)
			WHERE id=? AND json_extract(body,'$.id')=? AND json_extract(body,'$.chatSource')=?
			  AND json_extract(body,'$.kind')='user' AND json_extract(body,'$.seenAt')>?`,
			at, targets[native], api.ChatID(owner, native), owner, at)
		if err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO caelis_chat_times_checked VALUES(?)`, owner); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	repair := func(item *api.Item) bool {
		if item.Kind != "user" || item.ChatOwner != owner {
			return false
		}
		native := api.NativeChatID(owner, item.ID)
		if at := times[native]; at > 0 && item.SeenAt > at && targets[native] == key(*item) {
			item.SeenAt = at
			return true
		}
		return false
	}
	for i := range l.items {
		if repair(&l.items[i]) {
			l.revision++
		}
	}
	for _, pending := range []map[string]api.Item{l.dirty, l.offPage, l.pendingInputs} {
		for id, item := range pending {
			if repair(&item) {
				pending[id] = item
			}
		}
	}
	for i := range l.startupChat {
		repair(&l.startupChat[i])
	}
	return nil
}

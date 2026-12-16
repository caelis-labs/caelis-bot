package chatlog

import (
	"context"
	"database/sql"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
)

// NotebookMessages includes older pages and path-only mentions. Never
// promote the live cache or an uncommitted observation to a receipt.
func (l *Log) NotebookMessages(ctx context.Context) ([]api.Item, error) {
	db, err := sql.Open("sqlite", sqliteDatabaseURI(l.path, "ro"))
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT body FROM messages WHERE CAST(body AS TEXT) LIKE ?`, "%"+notebook.DeliveryPrefix+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []api.Item
	for rows.Next() {
		var raw []byte
		var item api.Item
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := decodeItem(raw, &item); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

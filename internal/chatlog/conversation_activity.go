package chatlog

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
)

type HistoryFilter func(api.Item) bool

func conversationItem(item api.Item, exclude HistoryFilter) bool {
	return (item.Kind == "user" || item.Kind == "assistant") &&
		// The shared control handler records its own accepted receipts in
		// this namespace. They never represent an admitted model message.
		(item.Kind != "user" || item.ID != "control-input:"+item.RequestID) &&
		(item.RemoteCommand == nil || !*item.RemoteCommand) && item.QuestionReply == nil &&
		item.Task == nil && len(item.QuestionCards) == 0 && !strings.HasPrefix(item.ID, "worker-question:") &&
		(item.Kind != "assistant" || strings.TrimSpace(item.Text) != api.SilentReminder) &&
		(exclude == nil || !exclude(item))
}

// LastUser follows the human across providers. First and the message counts
// belong only to the requested durable chat owner. Zero cutoff skips counting.
type Activity struct {
	LastUser, First, OldestRecent time.Time
	Duplicate                     bool
	Prior, Recent                 int
	// Legacy and replayed Caelis bubbles may lack a terminal observation.
	// Only possible recent replies can make a decline less certain.
	AmbiguousRecent int
}

const activityOwner = `CASE WHEN json_valid(body) THEN json_extract(body,'$.chatSource') END`
const activityUser = `CASE WHEN json_valid(body) THEN json_extract(body,'$.kind') = 'user' ELSE 0 END`

// ConversationActivity includes committed rows outside the loaded chat page.
func (l *Log) ConversationActivity(ctx context.Context, request, owner string, cutoff time.Time, exclude HistoryFilter) (Activity, error) {
	// A background writer can already be flushing. Its transaction must
	// not extend the foreground activity budget or be interrupted by it.
	if err := lockwait.Lock(ctx, &l.flushMu); err != nil {
		return Activity{}, err
	}
	err := l.flushLocked(ctx)
	l.flushMu.Unlock()
	if err != nil {
		return Activity{}, err
	}
	db, err := l.open(ctx)
	if err != nil {
		return Activity{}, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Activity{}, err
	}
	defer tx.Rollback()
	if request != "" {
		var raw []byte
		err = tx.QueryRowContext(ctx, "SELECT body FROM messages WHERE id=?", "input:"+request).Scan(&raw)
		if err == nil {
			var item api.Item
			if err := decodeItem(raw, &item); err != nil {
				return Activity{}, err
			}
			if conversationItem(item, exclude) && settledInput(item.Status) {
				return Activity{Duplicate: true}, nil
			}
		} else if err != sql.ErrNoRows {
			return Activity{}, err
		}
	}

	var a Activity
	latest := `SELECT body FROM messages WHERE ` + activityUser + ` ORDER BY ` + archiveTime("body") + ` DESC, rowid DESC`
	err = readActivity(ctx, tx, latest, nil, request, exclude, func(item api.Item) bool {
		a.LastUser = time.UnixMicro(item.SeenAt)
		return false
	})
	if err != nil || owner == "" {
		return a, err
	}
	// Steers count as distinct inputs. Only the last reply after the last
	// human input can contribute, and a proven reply supersedes legacy rows.
	type reply struct{ final, unmarked int64 }
	replies := make(map[string]reply)
	caelis := api.IsCaelisChatOwner(owner)
	count := func(at int64, ambiguous bool) {
		seen := time.UnixMicro(at)
		if seen.Before(cutoff) {
			if !ambiguous {
				a.Prior++
			}
			return
		}
		if ambiguous {
			a.AmbiguousRecent++
		} else {
			a.Recent++
		}
		if a.OldestRecent.IsZero() || seen.Before(a.OldestRecent) {
			a.OldestRecent = seen
		}
	}
	history := `SELECT body FROM messages WHERE ` + activityOwner + `=? ORDER BY ` + archiveTime("body") + `, rowid`
	err = readActivity(ctx, tx, history, []any{owner}, request, exclude, func(item api.Item) bool {
		if item.Kind == "user" {
			if a.First.IsZero() {
				a.First = time.UnixMicro(item.SeenAt)
				if cutoff.IsZero() {
					return false
				}
			}
			count(item.SeenAt, false)
			if item.TurnKey != "" {
				replies[item.TurnKey] = reply{}
			}
		} else if r, human := replies[item.TurnKey]; human && item.Status == "completed" {
			switch {
			case item.WorkerPhase == "final_answer" || item.WorkerPhase == "" && !caelis:
				r.final = item.SeenAt
			case item.WorkerPhase == "":
				r.unmarked = item.SeenAt
			}
			replies[item.TurnKey] = r
		}
		return true
	})
	for _, r := range replies {
		if r.final > 0 {
			count(r.final, false)
		} else if r.unmarked > 0 {
			count(r.unmarked, true)
		}
	}
	return a, err
}

func readActivity(ctx context.Context, tx *sql.Tx, query string, args []any, request string, exclude HistoryFilter, visit func(api.Item) bool) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		var item api.Item
		if err := decodeItem(raw, &item); err != nil {
			return err
		}
		if item.SeenAt <= 0 || item.Status != "accepted" && item.Status != "completed" ||
			request != "" && item.RequestID == request || !conversationItem(item, exclude) ||
			strings.TrimSpace(item.Text) == "" && len(item.Artifacts) == 0 && item.Media == nil && item.Screen == nil {
			continue
		}
		if !visit(item) {
			break
		}
	}
	return rows.Err()
}

// The channel's incoming receipt precedes Runtime admission. Native receipts
// (including an uncertain original attempt) preserve request identity on retry.
func settledInput(status string) bool {
	switch status {
	case "accepted", "completed", "unknown", "rejected":
		return true
	}
	return false
}

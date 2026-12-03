package chatlog

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestCaelisReplayRepairsLegacyCopiesAcrossTwoRestarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE messages(id TEXT PRIMARY KEY, body BLOB NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	insert := func(item api.Item) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO messages VALUES(?,?)`, key(item), encodeItem(item)); err != nil {
			t.Fatal(err)
		}
	}
	turn := "turn-10000000-0000-4000-8000-000000000001"
	first := time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC).UnixMicro()
	original := api.Item{ID: turn + "/assistant", TurnKey: turn, Kind: "assistant", Status: "completed", Text: "sanitized reply", SeenAt: first}
	insert(original)
	var aliases []string
	for i, old := range []string{"old-host-owner-one", "old-host-owner-two", "old-host-owner-three"} {
		duplicate := original
		duplicate.ChatOwner = old
		duplicate.ID = api.ChatID(old, original.ID)
		duplicate.SeenAt = time.Date(2026, 11, 30, 12+i*8, 0, 0, 0, time.UTC).UnixMicro()
		insert(duplicate)
		aliases = append(aliases, duplicate.ID)
	}
	quote := api.Item{ID: "outgoing:quote", RequestID: "quote", Kind: "user", Text: "saved quote", Status: "completed", SeenAt: first + 1,
		Quoted: &api.QuotedMessage{LocalID: aliases[2], Role: "assistant", Text: original.Text}}
	insert(quote)
	// Force the old reply beyond the initial page, as on a long-lived installation.
	for i := range pageSize + 3 {
		insert(api.Item{ID: fmt.Sprintf("ordinary-%d", i), Kind: "assistant", Text: "other history", Status: "completed", SeenAt: first + 10 + int64(i)})
	}
	archive := &historyArchive{root: filepath.Join(filepath.Dir(path), "isolated-history"), location: time.UTC}
	if err := archive.sync(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	november := archive.path(localArchiveDay(time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)))
	december := archive.path(localArchiveDay(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)))
	awaitArchive(t, november, original.Text)
	awaitArchive(t, december, original.Text)

	owner := api.CaelisChatOwner("store", "principal", "original-session")
	replay := original
	replay.ChatOwner, replay.ID = owner, api.ChatID(owner, original.ID)
	replay.SeenAt = 0
	otherSession := replay
	otherSession.ChatOwner = api.CaelisChatOwner("store", "principal", "other-session")
	otherSession.ID = api.ChatID(otherSession.ChatOwner, original.ID)
	otherSession.SeenAt = first + 10_000
	newReply := replay
	newReply.TurnKey = "turn-dcba125d-6015-4d22-b2c8-15ec9484533e"
	newReply.ID = api.ChatID(owner, newReply.TurnKey+"/assistant")
	newReply.SeenAt = first + 20_000

	for restart := 1; restart <= 2; restart++ {
		t.Logf("isolated restart %d: replay original, identical text in another Session and fresh Turn", restart)
		l := Open(path)
		t.Cleanup(l.Close)
		l.Observe([]api.Item{replay, otherSession, newReply})
		if err := l.flush(t.Context()); err != nil {
			t.Fatal(err)
		}
		visible, more := l.Snapshot()
		if !more {
			t.Fatal("expected earlier history")
		}
		for _, item := range visible {
			if item.ID == original.ID {
				t.Fatal("old reply was appended to the visible tail")
			}
		}
		for _, id := range append(append([]string{original.ID, replay.ID}, aliases...), quote.Quoted.LocalID) {
			got, err := l.Find(t.Context(), id)
			if err != nil || got.ID != original.ID || got.SeenAt != first || got.ChatOwner != owner {
				t.Fatalf("original ID, time or owner changed via reference %q: %+v %v", id, got, err)
			}
		}
		if err := l.LoadEarlier(t.Context()); err != nil {
			t.Fatal(err)
		}
		items, _ := l.Snapshot()
		var sameText int
		for _, item := range items {
			if item.Text == original.Text {
				sameText++
			}
			if item.RequestID == quote.RequestID && (item.Quoted == nil || item.Quoted.LocalID != quote.Quoted.LocalID) {
				t.Fatal("saved quote changed")
			}
		}
		if sameText != 3 {
			t.Fatalf("want exactly the original, other Session, and fresh Turn, got %d", sameText)
		}
		l.Close()
		if err := archive.sync(t.Context(), db); err != nil {
			t.Fatal(err)
		}
		for _, day := range []string{november, december} {
			body, err := os.ReadFile(day)
			if err != nil && !os.IsNotExist(err) || strings.Contains(string(body), original.Text) {
				t.Fatalf("duplicate survives in an affected archive day: %s", day)
			}
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCaelisReplayKeepsEvictedUserInOriginalPosition(t *testing.T) {
	const turn = "turn-10000000-0000-4000-8000-000000000002"
	const request = "original-request"
	const body = "synthetic input"
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).UnixMicro()
	owner := api.CaelisChatOwner("store", "principal", "original-session")
	native := api.Item{ID: api.ChatID(owner, turn+"/user"), RequestID: request, TurnKey: turn, Kind: "user", Text: body, Status: "completed", ChatOwner: owner}
	for _, damaged := range []bool{false, true} {
		t.Run(fmt.Sprintf("previouslyDamaged=%v", damaged), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "chat.sqlite")
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = db.Exec(`CREATE TABLE messages(id TEXT PRIMARY KEY, body BLOB NOT NULL)`); err != nil {
				t.Fatal(err)
			}
			original := native
			original.ID, original.ChatOwner, original.SeenAt = "outgoing:"+request, "", at
			original.Quoted = &api.QuotedMessage{LocalID: "earlier-reply", Role: "assistant", Text: "synthetic quote"}
			replay := native
			if damaged {
				original.ID, original.ChatOwner, original.SeenAt = native.ID, owner, at+86_400_000_000
				replay.SeenAt = at
			}
			insert := func(item api.Item) {
				t.Helper()
				if _, err := db.Exec(`INSERT INTO messages VALUES(?,?)`, key(item), encodeItem(item)); err != nil {
					t.Fatal(err)
				}
			}
			insert(api.Item{ID: original.Quoted.LocalID, Kind: "assistant", Text: original.Quoted.Text, SeenAt: at - 1})
			insert(original)
			for i := range pageSize + 2 {
				insert(api.Item{ID: fmt.Sprintf("later-%d", i), Kind: "assistant", Text: "later", SeenAt: at + 1 + int64(i)})
			}
			if damaged {
				// The affected release initializes this table before the bad replay.
				if _, err := db.Exec(`CREATE TABLE caelis_chat_replay(native TEXT PRIMARY KEY, message TEXT NOT NULL)`); err != nil {
					t.Fatal(err)
				}
			}
			otherOwner := api.CaelisChatOwner("store", "principal", "another-session")
			newInput := replay
			newInput.TurnKey, newInput.RequestID, newInput.SeenAt = "turn-10000000-0000-4000-8000-000000000003", "new-request", at+2*86_400_000_000
			newInput.ID = api.ChatID(owner, newInput.TurnKey+"/user")
			otherInput := newInput
			otherInput.ID, otherInput.TurnKey, otherInput.RequestID, otherInput.ChatOwner = api.ChatID(otherOwner, turn+"/user"), turn, "other-request", otherOwner
			archive := &historyArchive{root: filepath.Join(filepath.Dir(path), "isolated-history"), location: time.UTC}
			originalDay := archive.path(localArchiveDay(time.UnixMicro(at).UTC()))
			damagedDay := archive.path(localArchiveDay(time.UnixMicro(at).UTC().AddDate(0, 0, 1)))
			if err := archive.sync(t.Context(), db); err != nil {
				t.Fatal(err)
			}
			if damaged {
				awaitArchive(t, damagedDay, body)
			}
			for restart := 0; restart < 3; restart++ {
				l := Open(path)
				t.Cleanup(l.Close)
				for range 2 {
					l.Observe([]api.Item{replay, newInput, otherInput})
					if err := l.flush(t.Context()); err != nil {
						t.Fatal(err)
					}
					visible, more := l.Snapshot()
					if !more {
						t.Fatal("expected older page")
					}
					for _, item := range visible {
						if item.RequestID == request {
							t.Fatalf("restart %d: replay appeared at the visible tail: %s at %d", restart, item.ID, item.SeenAt)
						}
					}
				}
				found, err := l.Find(t.Context(), "outgoing:"+request)
				if err != nil || found.ID != original.ID || found.SeenAt != at || found.ChatOwner != owner || found.Quoted == nil || *found.Quoted != *original.Quoted {
					t.Fatalf("restart %d: original reference, time, owner or quote changed: %+v %v", restart, found, err)
				}
				if err := l.LoadEarlier(t.Context()); err != nil {
					t.Fatal(err)
				}
				items, _ := l.Snapshot()
				if len(items) != pageSize+6 || items[1].ID != original.ID || items[len(items)-2].RequestID != newInput.RequestID || items[len(items)-1].RequestID != otherInput.RequestID {
					t.Fatalf("restart %d: expected original position and exactly two separate new inputs, got %d rows", restart, len(items))
				}
				l.Close()
				if err := archive.sync(t.Context(), db); err != nil {
					t.Fatal(err)
				}
				awaitArchive(t, originalDay, "user: "+body)
				if _, err := os.Stat(damagedDay); !os.IsNotExist(err) {
					t.Fatalf("restart %d: wrong archive day still exists: %v", restart, err)
				}
			}
		})
	}
}

// Package chatlog owns the Bot's IM transcript. Chat reads and older-page loads
// use this database; observed current Runtime output can update it. Tool output
// is never stored here; only a tool's projected file and media handles are visible.
// Disk errors retain the live cache;
// the writer retries independently of input, approval and connection control.
package chatlog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	_ "modernc.org/sqlite"
)

const pageSize = 200

type Log struct {
	chatLinkRepairs  map[string]api.Item
	caelisReplay     map[string]legacyChatItem
	caelisAliases    map[string]string
	startupChat      []api.Item
	startupIndex     map[string]int
	offPage          map[string]api.Item
	mu               sync.Mutex
	flushMu          sync.Mutex
	path             string
	items            []api.Item
	dirty            map[string]api.Item
	questionOutcomes map[string]questionOutcome
	pendingInputs    map[string]api.Item
	pendingOrder     []string
	loaded           bool
	earlier          bool
	before           int64
	ctx              context.Context
	cancel           context.CancelFunc
	done             chan struct{}
	wake             chan struct{}
	issue            error
	revision         uint64
	closeOnce        sync.Once
	projectionOnce   sync.Once
	projection       sync.WaitGroup
	archiveStartup   chan struct{}
	archiveIssue     atomic.Bool
	visibleLimit     int
}

func Open(path string) *Log {
	ctx, cancel := context.WithCancel(context.Background())
	l := &Log{path: path, dirty: map[string]api.Item{}, pendingInputs: map[string]api.Item{}, startupIndex: map[string]int{}, offPage: map[string]api.Item{}, visibleLimit: pageSize, ctx: ctx, cancel: cancel, done: make(chan struct{}), wake: make(chan struct{}, 1), archiveStartup: make(chan struct{})}
	go l.run(ctx)
	return l
}

func key(i api.Item) string {
	if i.Kind == "user" && i.RequestID != "" {
		return "input:" + i.RequestID
	}
	return i.ID
}
func visibleItem(i api.Item) bool {
	return i.ID != "" && (i.Kind == "user" || i.Kind == "assistant" || i.Kind == "controlNotice" || i.Kind == "approvalNotice" || i.HasToolResult())
}
func copyItem(i api.Item) api.Item {
	i.Details = ""
	i.Activity = nil
	i.Artifacts = append([]api.Artifact(nil), i.Artifacts...)
	i.Links = append([]api.ChatLink(nil), i.Links...)
	for n := range i.Links {
		if i.Links[n].Image != nil {
			image := *i.Links[n].Image
			i.Links[n].Image = &image
		}
	}
	if i.Quoted != nil {
		q := *i.Quoted
		i.Quoted = &q
	}
	if i.Task != nil {
		task := *i.Task
		i.Task = &task
	}
	i.QuestionCards = append([]api.QuestionCard(nil), i.QuestionCards...)
	if i.QuestionReply != nil {
		reply := *i.QuestionReply
		i.QuestionReply = &reply
	}
	for n := range i.QuestionCards {
		i.QuestionCards[n].Options = append([]string(nil), i.QuestionCards[n].Options...)
	}
	if i.Screen != nil {
		screen := *i.Screen
		screen.Images = append([]api.ScreenImage(nil), screen.Images...)
		i.Screen = &screen
	}
	if i.Media != nil {
		media := *i.Media
		media.Images = append([]api.MediaImage(nil), media.Images...)
		i.Media = &media
	}
	return i
}
func (l *Log) Observe(items []api.Item) {
	if l == nil {
		return
	}
	l.mu.Lock()
	var ready []api.Item
	for _, item := range items {
		if !visibleItem(item) {
			continue
		}
		item = copyItem(item)
		if api.IsCaelisChatOwner(item.ChatOwner) {
			if l.caelisReplay == nil {
				if index, exists := l.startupIndex[key(item)]; exists {
					l.startupChat[index] = mergeObservedItem(item, l.startupChat[index])
				} else {
					l.startupIndex[key(item)] = len(l.startupChat)
					l.startupChat = append(l.startupChat, item)
				}
				continue
			}
			item = l.bindCaelisReplay(item)
		}
		ready = append(ready, item)
	}
	if len(ready) > 0 {
		l.observeBatchLocked(ready)
	}
	pending := len(l.pendingInputs) > 0 || len(l.startupChat) > 0
	l.mu.Unlock()
	if pending {
		select {
		case l.wake <- struct{}{}:
		default:
		}
	}
}

func (l *Log) existingItemLocked(item api.Item) (api.Item, bool) {
	k := key(item)
	if waiting, ok := l.pendingInputs[k]; ok {
		return waiting, true
	}
	for _, old := range l.items {
		if key(old) == k || old.ChatOwner != "" && old.ChatOwner == item.ChatOwner && api.ChatID(old.ChatOwner, old.ID) == item.ID {
			return old, true
		}
	}
	return api.Item{}, false
}

// observeBatchLocked preserves the authoritative relative order of items within
// an observed snapshot batch and within a turn. Untimed progress items are never
// stamped after a timed later item in the same batch, and a coarse/skewed later
// timestamp (such as second-level Codex CompletedAt) never pulls a new item
// ahead of earlier items in the same turn or same second.
func (l *Log) observeBatchLocked(batch []api.Item) {
	existed := make([]bool, len(batch))
	effectiveSeen := make([]int64, len(batch))
	keys := make([]string, len(batch))
	for i, item := range batch {
		keys[i] = key(item)
		if old, ok := l.existingItemLocked(item); ok {
			existed[i] = true
			effectiveSeen[i] = mergeObservedItem(item, old).SeenAt
		} else {
			effectiveSeen[i] = item.SeenAt
		}
	}
	now := time.Now().UnixMicro()
	for i := range batch {
		item := &batch[i]
		if existed[i] || item.Kind == "controlNotice" {
			l.observeLocked(*item, true)
			continue
		}
		afterKeys := make(map[string]bool, len(batch)-i-1)
		var capAt int64
		capStrict := false
		for j := i + 1; j < len(batch); j++ {
			if keys[j] == keys[i] {
				continue
			}
			afterKeys[keys[j]] = true
			if batch[j].Kind == "controlNotice" || batch[j].ChatOwner != item.ChatOwner {
				continue
			}
			later := effectiveSeen[j]
			if later <= 0 {
				continue
			}
			if capAt == 0 || later < capAt {
				capAt = later
				capStrict = existed[j]
			} else if later == capAt && existed[j] {
				capStrict = true
			}
		}

		var floor int64
		considerFloor := func(prev api.Item, prevSeen int64) {
			if prev.Kind == "controlNotice" || prev.ChatOwner != item.ChatOwner || prevSeen <= floor {
				return
			}
			sameTurn := item.TurnKey != "" && prev.TurnKey == item.TurnKey
			sameCoarseSecond := (item.Kind == "assistant" || item.Kind == "tool") &&
				item.SeenAt > 0 && item.SeenAt%1_000_000 == 0 && prevSeen/1_000_000 == item.SeenAt/1_000_000
			sameCappedSecond := item.SeenAt == 0 && capAt > 0 && capAt%1_000_000 == 0 && prevSeen/1_000_000 == capAt/1_000_000
			if sameTurn || sameCoarseSecond || sameCappedSecond {
				floor = prevSeen
			}
		}
		for j := 0; j < i; j++ {
			considerFloor(batch[j], effectiveSeen[j])
		}
		if item.Kind == "assistant" || item.Kind == "tool" {
			for _, old := range l.items {
				if afterKeys[key(old)] || (old.ChatOwner != "" && afterKeys[api.ChatID(old.ChatOwner, old.ID)]) {
					continue
				}
				if waiting, ok := l.pendingInputs[key(old)]; ok {
					considerFloor(waiting, waiting.SeenAt)
				} else {
					considerFloor(old, old.SeenAt)
				}
			}
		}

		seenAt := item.SeenAt
		if seenAt == 0 {
			seenAt = now
			if capAt > 0 {
				upper := capAt
				if capStrict && upper > 1 && upper-1 >= floor {
					upper--
				}
				if seenAt > upper {
					seenAt = upper
				}
			}
			if seenAt < floor {
				seenAt = floor
			}
		} else {
			if capAt > 0 && capStrict && seenAt >= capAt && capAt > 1 && capAt-1 >= floor {
				seenAt = capAt - 1
			}
			if seenAt < floor {
				seenAt = floor
			}
		}
		item.SeenAt = seenAt
		effectiveSeen[i] = seenAt
		l.observeLocked(*item, true)
	}
}

// Native items and request IDs may already exist outside the visible page. The writer reads
// their original display before publishing a native echo or a stale reply.
func (l *Log) observeLocked(item api.Item, lookup bool) {
	if previous, waiting := l.pendingInputs[key(item)]; lookup && waiting {
		l.pendingInputs[key(item)] = mergeObservedItem(item, previous)
		return
	}
	if outcome, ok := l.questionOutcomes[item.RequestID]; ok {
		applyQuestionOutcome(&item, outcome)
	}
	found := false
	for n, old := range l.items {
		if key(old) != key(item) {
			if old.ChatOwner == "" || old.ChatOwner != item.ChatOwner || api.ChatID(old.ChatOwner, old.ID) != item.ID {
				continue
			}
			// A repaired legacy row retains its display ID and SQLite position.
			item.ID = old.ID
		}
		found = true
		if _, waiting := l.pendingInputs[key(item)]; !waiting {
			item = mergeObservedItem(item, old)
		}
		if same(old, item) {
			break
		}
		l.items[n] = item
		l.dirty[key(item)] = item
		l.revision++
		break
	}
	if !found {
		if lookup && (l.earlier || api.IsCaelisChatOwner(item.ChatOwner) || item.Kind == "user" && item.RequestID != "" || item.Kind == "approvalNotice") {
			k := key(item)
			l.pendingOrder = append(l.pendingOrder, k)
			if item.SeenAt == 0 {
				item.SeenAt = time.Now().UnixMicro()
			}
			l.pendingInputs[k] = item
			// Reserve observation order without publishing the unchecked body.
			l.items = append(l.items, api.Item{ID: item.ID, Kind: item.Kind, RequestID: item.RequestID, SeenAt: item.SeenAt, ChatOwner: item.ChatOwner})
			return
		}
		if item.SeenAt == 0 && item.Kind != "controlNotice" {
			item.SeenAt = time.Now().UnixMicro()
		}
		l.items = append(l.items, item)
		l.dirty[key(item)] = item
		l.revision++
	}
}

func mergeObservedItem(item, old api.Item) api.Item {
	if item.Kind == "approvalNotice" {
		item.SeenAt = old.SeenAt
		item.InteractionAfter = old.InteractionAfter
		settled := old.Status == "resolved" || old.Text == "question" && old.Status == "answered"
		if settled || item.Text == "" || old.Text == "form" {
			item.Text = old.Text
			if settled {
				item.Status = old.Status
			}
		}
	}
	if item.ChatOwner == "" {
		item.ChatOwner = old.ChatOwner
	}
	item.ChatHistoryOnly = item.ChatHistoryOnly || old.ChatHistoryOnly
	if api.IsCaelisChatOwner(item.ChatOwner) {
		preserveCaelisDisplay(&item, old)
		// A bounded reconnect or an older page can recover the text without
		// the successful lifecycle. The IM may be its only surviving witness.
		if item.Kind == "assistant" && old.Kind == "assistant" && item.ChatOwner == old.ChatOwner &&
			item.ID == old.ID && item.TurnKey != "" && item.TurnKey == old.TurnKey &&
			old.Status == "completed" && old.WorkerPhase == "final_answer" {
			item.WorkerPhase = old.WorkerPhase
		}
	}
	if item.Kind == "assistant" && (old.Status == "completed" || old.Status == "incomplete") && item.Status == "inProgress" {
		old.ChatOwner = item.ChatOwner
		return old // A late partial frame cannot reopen a settled bubble.
	}
	if item.Kind == "assistant" && item.ChatText == "" && (item.Text == old.Text || item.Text == old.ChatText) {
		item.ChatText, item.Links = old.ChatText, old.Links
	}
	// Native bindings omit host-only image openers. Re-observing an unchanged
	// message after restart can fill a missing presentation. An explicit
	// unavailable image must not inherit a stale path-only preview.
	if item.Kind == "assistant" && item.ChatOwner == old.ChatOwner && item.ChatText != "" && item.ChatText == old.ChatText {
		for i, link := range item.Links {
			if link.Image == nil && i < len(old.Links) && old.Links[i].Destination == link.Destination {
				if image := old.Links[i].Image; image != nil && !image.Unavailable {
					item.Links[i].Image = image
				}
			}
		}
	}
	if item.BeforeItem == "" {
		item.BeforeItem = old.BeforeItem
	}
	if item.Kind == "user" {
		if (item.Status == "received" || item.Status == "sending") && settledInput(old.Status) {
			return old
		}
		// A later refusal or lost response cannot undo native acceptance.
		if (old.Status == "accepted" || old.Status == "completed") && (item.Status == "rejected" || item.Status == "unknown") {
			return old
		}
		// An outgoing receipt may arrive after its native echo. Keep the
		// original turn association for the reply in the same conversation.
		if item.TurnKey == "" && item.ChatOwner == old.ChatOwner {
			item.TurnKey = old.TurnKey
		}
		preserveQuestionReply(&item, old)
		if item.RemoteCommand == nil {
			item.RemoteCommand = old.RemoteCommand
		}
		nativeEcho := !strings.HasPrefix(item.ID, "outgoing:") && !strings.HasPrefix(item.ID, "channel-input:") && !strings.HasPrefix(item.ID, "control-input:")
		if nativeEcho && old.Text != "" {
			item.Text = old.Text
		}
		item.ID = old.ID
		if item.Media == nil {
			item.Media = old.Media
		}
		if item.Quoted == nil {
			item.Quoted = old.Quoted
		}
	}
	// Preserve the established first-seen timestamp once recorded. Only a
	// canonical Caelis user-input replay may recover an earlier occurrence time
	// for a previously displaced user row (0.28.1 repair). Assistant and tool
	// replays (including coarse second-level Codex summary timestamps) must
	// never pull an existing row backwards ahead of earlier progress or inputs.
	if old.SeenAt == 0 || item.SeenAt == 0 || old.SeenAt <= item.SeenAt ||
		!(item.Kind == "user" && api.IsCaelisChatOwner(item.ChatOwner)) {
		item.SeenAt = old.SeenAt
	}
	return item
}
func same(a, b api.Item) bool {
	x, y := encodeItem(a), encodeItem(b)
	return string(x) == string(y)
}
func (l *Log) Snapshot() ([]api.Item, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]api.Item, 0, len(l.items))
	for _, i := range l.items {
		if _, waiting := l.pendingInputs[key(i)]; !waiting {
			out = append(out, copyItem(i))
		}
	}
	return out, l.earlier
}

// ReconcileTaskStarts updates visible start cards in their original positions.
// Earlier pages use the same path when their cards are loaded.
func (l *Log) ReconcileTaskStarts(outcome func(string) string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for n, item := range l.items {
		if item.Task == nil || item.ID != "task-start:"+item.Task.ID ||
			(item.Task.Status != "unknown" && item.Task.Status != "sending" && !strings.HasPrefix(item.Text, "Worker 状态待确认：")) {
			continue
		}
		task := *item.Task
		switch outcome(task.ID) {
		case "accepted", "sent":
			if task.Status == "unknown" || task.Status == "sending" {
				task.Status = "running"
			}
		case "rejected", "conflicted":
			task.Status = "failed"
		case "pending":
			task.Status = "sending"
		case "unknown":
			task.Status = "unknown"
		default:
			continue
		}
		if task.Status == item.Task.Status && task.Title == item.Text {
			continue
		}
		item.Task, item.Text = &task, task.Title
		l.items[n] = item
		l.dirty[key(item)] = item
		l.revision++
	}
}
func (l *Log) Revision() uint64 { l.mu.Lock(); defer l.mu.Unlock(); return l.revision }
func (l *Log) Close() {
	if l != nil {
		l.closeOnce.Do(func() { l.cancel(); <-l.done; l.projection.Wait() })
	}
}
func (l *Log) open(ctx context.Context) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(l.path), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", l.path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, `PRAGMA busy_timeout=1500; CREATE TABLE IF NOT EXISTS messages (id TEXT PRIMARY KEY, body BLOB NOT NULL); CREATE TABLE IF NOT EXISTS chat_message_aliases (id TEXT PRIMARY KEY, message TEXT NOT NULL, source TEXT NOT NULL DEFAULT '');`); err != nil {
		db.Close()
		return nil, err
	}
	_ = os.Chmod(l.path, 0600)
	return db, nil
}
func (l *Log) load(ctx context.Context, db *sql.DB, before int64) error {
	rows, err := db.QueryContext(ctx, `SELECT rowid,body FROM messages WHERE (?=0 OR rowid<?) ORDER BY rowid DESC LIMIT ?`, before, before, pageSize+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	var older []api.Item
	var positions []int64
	earliest := before
	for rows.Next() {
		var pos int64
		var b []byte
		if err = rows.Scan(&pos, &b); err != nil {
			return err
		}
		var item api.Item
		if decodeItem(b, &item) != nil || !visibleItem(item) {
			continue
		}
		older = append(older, copyItem(item))
		positions = append(positions, pos)
		earliest = pos
	}
	if err = rows.Err(); err != nil {
		return err
	}
	more := len(older) > pageSize
	if more {
		older = older[:pageSize]
	}
	if len(older) > 0 {
		earliest = positions[len(older)-1]
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	known := map[string]int{}
	for n, i := range l.items {
		known[key(i)] = n
	}
	prefix := make([]api.Item, 0, len(older))
	placed := make(map[string]bool, len(older))
	for n := len(older) - 1; n >= 0; n-- {
		previous := older[n]
		if pos, exists := known[key(previous)]; exists {
			if _, waiting := l.pendingInputs[key(previous)]; waiting {
				prefix = append(prefix, l.items[pos])
				placed[key(previous)] = true
				continue // The point read merges the complete original row.
			}
			// An observed current item may arrive before the disk cache loads.
			// Keep its original presentation position. For user input, the
			// persisted body and quote are the visible source of truth; the
			// native echo may contain a model-only reference wrapper.
			changed := false
			if previous.Kind == "user" {
				if preserveQuestionReply(&l.items[pos], previous) {
					changed = true
				}
				if l.items[pos].ID != previous.ID {
					l.items[pos].ID = previous.ID
					changed = true
				}
				if previous.Text != "" && l.items[pos].Text != previous.Text && (l.items[pos].QuestionReply == nil || previous.QuestionReply != nil) {
					l.items[pos].Text = previous.Text
					changed = true
				}
				if l.items[pos].Quoted == nil && previous.Quoted != nil {
					l.items[pos].Quoted = previous.Quoted
					changed = true
				}
				if l.items[pos].Media == nil && previous.Media != nil {
					l.items[pos].Media = previous.Media
					changed = true
				}
			}
			if l.items[pos].BeforeItem == "" && previous.BeforeItem != "" {
				l.items[pos].BeforeItem = previous.BeforeItem
				changed = true
			}
			if l.items[pos].SeenAt != previous.SeenAt {
				l.items[pos].SeenAt = previous.SeenAt
				changed = true
			}
			if changed {
				l.dirty[key(previous)] = l.items[pos]
				l.revision++
			}
			prefix = append(prefix, l.items[pos])
			placed[key(previous)] = true
		} else {
			prefix = append(prefix, previous)
		}
	}
	for _, item := range l.items {
		if !placed[key(item)] {
			prefix = append(prefix, item)
		}
	}
	l.items = prefix
	l.repairAssistantLinksLocked()
	l.before = earliest
	l.earlier = more
	for n := range l.items {
		if outcome, ok := l.questionOutcomes[l.items[n].RequestID]; ok {
			applyQuestionOutcome(&l.items[n], outcome)
		}
	}
	l.loaded = true
	l.revision++
	return nil
}
func (l *Log) LoadEarlier(ctx context.Context) error {
	l.flushMu.Lock()
	defer l.flushMu.Unlock()
	l.mu.Lock()
	before, more := l.before, l.earlier
	l.mu.Unlock()
	if !more {
		return nil
	}
	l.mu.Lock()
	l.visibleLimit += pageSize
	l.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	db, err := l.open(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	return l.load(ctx, db, before)
}
func (l *Log) flush(ctx context.Context) error {
	l.flushMu.Lock()
	defer l.flushMu.Unlock()
	return l.flushLocked(ctx)
}

func (l *Log) flushLocked(ctx context.Context) error {
	l.mu.Lock()
	loaded, empty := l.loaded, len(l.dirty) == 0 && len(l.questionOutcomes) == 0 && len(l.pendingInputs) == 0
	l.mu.Unlock()
	if loaded && empty {
		return nil
	}
	db, err := l.open(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	if !loaded {
		replay, err := prepareCaelisReplay(ctx, db)
		if err != nil {
			return err
		}
		if err = l.load(ctx, db, 0); err != nil {
			return err
		}
		l.mu.Lock()
		l.caelisReplay = replay
		l.caelisAliases = map[string]string{}
		if len(l.startupChat) > 0 {
			replayed := make([]api.Item, len(l.startupChat))
			for i, item := range l.startupChat {
				replayed[i] = l.bindCaelisReplay(item)
			}
			l.startupChat = nil
			clear(l.startupIndex)
			l.observeBatchLocked(replayed)
		}
		l.mu.Unlock()
	}
	if err = l.resolvePendingInputs(ctx, db); err != nil {
		return err
	}
	l.mu.Lock()
	dirty := make(map[string]api.Item, len(l.dirty))
	aliases := make(map[string]string, len(l.caelisAliases))
	for k, v := range l.dirty {
		dirty[k] = v
		aliases[k] = l.caelisAliases[k]
	}
	l.mu.Unlock()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Preserve observed order, rather than map iteration, for newly accepted IM messages.
	l.mu.Lock()
	var order []api.Item
	for _, item := range l.items {
		if _, waiting := l.pendingInputs[key(item)]; waiting {
			break // The earlier reservation must reach SQLite first.
		}
		order = append(order, item)
	}
	for _, item := range l.offPage {
		order = append(order, item) // Updates to existing SQLite positions.
	}
	l.mu.Unlock()
	written := make(map[string]api.Item, len(dirty))
	for _, item := range order {
		k := key(item)
		value, ok := dirty[k]
		if !ok {
			continue
		}
		b := encodeItem(value)
		if _, err = tx.ExecContext(ctx, `INSERT INTO messages(id,body) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body`, k, b); err != nil {
			return err
		}
		if alias := aliases[k]; alias != "" && alias != value.ID {
			if _, err = tx.ExecContext(ctx, `INSERT INTO chat_message_aliases(id,message) VALUES(?,?) ON CONFLICT(id) DO NOTHING`, alias, k); err != nil {
				return err
			}
		}
		written[k] = value
	}
	l.mu.Lock()
	outcomes := make(map[string]questionOutcome, len(l.questionOutcomes))
	for k, v := range l.questionOutcomes {
		outcomes[k] = v
	}
	l.mu.Unlock()
	if err = persistQuestionOutcomes(ctx, tx, outcomes); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	l.mu.Lock()
	for k, v := range outcomes {
		if l.questionOutcomes[k] == v {
			// This input may have arrived after this flush's point reads. Its
			// original row is not persisted yet; the next flush still needs it.
			if _, waiting := l.pendingInputs["input:"+k]; waiting {
				continue
			}
			delete(l.questionOutcomes, k)
		}
	}
	for k, v := range written {
		if current, ok := l.dirty[k]; ok && same(current, v) {
			delete(l.dirty, k)
			delete(l.caelisAliases, k)
			delete(l.offPage, k)
		}
	}
	l.mu.Unlock()
	// Keep the default visible window small after persistence. Explicit local
	// history loading expands that window; Runtime history is never traversed.
	l.mu.Lock()
	if len(l.dirty) == 0 && len(l.pendingInputs) == 0 && len(l.items) > l.visibleLimit {
		l.items = append([]api.Item(nil), l.items[len(l.items)-l.visibleLimit:]...)
		l.earlier = true
		l.revision++
		first := key(l.items[0])
		l.mu.Unlock()
		var before int64
		if db.QueryRowContext(ctx, `SELECT rowid FROM messages WHERE id=?`, first).Scan(&before) == nil {
			l.mu.Lock()
			l.before = before
			l.mu.Unlock()
		}
	} else {
		l.mu.Unlock()
	}
	return nil
}

// A replay of an evicted row updates its original SQLite position without
// temporarily appending old content to the visible tail.
func (l *Log) updateEvictedCaelis(storageKey string, item, previous api.Item) {
	// Reconciliation may restore an outgoing display ID on the same input key.
	l.items = slices.DeleteFunc(l.items, func(row api.Item) bool { return key(row) == storageKey })
	if same(item, previous) {
		return
	}
	if l.offPage == nil {
		l.offPage = map[string]api.Item{}
	}
	l.dirty[storageKey], l.offPage[storageKey] = item, item
	l.revision++
}

func (l *Log) Status() error { l.mu.Lock(); defer l.mu.Unlock(); return l.issue }
func (l *Log) run(ctx context.Context) {
	defer close(l.done)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		work, stop := context.WithTimeout(context.Background(), 2*time.Second)
		err := l.flush(work)
		stop()
		var sqliteError interface{ Code() int }
		if errors.As(err, &sqliteError) && (sqliteError.Code()&255 == 11 || sqliteError.Code()&255 == 26) {
			// This database contains display messages only. Preserve corrupt bytes
			// for diagnosis and rebuild the cache; native identities/receipts stay
			// in their original owner journals and are never reset here.
			if os.Rename(l.path, l.path+fmt.Sprintf(".damaged-%d", time.Now().UnixNano())) == nil {
				l.mu.Lock()
				l.loaded = false
				l.caelisReplay = nil
				for _, i := range l.items {
					l.dirty[key(i)] = i
				}
				l.mu.Unlock()
			}
		}
		l.mu.Lock()
		l.issue = err
		l.mu.Unlock()
		select {
		case <-ctx.Done():
			work, stop := context.WithTimeout(context.Background(), 2*time.Second)
			_ = l.flush(work)
			stop()
			return
		case <-ticker.C:
		case <-l.wake:
		}
	}
}

package chatlog

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestCallbackTurnOrderSurvivesSummaryReplayAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	owner := "codex-owner-synthetic"
	turn := "turn-callback-1747"

	l := Open(path)
	// First: a batch where progress messages arrive untimed (SeenAt == 0) while
	// the final message already carries an earlier native timestamp (e.g.
	// Caelis canonical OccurredAt or Codex recovered CompletedAt).
	finalTime := time.Now().Add(-200 * time.Millisecond).Truncate(time.Microsecond).UnixMicro()
	p1 := api.Item{ID: api.ChatID(owner, "p1"), ChatOwner: owner, TurnKey: turn, Kind: "assistant", Status: "completed", Text: "进度一：核对发布流水线"}
	p2 := api.Item{ID: api.ChatID(owner, "p2"), ChatOwner: owner, TurnKey: turn, Kind: "assistant", Status: "completed", Text: "进度二：核对三平台制品"}
	final := api.Item{ID: api.ChatID(owner, "final"), ChatOwner: owner, TurnKey: turn, Kind: "assistant", Status: "completed", Text: "最终结果：版本已正式发布", SeenAt: finalTime}

	l.Observe([]api.Item{p1, p2, final})
	if err := l.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	items, _ := l.Snapshot()
	if len(items) != 3 {
		t.Fatalf("expected 3 items, got %d", len(items))
	}
	if items[0].ID != p1.ID || items[1].ID != p2.ID || items[2].ID != final.ID {
		t.Fatalf("unexpected batch order: %+v", items)
	}
	if items[0].SeenAt > items[1].SeenAt || items[1].SeenAt > items[2].SeenAt {
		t.Fatalf("untimed progress was stamped after final: p1=%d p2=%d final=%d", items[0].SeenAt, items[1].SeenAt, items[2].SeenAt)
	}
	origSeen := []int64{items[0].SeenAt, items[1].SeenAt, items[2].SeenAt}
	l.Close()

	// Reopen and simulate a coarse second-level summary replay containing only
	// the final message (as Codex itemsView=summary does on restart/reconnect).
	reopened := Open(path)
	defer reopened.Close()
	if err := reopened.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	summaryFinal := final
	summaryFinal.SeenAt = (origSeen[2] / 1_000_000) * 1_000_000
	if summaryFinal.SeenAt == origSeen[2] {
		summaryFinal.SeenAt -= 1_000_000
	}
	reopened.Observe([]api.Item{summaryFinal})
	// Late partial frame and duplicate replay must not disturb settled items.
	lateP1 := p1
	lateP1.Status = "inProgress"
	lateP1.Text = "进度一"
	reopened.Observe([]api.Item{lateP1, p1, p2, summaryFinal})
	if err := reopened.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	after, _ := reopened.Snapshot()
	if len(after) != 3 {
		t.Fatalf("duplicate or late replay changed item count: %+v", after)
	}
	for i := range 3 {
		if after[i].SeenAt != origSeen[i] {
			t.Fatalf("replay mutated established SeenAt[%d]: got %d, want %d", i, after[i].SeenAt, origSeen[i])
		}
	}
	if after[0].Text != p1.Text || after[0].Status != "completed" {
		t.Fatalf("late partial frame mutated settled progress: %+v", after[0])
	}
}

func TestNewFinalWithCoarseSecondTimestampDoesNotOvertakeSameTurnProgress(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	owner := "codex-owner-synthetic"
	turn := "turn-callback-same-second"
	// Pick a timestamp mid-second so truncating to whole seconds is strictly earlier.
	baseSec := time.Now().Truncate(time.Second)
	p1Time := baseSec.Add(400 * time.Millisecond).UnixMicro()
	p2Time := baseSec.Add(650 * time.Millisecond).UnixMicro()
	coarseFinal := baseSec.UnixMicro()

	l := Open(path)
	p1 := api.Item{ID: api.ChatID(owner, "p1"), ChatOwner: owner, TurnKey: turn, Kind: "assistant", Status: "completed", Text: "进度一", SeenAt: p1Time}
	p2 := api.Item{ID: api.ChatID(owner, "p2"), ChatOwner: owner, TurnKey: turn, Kind: "assistant", Status: "completed", Text: "进度二", SeenAt: p2Time}
	l.Observe([]api.Item{p1, p2})
	if err := l.flush(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Now a previously unseen final item arrives from a summary read with whole-second CompletedAt.
	final := api.Item{ID: api.ChatID(owner, "final"), ChatOwner: owner, TurnKey: turn, Kind: "assistant", Status: "completed", Text: "最终结论", SeenAt: coarseFinal}
	l.Observe([]api.Item{final})
	if err := l.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	items, _ := l.Snapshot()
	if len(items) != 3 {
		t.Fatalf("want 3 items, got %d", len(items))
	}
	if items[2].SeenAt < items[1].SeenAt {
		t.Fatalf("new final with coarse second timestamp fell before same-turn progress: p2=%d final=%d", items[1].SeenAt, items[2].SeenAt)
	}
	l.Close()
}

func TestLateProgressBeforePersistedFinalKeepsOrderAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	owner := "codex-owner-synthetic"
	turn := "turn-late-progress"
	finalTime := time.Now().Truncate(time.Microsecond).UnixMicro()
	p := api.Item{ID: api.ChatID(owner, "p1"), ChatOwner: owner, TurnKey: turn, Kind: "assistant", Status: "completed", Text: "迟到的进度"}
	final := api.Item{ID: api.ChatID(owner, "final"), ChatOwner: owner, TurnKey: turn, Kind: "assistant", Status: "completed", Text: "先被观测到的最终结果", SeenAt: finalTime}

	l := Open(path)
	l.Observe([]api.Item{final})
	if err := l.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Later full-turn observation supplies [p, final] in authoritative turn order.
	l.Observe([]api.Item{p, final})
	if err := l.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	l.Close()

	reopened := Open(path)
	defer reopened.Close()
	if err := reopened.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	items, _ := reopened.Snapshot()
	if len(items) != 2 {
		t.Fatalf("want 2 items, got %d", len(items))
	}
	slices.SortStableFunc(items, func(a, b api.Item) int {
		if a.SeenAt < b.SeenAt {
			return -1
		}
		if a.SeenAt > b.SeenAt {
			return 1
		}
		return 0
	})
	if items[0].ID != p.ID || items[1].ID != final.ID {
		t.Fatalf("late progress did not stay before persisted final after restart: %+v", items)
	}
}

func TestEvictedNonCaelisReplayPreservesPaginationOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	owner := "codex-owner-synthetic"
	base := time.Date(2026, 12, 8, 17, 0, 0, 0, time.UTC).UnixMicro()

	l := Open(path)
	oldProgress := api.Item{ID: api.ChatID(owner, "old-p"), ChatOwner: owner, TurnKey: "old-turn", Kind: "assistant", Status: "completed", Text: "早期回调进度", SeenAt: base + 100}
	oldFinal := api.Item{ID: api.ChatID(owner, "old-f"), ChatOwner: owner, TurnKey: "old-turn", Kind: "assistant", Status: "completed", Text: "早期回调最终", SeenAt: base + 200}
	batch := []api.Item{oldProgress, oldFinal}
	for i := range pageSize + 10 {
		batch = append(batch, api.Item{
			ID:        api.ChatID(owner, fmt.Sprintf("later-%d", i)),
			ChatOwner: owner,
			TurnKey:   fmt.Sprintf("later-turn-%d", i),
			Kind:      "assistant",
			Status:    "completed",
			Text:      fmt.Sprintf("后续消息 %d", i),
			SeenAt:    base + 1_000_000 + int64(i)*1000,
		})
	}
	l.Observe(batch)
	if err := l.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	l.Close()

	reopened := Open(path)
	defer reopened.Close()
	if err := reopened.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Replay evicted oldFinal with coarse second timestamp.
	evictedReplay := oldFinal
	evictedReplay.SeenAt = base
	reopened.Observe([]api.Item{evictedReplay})
	if err := reopened.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	page1, earlier := reopened.Snapshot()
	if !earlier {
		t.Fatal("expected earlier page")
	}
	for _, item := range page1 {
		if item.ID == oldFinal.ID {
			t.Fatalf("evicted replay leaked onto latest page: %+v", item)
		}
	}
	if err := reopened.LoadEarlier(t.Context()); err != nil {
		t.Fatal(err)
	}
	all, earlier := reopened.Snapshot()
	if earlier || len(all) != len(batch) {
		t.Fatalf("unexpected paginated count=%d earlier=%v", len(all), earlier)
	}
	if all[0].ID != oldProgress.ID || all[1].ID != oldFinal.ID || all[1].SeenAt != oldFinal.SeenAt {
		t.Fatalf("evicted turn order or SeenAt corrupted across pagination: [0]=%+v [1]=%+v", all[0], all[1])
	}
}

func TestCallbackTurnStraddlingPageBoundarySurvivesSummaryReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	owner := "codex-owner-synthetic"
	base := time.Date(2026, 12, 8, 17, 47, 0, 0, time.UTC)

	l := Open(path)
	var batch []api.Item
	// Put 5 earlier messages, then callback turn [p1, p2, final], then pageSize-2
	// later messages so p1 falls on the earlier page while p2 and final sit at
	// the start of the latest page.
	for i := range 5 {
		batch = append(batch, api.Item{
			ID:        api.ChatID(owner, fmt.Sprintf("pre-%d", i)),
			ChatOwner: owner,
			TurnKey:   fmt.Sprintf("pre-turn-%d", i),
			Kind:      "assistant",
			Status:    "completed",
			Text:      fmt.Sprintf("前置消息 %d", i),
			SeenAt:    base.Add(time.Duration(i) * time.Second).UnixMicro(),
		})
	}
	callbackAt := base.Add(10*time.Second + 650*time.Millisecond).UnixMicro()
	p1 := api.Item{ID: api.ChatID(owner, "cb-p1"), ChatOwner: owner, TurnKey: "cb-turn", Kind: "assistant", Status: "completed", Text: "跨页回调进度一", SeenAt: callbackAt}
	p2 := api.Item{ID: api.ChatID(owner, "cb-p2"), ChatOwner: owner, TurnKey: "cb-turn", Kind: "assistant", Status: "completed", Text: "跨页回调进度二", SeenAt: callbackAt + 1}
	final := api.Item{ID: api.ChatID(owner, "cb-final"), ChatOwner: owner, TurnKey: "cb-turn", Kind: "assistant", Status: "completed", Text: "跨页回调最终", SeenAt: callbackAt + 2}
	batch = append(batch, p1, p2, final)
	for i := range pageSize - 2 {
		batch = append(batch, api.Item{
			ID:        api.ChatID(owner, fmt.Sprintf("post-%d", i)),
			ChatOwner: owner,
			TurnKey:   fmt.Sprintf("post-turn-%d", i),
			Kind:      "assistant",
			Status:    "completed",
			Text:      fmt.Sprintf("后续消息 %d", i),
			SeenAt:    callbackAt + 1_000_000 + int64(i)*1000,
		})
	}
	l.Observe(batch)
	if err := l.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	l.Close()

	reopened := Open(path)
	defer reopened.Close()
	if err := reopened.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	summaryFinal := final
	summaryFinal.SeenAt = base.Add(10 * time.Second).UnixMicro()
	reopened.Observe([]api.Item{summaryFinal})
	if err := reopened.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := reopened.LoadEarlier(t.Context()); err != nil {
		t.Fatal(err)
	}
	all, earlier := reopened.Snapshot()
	if earlier || len(all) != len(batch) {
		t.Fatalf("unexpected count=%d earlier=%v", len(all), earlier)
	}
	slices.SortStableFunc(all, func(a, b api.Item) int {
		if a.SeenAt < b.SeenAt {
			return -1
		}
		if a.SeenAt > b.SeenAt {
			return 1
		}
		return 0
	})
	if all[5].ID != p1.ID || all[6].ID != p2.ID || all[7].ID != final.ID {
		t.Fatalf("straddling callback turn inverted after LoadEarlier: [5]=%+v [6]=%+v [7]=%+v", all[5], all[6], all[7])
	}
}

package tasks

import (
	"slices"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestTaskListPresentsOriginalCreationTimeWithoutInventingLegacyTime(t *testing.T) {
	f := newRuntime()
	m := openFixture(t, t.TempDir(), "codex", f)
	now := time.Date(2026, 10, 20, 1, 2, 3, 123000000, time.FixedZone("fixture", 3600))
	m.now = func() time.Time { return now }
	dated := start(t, m, "dated-original-request")
	legacy := start(t, m, "legacy-original-request")
	m.mu.Lock()
	m.state.Records[legacy.ID].CreatedAt = 0
	m.mu.Unlock()
	got := m.ListTasks()
	if len(got) != 2 || f.starts != 2 {
		t.Fatal("list changed original work", len(got), f.starts)
	}
	for _, task := range got {
		want := ""
		if task.ID == dated.ID {
			want = now.UTC().Format(time.RFC3339Nano)
		}
		if task.CreatedAt != want || task.Result != "" {
			t.Fatal("incorrect read-only presentation", task.ID, task.CreatedAt, want)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.Records[dated.ID].View.CreatedAt != "" || m.state.Records[legacy.ID].CreatedAt != 0 {
		t.Fatal("presentation mutated stored task")
	}
}

func TestTaskListUsesPersistedActivityInsteadOfWatchlistAge(t *testing.T) {
	f := newRuntime()
	root := t.TempDir()
	m := openFixture(t, root, "codex", f)
	base := time.Date(2026, 10, 20, 1, 0, 0, 0, time.UTC)
	now := base
	m.now = func() time.Time { return now }
	old := start(t, m, "old-task-request")
	legacy := start(t, m, "undated-task-request")
	m.state.Records[legacy.ID].CreatedAt = 0
	f.complete(legacy.ID)
	f.complete(old.ID)
	_ = m.ListTasks()

	now = base.Add(48 * time.Hour)
	newer := start(t, m, "newer-task-request")
	f.complete(newer.ID)
	want := func(where string, order []string, times map[string]time.Time) {
		t.Helper()
		got := m.ListTasks()
		ids := make([]string, 0, len(got))
		for _, task := range got {
			ids = append(ids, task.ID)
			at := ""
			if stamp, ok := times[task.ID]; ok {
				at = stamp.Format(time.RFC3339Nano)
			}
			if task.LastActivityAt != at {
				t.Fatalf("%s: task %s got activity %q, want %q", where, task.ID, task.LastActivityAt, at)
			}
		}
		if !slices.Equal(ids, order) {
			t.Fatalf("%s: got order %v, want %v", where, ids, order)
		}
	}
	want("legacy", []string{newer.ID, old.ID, legacy.ID}, map[string]time.Time{newer.ID: now, old.ID: base})

	// A dock operation writes CompletedAt, including on an undated legacy task.
	if _, err := m.PinTask(legacy.ID, true); err != nil {
		t.Fatal(err)
	}
	started := now.Add(time.Minute)
	now = started
	resumed, err := m.SendTask(t.Context(), api.TaskMessage{ID: old.ID, RequestID: "continue-old-task", Prompt: "Continue the original task."})
	if err != nil || resumed.Status != "working" {
		t.Fatal(resumed, err)
	}
	progress := started.Add(time.Hour)
	state := f.states[old.ID]
	state.LastActivityAt = progress.UnixMilli()
	f.states[old.ID] = state
	now = progress
	order := []string{old.ID, newer.ID, legacy.ID}
	want("progress on old task", order, map[string]time.Time{old.ID: progress, newer.ID: base.Add(48 * time.Hour)})

	ended := progress.Add(time.Minute)
	now = ended.Add(72 * time.Hour)
	state.LastActivityAt = ended.UnixMilli()
	state.Task.Status = "failed"
	f.states[old.ID] = state
	want("completion observed days later", order, map[string]time.Time{old.ID: ended, newer.ID: base.Add(48 * time.Hour)})

	state.LastActivityAt = 0 // Owner no longer supplies the time.
	f.states[old.ID] = state
	m = openFixture(t, root, "codex", f)
	m.now = func() time.Time { return now }
	want("reopen", order, map[string]time.Time{old.ID: ended, newer.ID: base.Add(48 * time.Hour)})
}

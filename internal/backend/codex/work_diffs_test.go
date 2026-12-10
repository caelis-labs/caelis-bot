package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

func TestWorkerDiffCountsOnlyCompleteNativeChanges(t *testing.T) {
	for _, tc := range []struct {
		name, kind, diff string
		stats            *api.WorkerDiffStats
	}{
		{"header and hunk contents", `{"type":"update"}`, "--- a\n+++ b\n@@ -1 +1,2 @@\n---old\n+++new\n+extra\n\\ No newline at end of file\n", &api.WorkerDiffStats{Added: 2, Removed: 1}},
		{"multiple hunks", `{"type":"update"}`, "@@ -1 +1 @@\n-a\n+b\n@@ -8,0 +9 @@\n+c\n", &api.WorkerDiffStats{Added: 2, Removed: 1}},
		{"legacy update", "", "@@ -1 +0,0 @@\n-deleted\n", &api.WorkerDiffStats{Removed: 1}},
		{"move", `{"type":"update","move_path":"/work/new.txt"}`, "@@ -1 +1 @@\n-a\n+b\n\n\nMoved to: /work/new.txt", &api.WorkerDiffStats{Added: 1, Removed: 1}},
		{"added file", `{"type":"add"}`, "a line\n\nlast", &api.WorkerDiffStats{Added: 3}},
		{"deleted file", `{"type":"delete"}`, "-a line\n", &api.WorkerDiffStats{Removed: 1}},
		{"missing", `{"type":"update"}`, "", nil},
		{"partial hunk", `{"type":"update"}`, "@@ -1 +1,2 @@\n-old\n+new\n", nil},
		{"binary", `{"type":"update"}`, "Binary files a and b differ\n", nil},
		{"unknown change type", `{"type":"future"}`, "@@ -1 +1 @@\n-a\n+b\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			change := nativeChange{Path: "file.txt", Diff: tc.diff, Kind: json.RawMessage(tc.kind)}
			got := workerFileDiffs([]nativeChange{change}, true)[0]
			if !reflect.DeepEqual(got.Stats, tc.stats) {
				t.Fatalf("stats = %+v, want %+v", got.Stats, tc.stats)
			}
			if active := workerFileDiffs([]nativeChange{change}, false)[0]; active.Stats != nil {
				t.Fatal("uncommitted edit has line counts")
			}
		})
	}
}

func TestWorkerFileActivitiesLiveAndHistory(t *testing.T) {
	s, f, _, manager := taskPair(t)
	sendSynthetic(t, s, "worker-file-activity-parent")
	task := newTask(t, manager, "worker-file-activity-create")
	thread, run := workerNativeTarget(t, s, task.ID)
	imagePath := filepath.Join(task.Workspace, "status.png")
	historyOnlyPath := filepath.Join(task.Workspace, "unregistered.png")
	for _, path := range []string{imagePath, historyOnlyPath} {
		if err := os.WriteFile(path, []byte("isolated fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	large := "@@ -0,0 +1,3000 @@\n" + strings.Repeat("+春xyz\n", 3000)
	short := "@@ -1 +1 @@\n-old\n+new\n"
	item := nativeItem{Type: "fileChange", ID: "patch", Status: "inProgress"}
	for _, name := range []string{"one/same.txt", "two/same.txt", "long.txt", "four.txt", "five.txt", "six.txt", "missing.txt"} {
		patch := short
		switch name {
		case "long.txt", "four.txt", "five.txt", "six.txt":
			patch = large
		case "missing.txt":
			patch = ""
		}
		item.Changes = append(item.Changes, nativeChange{Path: name, Diff: patch, Kind: json.RawMessage(`{"type":"update"}`)})
	}
	image := nativeItem{Type: "imageView", ID: "image", Path: imagePath}
	unregistered := nativeItem{Type: "imageView", ID: "unknown-image", Path: historyOnlyPath}
	text := nativeItem{Type: "commandExecution", ID: "text", Command: "cat docs/notes.md", Output: "read fixture", Status: "completed", CommandActions: []commandAction{{Type: "read", Path: "docs/notes.md"}}}
	emit := func(method string, value nativeItem) {
		f.emit(wireMessage{Method: method, Params: raw(map[string]any{"threadId": thread, "turnId": run, "item": value})})
	}
	observe := func() api.WorkObservation {
		result, err := s.ObserveWork(t.Context(), task.ID)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	waitForItem := func(id string) {
		awaitState(t, s, func(api.Snapshot) bool {
			return slices.ContainsFunc(observe().Items, func(item api.Item) bool { return item.ID == opaque(thread, run, id) })
		})
	}
	find := func(items []api.Item, id string) api.Item {
		t.Helper()
		key := opaque(thread, run, id)
		var found []api.Item
		for _, item := range items {
			if item.ID == key {
				found = append(found, item)
			}
		}
		if len(found) != 1 {
			t.Fatalf("found %d rows for %s", len(found), id)
		}
		return found[0]
	}

	emit("item/started", item)
	waitForItem(item.ID)
	start := find(observe().Items, item.ID)
	if len(start.WorkerTool.Diffs) != len(item.Changes) || start.WorkerTool.Diffs[0].Stats != nil {
		t.Fatal("active edit lost file rows or reported counts before completion")
	}
	item.Status = "completed"
	emit("item/completed", item)
	emit("item/completed", item)
	emit("item/completed", image)
	emit("item/completed", text)
	waitForItem(text.ID)
	live := observe().Items

	turn := nativeTurn{ID: run, Status: "completed", Items: []nativeItem{item, image, text}}
	replayedTurn := turn
	replayedTurn.Items = append(slices.Clone(turn.Items), unregistered)
	f.mu.Lock()
	history := f.workers[thread]
	history.Turns = []nativeTurn{replayedTurn}
	history.Status.Type = "idle"
	f.workers[thread] = history
	f.mu.Unlock()
	f.emit(wireMessage{Method: "turn/completed", Params: raw(map[string]any{"threadId": thread, "turnId": run, "turn": turn})})
	awaitState(t, s, func(api.Snapshot) bool { return observe().State.Task.Status == "completed" })
	s.mu.Lock()
	delete(s.workItems, task.ID)
	s.mu.Unlock()
	ctx := workerread.WithPage(t.Context(), "")
	if _, err := s.ReadWorkConversation(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	replay := workerread.History(ctx).Items
	for _, items := range [][]api.Item{live, replay} {
		patch := find(items, item.ID)
		diffs := patch.WorkerTool.Diffs
		if patch.HistoryID != start.HistoryID || len(diffs) != len(item.Changes) {
			t.Fatalf("original operation identity or file membership changed: %s, %d files", patch.HistoryID, len(diffs))
		}
		total := 0
		for i, diff := range diffs {
			total += len(diff.Patch)
			if diff.Path != item.Changes[i].Path || len(diff.Patch) > workerFilePreviewLimit {
				t.Fatalf("wrong file identity or preview budget at %d", i)
			}
		}
		if total > workerEditPreviewBudget {
			t.Fatalf("operation preview uses %d bytes", total)
		}
		if diffs[0].Stats == nil || *diffs[0].Stats != (api.WorkerDiffStats{Added: 1, Removed: 1}) ||
			diffs[4].Patch == "" || !diffs[4].Truncated || diffs[4].Stats == nil || *diffs[4].Stats != (api.WorkerDiffStats{Added: 3000}) ||
			diffs[5].Patch == "" || diffs[6].Patch != "" || diffs[6].Stats != nil {
			t.Fatal("incorrect stats, later-file preview, or unavailable diff")
		}
		imageRow := find(items, image.ID)
		if imageRow.Activity.Target != "status.png" || len(imageRow.Artifacts) != 1 || imageRow.Artifacts[0].Name != "status.png" {
			t.Fatalf("image read lost its target or registered detail: %+v", imageRow)
		}
		readRow := find(items, text.ID)
		if readRow.Activity.Target != "notes.md" || readRow.Text != "read fixture" {
			t.Fatalf("text read lost target or output: %+v", readRow)
		}
	}
	unknown := find(replay, unregistered.ID)
	if unknown.Activity.Target != "unregistered.png" || len(unknown.Artifacts) != 0 {
		t.Fatal("history did not preserve the display target or granted a new artifact reference")
	}
}

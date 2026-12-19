package chatlog

import (
	"context"
	"fmt"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func eventually(t *testing.T, fn func() bool) {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("local IM state did not recover")
}

func TestIMPersistsOnlyHumanMessagesAndReopensOffline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	l := Open(path)
	l.Observe([]api.Item{{ID: "native-user", RequestID: "original-input", Kind: "user", Text: "hello", Details: "tool bytes"}, {ID: "answer", Kind: "assistant", Text: "stream"}, {ID: "tool", Kind: "activity", Text: "private tool output"}})
	l.Observe([]api.Item{{ID: "echo-user", RequestID: "original-input", Kind: "user", Text: "hello"}, {ID: "answer", Kind: "assistant", Text: "complete"}})
	eventually(t, func() bool { items, _ := l.Snapshot(); return len(items) == 2 })
	before, _ := l.Snapshot()
	l.Close()
	restored := Open(path)
	defer restored.Close()
	restored.Observe([]api.Item{{ID: "echo-user", RequestID: "original-input", Kind: "user", Text: "hello"}, {ID: "answer", Kind: "assistant", Text: "complete"}})
	eventually(t, func() bool {
		restored.mu.Lock()
		defer restored.mu.Unlock()
		return restored.loaded && len(restored.dirty) == 0 && len(restored.items) == 2
	})
	items, _ := restored.Snapshot()
	if items[0].RequestID != "original-input" || items[1].Text != "complete" || items[0].Details != "" {
		t.Fatal(items)
	}
	if items[0].SeenAt != before[0].SeenAt || items[1].SeenAt != before[1].SeenAt || items[0].SeenAt <= 0 {
		t.Fatal("replayed chat items changed first-seen order", items, before)
	}
}

func TestTaskStartCardReconcilesInPlace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	l := Open(path)
	l.Observe([]api.Item{
		{ID: "task-start:unknown", Kind: "assistant", SeenAt: 10, Task: &api.TaskPresentation{ID: "unknown", Title: "Disconnected", Status: "unknown"}},
		{ID: "task-start:sent", Kind: "assistant", SeenAt: 15, Task: &api.TaskPresentation{ID: "sent", Title: "Live", Status: "sending"}},
		{ID: "task-start:original", Kind: "assistant", SeenAt: 20, TurnKey: "original-turn", Text: "Worker 状态待确认：Review", Task: &api.TaskPresentation{ID: "original", Title: "Review", Status: "running"}},
		{ID: "next-message", Kind: "assistant", SeenAt: 30, Text: "Later chat"},
	})
	l.Close()
	l = Open(path)
	eventually(t, func() bool { rows, _ := l.Snapshot(); return len(rows) == 4 })
	l.ReconcileTaskStarts(func(id string) string {
		if id == "original" {
			return "accepted"
		}
		if id == "sent" {
			return "sent"
		}
		return "unknown"
	})
	l.Close()
	l = Open(path)
	defer l.Close()
	eventually(t, func() bool { rows, _ := l.Snapshot(); return len(rows) == 4 })
	rows, _ := l.Snapshot()
	if rows[0].Task.Status != "unknown" || rows[1].Task.Status != "running" || rows[2].ID != "task-start:original" || rows[2].SeenAt != 20 ||
		rows[2].TurnKey != "original-turn" || rows[2].Text != "Review" || rows[2].Task.Status != "running" || rows[3].ID != "next-message" {
		t.Fatalf("task receipt changed unrelated chat or original placement: %+v", rows)
	}
}

func TestChannelInputKeepsDisplayIdentityWhenNativeEchoArrives(t *testing.T) {
	l := Open(filepath.Join(t.TempDir(), "chat.sqlite"))
	defer l.Close()
	l.Observe([]api.Item{{ID: "channel-input", RequestID: "same", Kind: "user", Text: "original", Status: "received", SeenAt: 100}})
	l.Observe([]api.Item{{ID: "native-input", RequestID: "same", Kind: "user", Text: "<reference>internal wrapper</reference>\noriginal", Status: "completed"}})
	eventually(t, func() bool { items, _ := l.Snapshot(); return len(items) == 1 })
	items, _ := l.Snapshot()
	if len(items) != 1 || items[0].ID != "channel-input" || items[0].SeenAt != 100 || items[0].Status != "completed" || items[0].Text != "original" {
		t.Fatal(items)
	}
}

func TestQuotedUserInputSurvivesNativeEchoAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	l := Open(path)
	quote := api.BoundQuote(&api.QuotedMessage{LocalID: "old", Text: "第一行\n😀 结尾", Role: "assistant"})
	l.Observe([]api.Item{{ID: "outgoing:one", RequestID: "one", Kind: "user", Text: "本次正文", Quoted: quote}})
	l.Observe([]api.Item{{ID: "native-one", RequestID: "one", Kind: "user", Text: "<reference>内部包装</reference>\n本次正文", Status: "completed"}})
	l.Close()
	restored := Open(path)
	defer restored.Close()
	// A current native echo can arrive before the asynchronous SQLite page.
	restored.Observe([]api.Item{{ID: "native-one", RequestID: "one", Kind: "user", Text: "<reference>内部包装</reference>\n本次正文", Status: "completed"}})
	eventually(t, func() bool {
		restored.mu.Lock()
		defer restored.mu.Unlock()
		return restored.loaded && len(restored.items) == 1
	})
	items, _ := restored.Snapshot()
	if items[0].ID != "outgoing:one" || items[0].Text != "本次正文" || items[0].Quoted == nil || items[0].Quoted.Text != quote.Text || items[0].Quoted.LocalID != "old" {
		t.Fatal(items)
	}
}

func TestControlNoticeIsPartOfLocalIM(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	l := Open(path)
	l.Observe([]api.Item{{ID: "notice", Kind: "controlNotice", Text: "原请求已处理", SeenAt: 123}})
	l.Close()
	l = Open(path)
	defer l.Close()
	eventually(t, func() bool { items, _ := l.Snapshot(); return len(items) == 1 })
	items, _ := l.Snapshot()
	if items[0].Kind != "controlNotice" || items[0].SeenAt != 123 {
		t.Fatal(items)
	}
}

func TestSteeredPartialStatusSurvivesOfflineHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	l := Open(path)
	partial := api.Item{ID: "same-native-item", TurnKey: "same-turn", Kind: "assistant", Text: "received partial", Status: "inProgress"}
	l.Observe([]api.Item{partial})
	partial.Status = "incomplete"
	l.Observe([]api.Item{partial, {ID: "later", TurnKey: "same-turn", Kind: "assistant", Text: "complete answer", Status: "completed"}})
	l.Close()
	restored := Open(path)
	defer restored.Close()
	eventually(t, func() bool { items, _ := restored.Snapshot(); return len(items) == 2 })
	items, _ := restored.Snapshot()
	if items[0].ID != partial.ID || items[0].Text != partial.Text || items[0].Status != "incomplete" || items[1].Status != "completed" {
		t.Fatal("offline transcript lost item identity, bytes or finality", items)
	}
}

func TestDiskFailureRetainsLiveIMAndAutomaticallyRetries(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "blocked")
	os.WriteFile(parent, []byte("obstruction"), 0600)
	path := filepath.Join(parent, "chat.sqlite")
	l := Open(path)
	l.Observe([]api.Item{{ID: "user", Kind: "user", Text: "still usable"}})
	items, _ := l.Snapshot()
	if len(items) != 1 {
		t.Fatal("storage error erased live message")
	}
	os.Remove(parent)
	os.Mkdir(parent, 0700)
	eventually(t, func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.loaded && len(l.dirty) == 0 })
	l.Close()
	l = Open(path)
	defer l.Close()
	eventually(t, func() bool { items, _ := l.Snapshot(); return len(items) == 1 })
}

func TestLocalEarlierMessagesAreAvailableWithoutRuntime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	l := Open(path)
	var items []api.Item
	for n := 0; n < 450; n++ {
		items = append(items, api.Item{ID: fmt.Sprint(n), Kind: "user", Text: fmt.Sprint(n)})
	}
	l.Observe(items)
	l.Close()
	l = Open(path)
	defer l.Close()
	eventually(t, func() bool { items, earlier := l.Snapshot(); return len(items) == 200 && earlier })
	if err := l.LoadEarlier(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := l.LoadEarlier(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, earlier := l.Snapshot()
	if len(got) != 450 || earlier || got[0].Text != "0" || got[449].Text != "449" {
		t.Fatal(len(got), earlier)
	}
}

func TestCorruptDisplayCacheRebuildsAndPreservesDamagedBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	if err := os.WriteFile(path, []byte("damaged IM database"), 0600); err != nil {
		t.Fatal(err)
	}
	l := Open(path)
	l.Observe([]api.Item{{ID: "original-answer", Kind: "assistant", Text: "still online"}})
	defer l.Close()
	eventually(t, func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.loaded && len(l.dirty) == 0 && l.issue == nil })
	files, _ := filepath.Glob(path + ".damaged-*")
	if len(files) != 1 {
		t.Fatal("corrupt bytes not preserved", files)
	}
	if got, _ := os.ReadFile(files[0]); string(got) != "damaged IM database" {
		t.Fatal("changed damaged display cache")
	}
	items, _ := l.Snapshot()
	if len(items) != 1 || items[0].ID != "original-answer" {
		t.Fatal("lost live display identity")
	}
}

func TestOwnedToolArtifactAndCompletedAssistantSurviveRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	l := Open(path)
	artifact := api.Artifact{ID: "owned-resource", Name: "result.md"}
	l.Observe([]api.Item{
		{ID: "activity", Kind: "activity", Artifacts: []api.Artifact{{ID: "private-change", Name: "private.txt"}}},
		{ID: "tool", Kind: "tool", Status: "completed", Text: "文件已生成", Artifacts: []api.Artifact{artifact}, Details: "private native result"},
		{ID: "process", Kind: "assistant", Status: "inProgress", Text: "processing"},
	})
	l.Observe([]api.Item{{ID: "process", Kind: "assistant", Status: "completed", Text: "done", Artifacts: []api.Artifact{{ID: "owned-codex", Name: "trace.log"}}}})
	l.Close()
	l = Open(path)
	defer l.Close()
	eventually(t, func() bool { items, _ := l.Snapshot(); return len(items) == 2 })
	items, _ := l.Snapshot()
	if items[0].ID != "tool" || len(items[0].Artifacts) != 1 || items[0].Details != "" || items[1].ID != "process" || items[1].Text != "done" || len(items[1].Artifacts) != 1 {
		t.Fatalf("artifact projection lost: %+v", items)
	}
}

func TestQuestionReplySurvivesEchoAndOfflineReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	l := Open(path)
	reply := api.Item{ID: "control-input:reply", RequestID: "reply", Kind: "user", Text: "使用远端", Status: "unknown", QuestionReply: &api.QuestionReply{ShortID: "Q1", Binding: "original-binding", Title: "选择环境？", Answer: "使用远端", Outcome: "unknown"}}
	l.Observe([]api.Item{reply})
	l.Observe([]api.Item{{ID: "native", RequestID: "reply", Kind: "user", Text: "/answer Q1 2", Status: "completed"}})
	eventually(t, func() bool { items, _ := l.Snapshot(); return len(items) == 1 })
	items, _ := l.Snapshot()
	if len(items) != 1 || items[0].Text != reply.Text || items[0].Status != "unknown" || items[0].QuestionReply.Outcome != "unknown" {
		t.Fatal(items)
	}
	l.Close()
	restored := Open(path)
	defer restored.Close()
	eventually(t, func() bool { items, _ := restored.Snapshot(); return len(items) == 1 })
	items, _ = restored.Snapshot()
	if items[0].QuestionReply == nil || *items[0].QuestionReply != *reply.QuestionReply {
		t.Fatal("lost receipt-backed display", items)
	}
}

func TestQuestionOutcomeBeforeLoadAndHistoricalReceipt(t *testing.T) {
	for _, outsidePage := range []bool{false, true} {
		t.Run(fmt.Sprint(outsidePage), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "chat.db")
			log := Open(path)
			log.Observe([]api.Item{{ID: "control-input:reply", RequestID: "reply", Kind: "user", Text: "保留本机", Status: "unknown", QuestionReply: &api.QuestionReply{ShortID: "Q1", Binding: "original", Title: "使用哪台机器？", Answer: "保留本机", Outcome: "unknown"}}})
			if outsidePage {
				for n := 0; n < pageSize+5; n++ {
					log.Observe([]api.Item{{ID: fmt.Sprint(n), Kind: "assistant", Text: "later"}})
				}
			}
			log.Close()
			reopened := Open(path)
			reopened.ResolveQuestionReply("reply", "other-binding", "accepted")
			if err := reopened.flush(t.Context()); err != nil {
				t.Fatal(err)
			}
			reopened.ResolveQuestionReply("reply", "original", "rejected")
			reopened.Close()
			last := Open(path)
			defer last.Close()
			if err := last.flush(t.Context()); err != nil {
				t.Fatal(err)
			}
			if outsidePage {
				if err := last.LoadEarlier(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			items, _ := last.Snapshot()
			found := false
			for _, item := range items {
				if item.RequestID == "reply" {
					found = true
					if item.Text != "保留本机" || item.QuestionReply.Outcome != "rejected" || item.Status != "rejected" {
						t.Fatalf("lost original response: %+v", item)
					}
				}
			}
			if !found {
				t.Fatal("missing original reply")
			}
		})
	}
}

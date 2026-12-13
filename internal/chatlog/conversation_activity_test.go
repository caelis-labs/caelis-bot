package chatlog

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestActivityUsesOnlyAdmittedOwnerMessages(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	cutoff := time.Date(2026, 12, 10, 18, 0, 0, 0, time.UTC)
	start := cutoff.Add(-5 * 24 * time.Hour)
	const owner = "caelis:original"
	command := true
	items := []api.Item{
		{ID: "foreign", ChatOwner: "other", Kind: "user", Status: "completed", Text: "other", SeenAt: start.Add(-24 * time.Hour).UnixMicro()},
		{ID: "unknown-owner", Kind: "user", Status: "completed", Text: "old", SeenAt: start.Add(-time.Hour).UnixMicro()},
		{ID: "outgoing:one", RequestID: "one", TurnKey: "work", Kind: "user", Status: "accepted", Text: "hello"},
		{ID: "progress", TurnKey: "work", Kind: "assistant", Status: "completed", Text: "looking"},
		{ID: "steer", RequestID: "two", TurnKey: "work", Kind: "user", Status: "completed", Text: "continue"},
		{ID: "progress2", TurnKey: "work", Kind: "assistant", Status: "completed", Text: "looking again"},
		{ID: "answer", TurnKey: "work", Kind: "assistant", WorkerPhase: "final_answer", Status: "completed", Text: "done", SeenAt: cutoff.UnixMicro()},
		{ID: "comment", TurnKey: "work", Kind: "assistant", WorkerPhase: "commentary", Status: "completed", Text: "progress"},
		{ID: "task", TurnKey: "work", Kind: "assistant", Task: &api.TaskPresentation{}, Status: "completed", Text: "task"},
		{ID: "worker-question:task", TurnKey: "work", Kind: "assistant", Status: "completed", Text: "question"},
		{ID: "stream", TurnKey: "work", Kind: "assistant", Status: "inProgress", Text: "partial"},
		{ID: "tool", TurnKey: "work", Kind: "tool", Status: "completed", Text: "tool"},
		{ID: "system", TurnKey: "system", Kind: "hostNotice", Status: "completed", Text: "notice"},
		{ID: "automatic", TurnKey: "system", Kind: "assistant", Status: "completed", Text: "result"},
		{ID: "control-input:status", RequestID: "status", Kind: "user", Status: "accepted", Text: "/status"},
		{ID: "remote", RequestID: "remote", Kind: "user", Status: "accepted", RemoteCommand: &command, Text: "/r"},
		{ID: "answer-control", Kind: "user", Status: "completed", Text: "ok", QuestionReply: &api.QuestionReply{}},
		{ID: "failed", Kind: "user", Status: "rejected", Text: "unsent"},
		{ID: "unknown", Kind: "user", Status: "unknown", Text: "uncertain"},
		{ID: "upload", RequestID: "upload", Kind: "user", Status: "accepted", Media: &api.MediaPresentation{}},
		{ID: "new", RequestID: "new", Kind: "user", Status: "received", Text: "hi"},
	}
	for i := 2; i < len(items); i++ {
		items[i].ChatOwner = owner
		if items[i].SeenAt == 0 {
			items[i].SeenAt = start.Add(time.Duration(i-2) * time.Minute).UnixMicro()
			if i > 6 {
				items[i].SeenAt = cutoff.Add(time.Duration(i) * time.Minute).UnixMicro()
			}
		}
	}
	log := Open(path)
	log.Observe(items)
	log.Close()
	log = Open(path)
	defer log.Close()
	echo := items[2]
	echo.ID, echo.Status, echo.SeenAt = "native-user", "completed", cutoff.Add(time.Hour).UnixMicro()
	log.Observe([]api.Item{echo, items[6]})
	activity, err := log.ConversationActivity(ctx, "new", owner, cutoff, nil)
	if err != nil || activity.Duplicate || !activity.First.Equal(start) || !activity.OldestRecent.Equal(cutoff) ||
		!activity.LastUser.Equal(cutoff.Add(19*time.Minute)) || activity.Prior != 2 || activity.Recent != 2 || activity.AmbiguousRecent != 0 {
		t.Fatal("unexpected count or clock after replay", activity, err)
	}
	other, err := log.ConversationActivity(ctx, "", "other", cutoff, nil)
	if err != nil || other.Prior != 1 || other.Recent != 0 || !other.LastUser.Equal(activity.LastUser) {
		t.Fatal(other, err)
	}
	duplicate, err := log.ConversationActivity(ctx, "one", "other", cutoff, nil)
	if err != nil || !duplicate.Duplicate {
		t.Fatal("old receipt belongs to original session", duplicate, err)
	}
}

func TestActivityKeepsReplyWhenReceiptFollowsEcho(t *testing.T) {
	log := Open(filepath.Join(t.TempDir(), "chat.sqlite"))
	defer log.Close()
	now := time.Now()
	log.Observe([]api.Item{
		{ID: "native", ChatOwner: "old", TurnKey: "turn", RequestID: "one", Kind: "user", Status: "completed", Text: "question"},
		{ID: "reply", ChatOwner: "old", TurnKey: "turn", Kind: "assistant", Status: "completed", Text: "answer"},
	})
	log.Observe([]api.Item{{ID: "outgoing:one", ChatOwner: "old", RequestID: "one", Kind: "user", Status: "accepted", Text: "question"}})
	activity, err := log.ConversationActivity(t.Context(), "", "old", now.Add(-time.Hour), nil)
	if err != nil || activity.Recent != 2 {
		t.Fatal("late receipt detached the reply from its turn", activity, err)
	}
}

func TestActivityPreservesAcceptedInputAfterLateRouteRefusal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	at := time.Now().Add(-4 * 24 * time.Hour).Truncate(time.Microsecond)
	log := Open(path)
	log.Observe([]api.Item{{ID: "outgoing:old", RequestID: "old", ChatOwner: "original", Kind: "user", Text: "accepted", Status: "accepted", SeenAt: at.UnixMicro()}})
	log.Close()
	log = Open(path)
	defer log.Close()
	for _, status := range []string{"rejected", "unknown"} {
		log.Observe([]api.Item{{ID: "outgoing:old", RequestID: "old", ChatOwner: "replacement", Kind: "user", Text: "retry", Status: status}})
		a, err := log.ConversationActivity(t.Context(), "", "original", at, nil)
		if err != nil || a.Recent != 1 || !a.First.Equal(at) || !a.LastUser.Equal(at) {
			t.Fatal("late outcome changed the original input", status, a, err)
		}
	}
}

func TestActivityDeadlineWhileOriginalWriterOwnsFlush(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l Log
		l.flushMu.Lock()
		defer l.flushMu.Unlock()
		const budget = 200 * time.Millisecond
		ctx, cancel := context.WithTimeout(t.Context(), budget)
		defer cancel()
		start := time.Now()
		if _, err := l.ConversationActivity(ctx, "first", "owner", time.Time{}, nil); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != budget {
			t.Fatal(err, time.Since(start))
		}
	})
}

func TestCaelisReplyEvidenceOutsideLoadedPage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.sqlite")
	owner := api.CaelisChatOwner("store", "principal", "original")
	other := api.CaelisChatOwner("store", "principal", "other")
	at := time.Now().Truncate(time.Microsecond)
	user := api.Item{ID: api.ChatID(owner, "turn/user"), ChatOwner: owner, TurnKey: "turn", Kind: "user", Text: "question", Status: "completed", SeenAt: at.UnixMicro()}
	answer := api.Item{ID: api.ChatID(owner, "turn/assistant/id"), ChatOwner: owner, TurnKey: "turn", Kind: "assistant", Text: "same", Status: "completed", WorkerPhase: "final_answer", SeenAt: at.Add(time.Second).UnixMicro()}
	items := []api.Item{user, answer}
	for i := range pageSize {
		items = append(items, api.Item{ID: fmt.Sprintf("filler-%d", i), Kind: "assistant", Text: "other", Status: "completed"})
	}
	log := Open(path)
	log.Observe(items)
	log.Close()
	log = Open(path)
	defer log.Close()
	replay := answer
	replay.WorkerPhase, replay.SeenAt = "", at.Add(time.Hour).UnixMicro()
	foreign := replay
	foreign.ChatOwner, foreign.ID = other, api.ChatID(other, "turn/assistant/id")
	log.Observe([]api.Item{replay, foreign})
	a, err := log.ConversationActivity(t.Context(), "", owner, at.Add(time.Minute), nil)
	if err != nil || a.Prior != 2 || a.Recent != 0 || a.AmbiguousRecent != 0 {
		t.Fatal("replay reclassified or moved a settled answer", a, err)
	}
	if err := log.LoadEarlier(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []api.Item{answer, foreign} {
		got, err := log.Find(t.Context(), want.ID)
		if err != nil || got.WorkerPhase != want.WorkerPhase || got.ChatOwner != want.ChatOwner || got.SeenAt != want.SeenAt {
			t.Fatal("phase or time crossed conversation ownership", got, err)
		}
	}
}

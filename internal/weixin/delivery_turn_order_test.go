package weixin

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
)

const wantTurnDivider = "\n\n────────\n\n"

func (f *deliveryFixture) addScheduledTurn(turn string, seenAt int64, items ...api.Item) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, item := range items {
		item.TurnKey = turn
		if item.ChatOwner == "" {
			item.ChatOwner = "runtime"
		}
		if item.Kind == "" {
			item.Kind = "assistant"
		}
		if item.Status == "" {
			item.Status = "completed"
		}
		if item.SeenAt == 0 {
			item.SeenAt = seenAt
		}
		f.snapshot.Items = append(f.snapshot.Items, item)
	}
	f.snapshot.ScheduledSources = append(f.snapshot.ScheduledSources, api.ScheduledSource{
		RuntimeOwner: "runtime",
		RequestID:    "sched-" + turn,
		TurnKey:      turn,
		Phase:        "completed",
	})
}

func TestSameTurnScheduledCommentaryAndFinalSameSeenAtMergeInOrder(t *testing.T) {
	f := newDeliveryFixture(t)
	sameSeenAt := f.now.UnixMicro() + 10
	f.addScheduledTurn("sched-1", sameSeenAt,
		api.Item{ID: "sched-commentary", Text: "先检查定时任务所需的本地环境。"},
		api.Item{ID: "sched-final", Text: "定时检查完成，一切正常。"},
	)

	f.poll()
	want := "先检查定时任务所需的本地环境。" + wantTurnDivider + "定时检查完成，一切正常。"
	assertDeliveryTexts(t, f, want)
	if f.used() != 1 || f.b.state.Window.ProgressUsed != 0 {
		t.Fatalf("window counters = used:%d progress:%d, want used:1 progress:0", f.used(), f.b.state.Window.ProgressUsed)
	}

	// Waiting past ordinaryDelay must not emit a delayed commentary.
	f.advance(ordinaryDelay + 5*time.Second)
	f.poll()
	assertDeliveryTexts(t, f, want)

	// Restart and duplicate snapshot must be idempotent.
	f.reopen()
	f.poll()
	f.advance(ordinaryDelay + 5*time.Second)
	f.poll()
	assertDeliveryTexts(t, f, want)
	if f.used() != 1 {
		t.Fatalf("window used after restart = %d, want 1", f.used())
	}
}

func TestSameTurnNormalConversationSameSeenAtAndThrottledProgress(t *testing.T) {
	t.Run("same_seen_at", func(t *testing.T) {
		f := newDeliveryFixture(t)
		f.prompt("conv-1")
		sameSeenAt := f.now.UnixMicro() + 5
		f.mu.Lock()
		f.snapshot.Phase = "completed"
		f.snapshot.Items = append(f.snapshot.Items,
			api.Item{ID: "c1", TurnKey: "conv-1", ChatOwner: "runtime", Kind: "assistant", Status: "completed", Text: "正在整理资料。", SeenAt: sameSeenAt},
			api.Item{ID: "f1", TurnKey: "conv-1", ChatOwner: "runtime", Kind: "assistant", Status: "completed", Text: "资料已整理完毕。", SeenAt: sameSeenAt},
		)
		f.mu.Unlock()

		f.poll()
		want := "正在整理资料。" + wantTurnDivider + "资料已整理完毕。"
		assertDeliveryTexts(t, f, want)
		if f.used() != 1 {
			t.Fatalf("used = %d, want 1", f.used())
		}

		f.advance(ordinaryDelay + 5*time.Second)
		f.poll()
		assertDeliveryTexts(t, f, want)
	})

	t.Run("last_slot_and_progress_quota_exhausted", func(t *testing.T) {
		f := newDeliveryFixture(t)
		f.b.mu.Lock()
		f.b.state.Window.Used = windowSendLimit - 1
		f.b.state.Window.ProgressUsed = progressSendLimit
		f.b.mu.Unlock()
		sameSeenAt := f.now.UnixMicro() + 10
		f.addScheduledTurn("sched-last-slot", sameSeenAt,
			api.Item{ID: "ls-c", Text: "进度额度耗尽时的进度"},
			api.Item{ID: "ls-f", Text: "最后一个窗口槽位的最终回复"},
		)
		f.poll()
		want := "进度额度耗尽时的进度" + wantTurnDivider + "最后一个窗口槽位的最终回复"
		assertDeliveryTexts(t, f, want)
		if f.used() != windowSendLimit || f.b.state.Window.ProgressUsed != progressSendLimit {
			t.Fatalf("window counters = used:%d progress:%d, want used:%d progress:%d", f.used(), f.b.state.Window.ProgressUsed, windowSendLimit, progressSendLimit)
		}
	})

	t.Run("throttled_queued_progress", func(t *testing.T) {
		f := newDeliveryFixture(t)
		// Consume the immediate first reply in this window so subsequent progress is throttled.
		f.add("warmup", "开场消息", resultPriority)
		f.poll()
		assertDeliveryTexts(t, f, "开场消息")

		f.advance(time.Second)
		f.mu.Lock()
		f.snapshot.CurrentTurn = "conv-2"
		f.snapshot.Phase = "working"
		f.snapshot.Items = append(f.snapshot.Items,
			api.Item{ID: "u2", RequestID: "req-u2", TurnKey: "conv-2", ChatOwner: "runtime", Kind: "user", Status: "accepted", SeenAt: f.now.UnixMicro()},
		)
		f.snapshot.InputSources = append(f.snapshot.InputSources, api.InputSource{
			ChatOwner: "runtime", RuntimeOwner: "runtime", TurnKey: "conv-2", RequestID: "req-u2",
		})
		f.mu.Unlock()

		// Two commentary updates arrive while throttled (< 30s since LastSent).
		f.reply("p1", "第一步进度", false)
		f.advance(time.Second)
		f.reply("p2", "第二步进度", false)
		assertDeliveryTexts(t, f, "开场消息")

		// Turn finishes with final reply; after idle delay, all three merge in exact order.
		f.advance(time.Second)
		f.reply("final", "最终结果", true)
		f.advance(3 * time.Second)
		f.poll()

		wantMerged := "第一步进度" + wantTurnDivider + "第二步进度" + wantTurnDivider + "最终结果"
		assertDeliveryTexts(t, f, "开场消息", wantMerged)
		if f.used() != 2 {
			t.Fatalf("used = %d, want 2", f.used())
		}

		f.advance(ordinaryDelay + 5*time.Second)
		f.poll()
		assertDeliveryTexts(t, f, "开场消息", wantMerged)
	})

	t.Run("exhausted_window_then_refresh_preserves_progress", func(t *testing.T) {
		f := newDeliveryFixture(t)
		f.b.state.Window.Used = windowSendLimit
		sameSeenAt := f.now.UnixMicro() + 10
		f.addScheduledTurn("sched-held", sameSeenAt,
			api.Item{ID: "held-c", Text: "额度耗尽时的进度"},
			api.Item{ID: "held-f", Text: "额度耗尽时的结论"},
		)
		f.poll()
		assertDeliveryTexts(t, f)

		f.reopen()
		recoverDelivery(f, "refresh-held")
		want := "额度耗尽时的进度" + wantTurnDivider + "额度耗尽时的结论"
		assertDeliveryTexts(t, f, want)
		if f.used() != 1 {
			t.Fatalf("used after /r = %d, want 1", f.used())
		}
	})
}

func TestSameTurnRealtimeProgressNotDelayedAndNotReplayed(t *testing.T) {
	f := newDeliveryFixture(t)
	f.prompt("realtime")
	f.reply("rt-progress", "实时可发送的进度", false)
	assertDeliveryTexts(t, f, "实时可发送的进度")
	if f.used() != 1 || f.b.state.Window.ProgressUsed != 1 {
		t.Fatalf("realtime progress counters = used:%d progress:%d", f.used(), f.b.state.Window.ProgressUsed)
	}

	f.advance(3 * time.Second)
	f.reply("rt-final", "稍后到达的最终回复", true)
	f.advance(3 * time.Second)
	f.poll()
	assertDeliveryTexts(t, f, "实时可发送的进度", "稍后到达的最终回复")
	if f.used() != 2 {
		t.Fatalf("used = %d, want 2", f.used())
	}

	f.reopen()
	f.poll()
	assertDeliveryTexts(t, f, "实时可发送的进度", "稍后到达的最终回复")
}

func TestSameTurnMergeOverlongCountsDividerAndChunksInOrder(t *testing.T) {
	t.Run("units_boundary", func(t *testing.T) {
		f := newDeliveryFixture(t)
		progress := strings.Repeat("a", 1200)
		final := strings.Repeat("b", 1195)
		if !fitsText(progress + final) {
			t.Fatal("fixture expects combined text without divider to fit")
		}
		if fitsText(progress + wantTurnDivider + final) {
			t.Fatal("fixture expects combined text with divider to exceed textChunkUnits")
		}
		sameSeenAt := f.now.UnixMicro() + 10
		f.addScheduledTurn("sched-units", sameSeenAt,
			api.Item{ID: "u-c", Text: progress},
			api.Item{ID: "u-f", Text: final},
		)
		f.poll()
		sent := f.sent()
		if len(sent) != 2 {
			t.Fatalf("sent parts = %d, want 2", len(sent))
		}
		for i, part := range sent {
			if !fitsText(part) {
				t.Fatalf("part %d exceeded Weixin text limit: units=%d bytes=%d", i, textUnits(part), len(part))
			}
		}
		if got, want := strings.Join(sent, ""), progress+wantTurnDivider+final; got != want {
			t.Fatalf("reconstructed mismatch: got len=%d want len=%d", len(got), len(want))
		}
		if f.used() != 2 {
			t.Fatalf("used = %d, want 2", f.used())
		}
	})

	t.Run("bytes_boundary", func(t *testing.T) {
		f := newDeliveryFixture(t)
		progress := strings.Repeat("甲", 1000) // 3000 bytes
		final := strings.Repeat("乙", 995)     // 2985 bytes
		if !fitsText(progress + final) {
			t.Fatal("fixture expects CJK text without divider to fit")
		}
		if fitsText(progress + wantTurnDivider + final) {
			t.Fatal("fixture expects CJK text with divider to exceed textChunkBytes")
		}
		sameSeenAt := f.now.UnixMicro() + 10
		f.addScheduledTurn("sched-bytes", sameSeenAt,
			api.Item{ID: "b-c", Text: progress},
			api.Item{ID: "b-f", Text: final},
		)
		f.poll()
		sent := f.sent()
		if len(sent) != 2 {
			t.Fatalf("sent parts = %d, want 2", len(sent))
		}
		for i, part := range sent {
			if !fitsText(part) {
				t.Fatalf("part %d exceeded Weixin text limit: units=%d bytes=%d", i, textUnits(part), len(part))
			}
		}
		if got, want := strings.Join(sent, ""), progress+wantTurnDivider+final; got != want {
			t.Fatalf("reconstructed mismatch: got len=%d want len=%d", len(got), len(want))
		}
		if f.used() != 2 {
			t.Fatalf("used = %d, want 2", f.used())
		}
	})

	t.Run("multi_chunk_long", func(t *testing.T) {
		f := newDeliveryFixture(t)
		progress := strings.Repeat("p", 2500)
		final := strings.Repeat("q", 2500)
		sameSeenAt := f.now.UnixMicro() + 10
		f.addScheduledTurn("sched-long", sameSeenAt,
			api.Item{ID: "l-c", Text: progress},
			api.Item{ID: "l-f", Text: final},
		)
		f.poll()
		sent := f.sent()
		if len(sent) < 3 {
			t.Fatalf("expected >= 3 chunks, got %d", len(sent))
		}
		for i, part := range sent {
			if !fitsText(part) {
				t.Fatalf("part %d exceeded Weixin text limit", i)
			}
		}
		if got, want := strings.Join(sent, ""), progress+wantTurnDivider+final; got != want {
			t.Fatalf("reconstructed content lost bytes: got len=%d want len=%d", len(got), len(want))
		}
		if f.used() != len(sent) {
			t.Fatalf("used = %d, want %d", f.used(), len(sent))
		}
	})
}

func TestSameTurnMergePreservesCrossTurnPriorityAndIsolatesNonPlainItems(t *testing.T) {
	t.Run("cross_turn_priority", func(t *testing.T) {
		f := newDeliveryFixture(t)
		f.add("t1-progress", "第一轮未完成进度", progressPriority)
		f.add("t2-final", "第二轮已完成结果", resultPriority)
		f.poll()
		assertDeliveryTexts(t, f, "第二轮已完成结果")
		f.advance(ordinaryDelay)
		f.poll()
		assertDeliveryTexts(t, f, "第二轮已完成结果", "第一轮未完成进度")
	})

	t.Run("approvals_questions_and_task_cards_not_merged", func(t *testing.T) {
		f := newDeliveryFixture(t)
		sameSeenAt := f.now.UnixMicro() + 10
		f.approval("a1")
		f.question("q1")
		f.addScheduledTurn("sched-mixed", sameSeenAt,
			api.Item{ID: "tc1", Text: "任务开始", Task: &api.TaskPresentation{ID: "w1", Title: "任务开始", Status: "working"}},
			api.Item{ID: "m-c", Text: "同轮文本进度"},
			api.Item{ID: "m-f", Text: "同轮最终回复"},
		)
		f.poll()
		sent := f.sent()
		if len(sent) != 2 || !strings.Contains(sent[0], "/approve A1") || !strings.Contains(sent[1], "/answer Q1") {
			t.Fatalf("P0/P1 did not precede turn output: %q", sent)
		}
		if strings.Contains(sent[0], "同轮") || strings.Contains(sent[1], "同轮") {
			t.Fatalf("approval/question erroneously merged turn text: %q", sent)
		}

		f.advance(ordinaryDelay)
		f.poll()
		f.advance(ordinaryDelay)
		f.poll()
		sent = f.sent()
		wantMerged := "同轮文本进度" + wantTurnDivider + "同轮最终回复"
		if len(sent) != 4 || sent[2] != "任务开始" || sent[3] != wantMerged {
			t.Fatalf("task card must stay separate from merged turn reply: %q", sent)
		}
	})

	t.Run("attachments_not_merged", func(t *testing.T) {
		f := newDeliveryFixture(t)
		server := newFileFixture(t)
		f.p = server.protocol()
		fileWindow(f)
		attachmentPath := filepath.Join(t.TempDir(), "report.txt")
		if err := os.WriteFile(attachmentPath, []byte("synthetic report"), 0600); err != nil {
			t.Fatal(err)
		}
		f.b.host.Artifact = func(id string) (string, error) {
			if id == "att-1" {
				return attachmentPath, nil
			}
			return "", os.ErrNotExist
		}
		sameSeenAt := f.now.UnixMicro() + 10
		f.addScheduledTurn("sched-att", sameSeenAt,
			api.Item{ID: "att-c", Text: "正在生成附件", Artifacts: []api.Artifact{{ID: "att-1", Name: "report.txt"}}},
			api.Item{ID: "att-f", Text: "附件已准备好"},
		)
		f.poll()
		f.advance(ordinaryDelay)
		f.poll()
		waitFileTurn(t, f.b, "sched-att", "att-1")
		f.poll()

		server.mu.Lock()
		items := append([]messageItem(nil), server.items...)
		uploads := server.uploads
		server.mu.Unlock()
		wantMerged := "正在生成附件" + wantTurnDivider + "附件已准备好"
		if uploads != 1 || len(items) != 2 || items[0].Text == nil || items[0].Text.Text != wantMerged || items[1].File == nil || items[1].File.Name != "report.txt" {
			t.Fatalf("attachment merged or misordered: uploads=%d items=%+v", uploads, items)
		}
	})

	t.Run("files_only_entry_not_merged", func(t *testing.T) {
		f := newDeliveryFixture(t)
		f.b.mu.Lock()
		f.b.state.Window.ProgressUsed = progressSendLimit
		f.b.mu.Unlock()
		sameSeenAt := f.now.UnixMicro() + 10
		f.addScheduledTurn("sched-files-only", sameSeenAt,
			api.Item{ID: "fo-c", Text: "仅进度文本"},
			api.Item{ID: "fo-files", Text: "", Artifacts: []api.Artifact{{ID: "att-2", Name: "archive.zip"}}},
		)
		f.poll()
		sent := f.sent()
		if len(sent) != 1 || !strings.HasPrefix(sent[0], "文件: archive.zip") || strings.Contains(sent[0], "仅进度文本") {
			t.Fatalf("files-only entry merged commentary: %q", sent)
		}
	})

	t.Run("different_routes_not_merged", func(t *testing.T) {
		f := newDeliveryFixture(t)
		route1 := replyroute.Token{Session: "session-a", Generation: 1}
		route2 := replyroute.Token{Session: "session-b", Generation: 2}
		f.b.mu.Lock()
		f.b.state.Delivery.Queue = []queuedDelivery{
			{Route: route1, Key: "item:r1-c", Body: "路由A进度", Priority: progressPriority, TurnKey: "same-turn", InputID: "A"},
			{Route: route2, Key: "item:r2-f", Body: "路由B最终", Priority: resultPriority, TurnKey: "same-turn", InputID: "A"},
		}
		f.b.mu.Unlock()
		f.poll()
		assertDeliveryTexts(t, f, "路由B最终")
		f.advance(ordinaryDelay)
		f.poll()
		assertDeliveryTexts(t, f, "路由B最终", "路由A进度")
	})
}

func TestSameTurnMergeRespectsPartialSendUnknownAndRestartIdempotency(t *testing.T) {
	t.Run("partial_progress_not_merged_or_replayed", func(t *testing.T) {
		f := newDeliveryFixture(t)
		longProgress := strings.Repeat("p", 1500) + "\n\n" + strings.Repeat("r", 1500)
		parts := chunks(longProgress)
		if len(parts) != 2 {
			t.Fatalf("expected 2 progress parts, got %d", len(parts))
		}
		f.prompt("partial-turn")
		f.hook = func(body string) string {
			if body == parts[0] {
				f.window("switch-mid-progress")
			}
			return `{"ret":0}`
		}
		f.reply("part-p", longProgress, false)
		assertDeliveryTexts(t, f, parts[0])
		origReceipt := f.b.state.Outputs["item:part-p:0"]
		if origReceipt.State != "accepted" || origReceipt.ClientID == "" {
			t.Fatalf("missing part-0 receipt: %+v", origReceipt)
		}

		f.mu.Lock()
		f.hook = nil
		f.mu.Unlock()
		f.advance(time.Second)
		f.reply("part-f", "最终结论", true)
		assertDeliveryTexts(t, f, parts[0], "最终结论")

		if !reflect.DeepEqual(f.b.state.Outputs["item:part-p:0"], origReceipt) {
			t.Fatalf("original part-0 receipt mutated: %+v", f.b.state.Outputs["item:part-p:0"])
		}
		// /r resumes only part 1 of the original progress without replaying part 0 or final.
		f.reopen()
		recoverDelivery(f, "resume-part1")
		assertDeliveryTexts(t, f, parts[0], "最终结论", parts[1])
	})

	t.Run("unknown_progress_not_replayed", func(t *testing.T) {
		f := newDeliveryFixture(t)
		f.hook = func(string) string { return "malformed" }
		f.prompt("unk-turn")
		f.reply("unk-p", "未知回执的进度", false)
		orig := f.b.state.Outputs["item:unk-p:0"]
		if orig.State != "unknown" || orig.ClientID == "" || f.used() != 1 {
			t.Fatalf("expected unknown receipt: %+v used=%d", orig, f.used())
		}

		f.mu.Lock()
		f.hook = nil
		f.mu.Unlock()
		f.advance(3 * time.Second)
		f.reply("unk-f", "最终回复", true)
		f.advance(3 * time.Second)
		f.poll()

		sent := f.sent()
		if len(sent) != 2 || sent[0] != "未知回执的进度" || sent[1] != "最终回复" {
			t.Fatalf("unknown progress replayed or merged: %q", sent)
		}
		if !reflect.DeepEqual(f.b.state.Outputs["item:unk-p:0"], orig) {
			t.Fatalf("unknown receipt changed: %+v", f.b.state.Outputs["item:unk-p:0"])
		}
	})

	t.Run("merged_partial_chunk_restart_resumes_remaining_only", func(t *testing.T) {
		f := newDeliveryFixture(t)
		progress := strings.Repeat("a", 1500)
		final := strings.Repeat("b", 1500)
		wantParts := chunks(progress + wantTurnDivider + final)
		if len(wantParts) != 2 {
			t.Fatalf("expected 2 merged parts, got %d", len(wantParts))
		}
		sameSeenAt := f.now.UnixMicro() + 10
		f.addScheduledTurn("sched-partial-merge", sameSeenAt,
			api.Item{ID: "pm-c", Text: progress},
			api.Item{ID: "pm-f", Text: final},
		)
		var once sync.Once
		f.hook = func(body string) string {
			once.Do(func() {
				// Simulate window exhaustion after part 0 is accepted so part 1 pauses.
				f.b.mu.Lock()
				f.b.state.Window.Used = windowSendLimit
				f.b.mu.Unlock()
			})
			return `{"ret":0}`
		}
		f.poll()
		assertDeliveryTexts(t, f, wantParts[0])

		// Restart with duplicate snapshot, then recover via /r: only part 1 sends.
		f.mu.Lock()
		f.hook = nil
		f.mu.Unlock()
		f.reopen()
		f.poll()
		assertDeliveryTexts(t, f, wantParts[0])

		recoverDelivery(f, "resume-merged-part1")
		assertDeliveryTexts(t, f, wantParts[0], wantParts[1])
		if f.used() != 1 {
			t.Fatalf("used in recovery window = %d, want 1", f.used())
		}
	})

	t.Run("merged_unknown_receipt_never_replayed", func(t *testing.T) {
		f := newDeliveryFixture(t)
		f.hook = func(string) string { return "{" }
		sameSeenAt := f.now.UnixMicro() + 10
		f.addScheduledTurn("sched-unk-merge", sameSeenAt,
			api.Item{ID: "um-c", Text: "待合并进度"},
			api.Item{ID: "um-f", Text: "待合并最终"},
		)
		f.poll()
		want := "待合并进度" + wantTurnDivider + "待合并最终"
		assertDeliveryTexts(t, f, want)
		if f.used() != 1 {
			t.Fatalf("used = %d, want 1", f.used())
		}
		memberC := f.b.state.Outputs["item:um-c"]
		memberF := f.b.state.Outputs["item:um-f"]
		if memberC.State != "unknown" || memberF.State != "unknown" || !strings.HasPrefix(memberC.Reason, "delivery:batch:") {
			t.Fatalf("member receipts not marked unknown: c=%+v f=%+v", memberC, memberF)
		}
		batchPartKey := strings.TrimPrefix(memberC.Reason, "delivery:") + ":0"
		origPart := f.b.state.Outputs[batchPartKey]
		if origPart.State != "unknown" || origPart.ClientID == "" || origPart.Attempts != 1 {
			t.Fatalf("missing unknown batch part receipt: %+v", origPart)
		}

		f.mu.Lock()
		f.hook = nil
		f.mu.Unlock()
		f.reopen()
		f.poll()
		recoverDelivery(f, "refresh-after-unknown")
		assertDeliveryTexts(t, f, want, "当前没有可继续推送的正文或进展。")
		if !reflect.DeepEqual(f.b.state.Outputs[batchPartKey], origPart) {
			t.Fatalf("unknown batch part receipt mutated: %+v", f.b.state.Outputs[batchPartKey])
		}
	})

	t.Run("throttled_merged_restart_and_duplicate_snapshot_idempotent", func(t *testing.T) {
		f := newDeliveryFixture(t)
		f.add("warmup", "先发一条", resultPriority)
		f.poll()
		assertDeliveryTexts(t, f, "先发一条")

		f.advance(time.Second)
		f.mu.Lock()
		f.snapshot.Phase = "idle"
		f.mu.Unlock()
		sameSeenAt := f.now.UnixMicro() + 10
		f.addScheduledTurn("sched-throttled", sameSeenAt,
			api.Item{ID: "th-c", Text: "节流进度"},
			api.Item{ID: "th-f", Text: "节流最终"},
		)
		// Poll before 2s idle delay expires: merged entry sits in queue unfrozen.
		f.poll()
		assertDeliveryTexts(t, f, "先发一条")

		// Restart and poll duplicate snapshot before delay expires.
		f.reopen()
		f.poll()
		assertDeliveryTexts(t, f, "先发一条")

		// Now advance past 2s idle delay and poll twice.
		f.advance(3 * time.Second)
		f.poll()
		f.poll()
		want := "节流进度" + wantTurnDivider + "节流最终"
		assertDeliveryTexts(t, f, "先发一条", want)
		if f.used() != 2 {
			t.Fatalf("used = %d, want 2", f.used())
		}
	})
}

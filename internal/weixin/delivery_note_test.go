package weixin

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func assertDeliveryTexts(t *testing.T, f *deliveryFixture, want ...string) {
	t.Helper()
	if got := f.sent(); !slices.Equal(got, want) {
		t.Fatalf("outbound messages = %q, want %q", got, want)
	}
}

func TestDeliveryOrdinaryAndLastSlotKeepExactTextThroughOverflowAndRestart(t *testing.T) {
	f := newDeliveryFixture(t)
	const first = "  原始结果\n\n含 **标点** 与 emoji 🧪。\n"
	f.add("first", first, resultPriority)
	f.poll()
	assertDeliveryTexts(t, f, first)

	// Fill the bounded spool while the old window is exhausted. New work can
	// replace a held result, and normal ingress must leave the old results held.
	f.b.state.Window.Used = windowSendLimit
	for i := 0; i < 129; i++ {
		f.add(fmt.Sprintf("old-%03d", i), "历史积压", resultPriority)
	}
	f.poll()
	assertDeliveryTexts(t, f, first)
	f.reopen()
	f.window("fresh")
	f.b.state.Window.Used = windowSendLimit - 1
	const last = "第十条业务结果。\n\n原文末尾。"
	f.add("last", last, resultPriority)
	f.poll()
	assertDeliveryTexts(t, f, first, last)
	if f.used() != windowSendLimit || f.b.state.Outputs["item:last:0"].Digest != textDigest(last) {
		t.Fatal("last business intent did not retain its payload")
	}
	f.reopen()
	f.poll()
	f.window("next")
	f.poll()
	assertDeliveryTexts(t, f, first, last)
}

func TestDeliveryLastSlotKeepsOriginalApprovalCommand(t *testing.T) {
	f := newDeliveryFixture(t)
	f.b.state.Window.Used = windowSendLimit - 1
	f.approval("native")
	original, _, err := f.b.host.TextControl.Card(f.snapshot.Approvals[0])
	if err != nil {
		t.Fatal(err)
	}
	f.poll()
	assertDeliveryTexts(t, f, markdownApprovalCard(original))
	f.reopen()
	f.window("next")
	f.poll()
	assertDeliveryTexts(t, f, markdownApprovalCard(original))
}

func TestDeliveryExcerptDoesNotReserveSpaceForNote(t *testing.T) {
	for _, tc := range []struct {
		name, char string
		length     int
	}{
		{"units", "a", textChunkUnits},
		{"bytes", "字", textChunkBytes / len("字")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDeliveryFixture(t)
			f.b.state.Window.Used = windowSendLimit - 1
			const label = "回复节选（非全文）：\n\n"
			first := strings.Repeat(tc.char, tc.length-len([]rune(label+"\n\n"))) + "\n\n"
			if tc.name == "bytes" {
				first = strings.Repeat(tc.char, (textChunkBytes-len(label+"\n\n"))/len(tc.char)) + "\n\n"
			}
			second := strings.Repeat("z", textChunkUnits)
			f.add("long", first+second, resultPriority)
			f.poll()
			assertDeliveryTexts(t, f, label+first)
			f.reopen()
			f.poll()
			assertDeliveryTexts(t, f, label+first)
			recoverDelivery(f, "recover")
			assertDeliveryTexts(t, f, append([]string{label + first}, chunks(first+second)...)...)
		})
	}
}

func TestDeliveryCombinedNoteConsumesOnlyExistingBusinessSlot(t *testing.T) {
	f := newDeliveryFixture(t)
	f.approval("too-large")
	f.snapshot.Approvals[0].Title = strings.Repeat("完整审批。", 6000)
	f.poll()
	assertDeliveryTexts(t, f)
	f.b.state.Window.Used = windowSendLimit - 1
	body := "核心结果。\n\n" + strings.Repeat("x", 3000)
	f.add("result", body, resultPriority)
	f.snapshot.Items[0].Artifacts = []api.Artifact{{ID: "fixture-file", Name: "notes.txt"}}
	f.poll()
	const want = "回复节选（非全文）：\n\n核心结果。\n\n-----\n请在桌面 Caelis Bot 查看全文、获取文件（notes.txt）、处理待办审批或问题。"
	assertDeliveryTexts(t, f, want)
	f.reopen()
	f.poll()
	assertDeliveryTexts(t, f, want)
	recoverDelivery(f, "recover")
	assertDeliveryTexts(t, f, append([]string{want}, chunks(body)...)...)
}

func TestDeliverySkipsEmptyExcerptWithoutSendingStandaloneNote(t *testing.T) {
	f := newDeliveryFixture(t)
	f.b.state.Window.Used = windowSendLimit - 1
	f.add("long", strings.Repeat("字", 3000), resultPriority)
	f.poll()
	f.reopen()
	f.poll()
	assertDeliveryTexts(t, f)
	if f.used() != windowSendLimit-1 {
		t.Fatal("empty excerpt spent a slot")
	}
	const result = "下一条有正文的结果。"
	f.add("next", result, resultPriority)
	f.poll()
	assertDeliveryTexts(t, f, result)
}

func TestDeliveryUpgradeClearsFrozenNoticeWithoutReplayingReceipts(t *testing.T) {
	f := newDeliveryFixture(t)
	const oldPrefix = "部分待发更新超出微信队列容量，完整记录保留在桌面同一 Bot 对话。\n\n"
	const accepted = "已经确认的正文。"
	const remaining = "原来没发的正文。"
	f.b.state.Delivery.NotePolicy = 0
	f.b.state.Delivery.Queue = []queuedDelivery{
		{Key: "item:old", Body: oldPrefix + accepted + remaining, Parts: []string{oldPrefix + accepted, remaining}, Priority: resultPriority, InputID: "A"},
		{Key: "item:queued", Body: oldPrefix + "下一条业务正文。", Parts: []string{oldPrefix + "下一条业务正文。"}, Priority: resultPriority, InputID: "A"},
		{Key: "oversized:obsolete", NoticeFor: "approval:obsolete", Body: "旧的独立提示", Priority: resultPriority, InputID: "A"},
	}
	receipt := outbound{State: "accepted", ClientID: "original", Attempts: 1, Digest: textDigest(oldPrefix + accepted)}
	f.b.state.Outputs["item:old:0"] = receipt
	f.b.state.Window.Used = 1
	f.b.state.Window.Replied = true
	if err := f.b.saveLocked(); err != nil {
		t.Fatal(err)
	}
	f.reopen()
	f.poll()
	assertDeliveryTexts(t, f, remaining, "下一条业务正文。")
	f.reopen()
	f.advance(ordinaryDelay)
	f.poll()
	assertDeliveryTexts(t, f, remaining, "下一条业务正文。")
	if !reflect.DeepEqual(f.b.state.Outputs["item:old:0"], receipt) {
		t.Fatal("migration rewrote the original HTTP receipt")
	}
}

func TestDeliveryDiscardedProgressDoesNotDecorateNewReply(t *testing.T) {
	f := newDeliveryFixture(t)
	f.add("first", "正常首条。", resultPriority)
	f.poll()
	f.add("progress", "旧窗口未发送的进展。", progressPriority)
	f.poll()
	f.advance(time.Second)
	f.window("fresh")
	f.reopen()
	f.add("result", "新窗口结果。", resultPriority)
	f.poll()
	assertDeliveryTexts(t, f, "正常首条。", "新窗口结果。")
}

func TestDeliveryFullBodyNearLimitOmitsNoteWithoutSpendingAnotherSlot(t *testing.T) {
	f := newDeliveryFixture(t)
	f.b.state.Window.Used = windowSendLimit - 1
	f.approval("too-large")
	f.snapshot.Approvals[0].Title = strings.Repeat("完整审批。", 6000)
	body := strings.Repeat("原", textChunkBytes/len("原"))
	f.add("near-limit", body, resultPriority)
	f.poll()
	assertDeliveryTexts(t, f, body)
	if f.used() != windowSendLimit {
		t.Fatal("business text did not use the last slot")
	}
	f.reopen()
	f.window("new")
	const next = "新的短结果。"
	f.add("next", next, resultPriority)
	f.poll()
	assertDeliveryTexts(t, f, body, next+"\n\n-----\n请在桌面 Caelis Bot 处理待办审批或问题。")
}

func TestDeliveryUncertainNoteDoesNotRepeatAfterRestart(t *testing.T) {
	f := newDeliveryFixture(t)
	f.approval("too-large")
	f.snapshot.Approvals[0].Title = strings.Repeat("完整审批。", 6000)
	f.hook = func(string) string { return "invalid response" }
	f.add("uncertain", "原结果。", resultPriority)
	f.poll()
	const attempted = "原结果。\n\n-----\n请在桌面 Caelis Bot 处理待办审批或问题。"
	assertDeliveryTexts(t, f, attempted)
	receipt := f.b.state.Outputs["item:uncertain:0"]
	if receipt.State != "unknown" || receipt.Digest != textDigest(attempted) {
		t.Fatal("missing uncertain original intent")
	}

	f.reopen()
	f.window("new")
	f.hook = nil
	f.add("next", "新结果。", resultPriority)
	f.poll()
	assertDeliveryTexts(t, f, attempted, "新结果。")
	if !reflect.DeepEqual(f.b.state.Outputs["item:uncertain:0"], receipt) {
		t.Fatal("uncertain original intent was rewritten")
	}
}

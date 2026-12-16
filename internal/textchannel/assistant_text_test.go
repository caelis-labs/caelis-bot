package textchannel

import (
	"os"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"testing"
)

func TestReadableAssistantText(t *testing.T) {
	const block = "<a2ui>\nroot = Text(\"desktop\")\n</a2ui>"
	const hint = "**Card** · Unavailable"
	example := "```text\n" + block + "\n```"
	indented := "    " + strings.ReplaceAll(block, "\n", "\n    ")
	quote := "> " + strings.ReplaceAll(block, "\n", "\n> ")
	for _, tc := range []struct {
		name, input, want string
		receiving         bool
	}{
		{"complete", "Before\n\n" + block + " \t\n\nAfter", "Before\n\n" + hint + "\n\nAfter", false},
		{"partial", "Before\n\n" + strings.TrimSuffix(block, "</a2ui>"), "Before", true},
		{"partial marker", "<a2u", "", true},
		{"desktop-only", block, hint, false},
		{"closed card while streaming", block, hint, true},
		{"CRLF", strings.ReplaceAll(block, "\n", "\r\n"), hint, false},
		{"lone CR", strings.ReplaceAll(block, "\n", "\r"), hint, false},
		{"literal examples", example + "\n\n" + indented + "\n\n" + quote + "\n\n`<a2ui>`", example + "\n\n" + indented + "\n\n" + quote + "\n\n`<a2ui>`", false},
		{"preserve indentation", indented + "\n\n" + block, indented + "\n\n" + hint, false},
		{"recover heading", strings.TrimSuffix(block, "</a2ui>") + "\n## Keep this\n\n- And this", hint + "\n\n## Keep this\n\n- And this", false},
		{"recover next block", strings.TrimSuffix(block, "</a2ui>") + block + "\n\nAfter", hint + "\n\nAfter", true},
		{"complete malformed", "<a2ui>\ninvalid DSL\n\n## Still inside\n</a2ui>\n\nAfter", hint + "\n\nAfter", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := api.Item{Kind: "assistant", Text: tc.input}
			if tc.receiving {
				item.Status = "inProgress"
			}
			var projector *CardProjector
			if got := projector.ProjectReplyContext(t.Context(), item, nil, false, ProjectionProgress{}).Body; got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBundledCardProjector(t *testing.T) {
	assets := os.DirFS("../../frontend/dist")
	if _, err := os.Stat("../../frontend/dist/a2ui-channel.js"); err != nil {
		t.Skip("build frontend assets first")
	}
	projector := NewCardProjector(assets)
	item := api.Item{Kind: "assistant", Status: "completed", Text: "<a2ui>\nroot = Text(\"Rendered\")\n</a2ui>"}
	if got := projector.ProjectReply(item, nil, false); got != "**Card**\n\nRendered" {
		t.Fatalf("bundled projector: %q", got)
	}
}

func TestBundledReplyCardBudget(t *testing.T) {
	if _, err := os.Stat("../../frontend/dist/a2ui-channel.js"); err != nil {
		t.Skip("build frontend assets first")
	}
	decision, err := os.ReadFile("../../script/fixtures/a2ui/session-decision.a2ui")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := os.ReadFile("../../script/fixtures/a2ui/flow-timeline.a2ui")
	if err != nil {
		t.Fatal(err)
	}
	projector := NewCardProjector(os.DirFS("../../frontend/dist"))
	const block = "<a2ui>\nroot = Text(\"Example\")\n</a2ui>\n\n"
	item := api.Item{Kind: "assistant", Status: "completed", Text: strings.Repeat(block, 6) +
		"<a2ui>\n" + string(decision) + "</a2ui>\n\n" + block + "<a2ui>\n" + string(plan) + "</a2ui>\n\n"}
	nine := projector.ProjectReplyContext(t.Context(), item, nil, true, ProjectionProgress{})
	if !nine.Complete || nine.HasFallback || len(nine.Progress.Cards) != 9 || !strings.Contains(nine.Progress.Cards[6], "Session 自动换新决策") {
		t.Fatalf("nine-card reply lost its seventh card (%d projected)", len(nine.Progress.Cards))
	}
	for _, want := range []string{"下雨 → 3. 改乘地铁", "2026-05-09", "| 30 | 14 km |"} {
		if !strings.Contains(nine.Progress.Cards[8], want) {
			t.Errorf("missing projected data %q", want)
		}
	}
	item.Text += strings.Repeat(block, 3) + strings.Repeat(strings.ReplaceAll(block, "Example", "EXCESS"), 2) + "After"
	for _, chinese := range []bool{true, false} {
		result := projector.ProjectReplyContext(t.Context(), item, nil, chinese, ProjectionProgress{})
		if !result.Complete || result.HasFallback || len(result.Progress.Cards) != 12 || strings.Count(result.Body, "12 cards")+strings.Count(result.Body, "12 张卡片") != 1 ||
			strings.Contains(result.Body, "EXCESS") || !strings.HasSuffix(result.Body, "After") {
			t.Fatalf("reply limit did not preserve prose and a single omission notice (%d projected)", len(result.Progress.Cards))
		}
	}
}

func TestCardLinkProjectionKeepsProseAndFences(t *testing.T) {
	projector := NewCardProjector(os.DirFS("../../frontend/dist"))
	fixture := "../../script/fixtures/a2ui/channel-comparison.a2ui"
	const private = "/Users/synthetic/private/card(draft).a2ui#sha256=abc"
	const report = "/Users/synthetic/private/report.txt"
	const camera = "/Users/synthetic/private/unowned.a2ui"
	file := api.Artifact{ID: "owned", A2UI: true, Name: "comparison.a2ui"}
	source := "Before [ordinary](" + report + ")\n\n[comparison](<" + private + ">)\n\nMiddle [reference][unowned] after.\n\n[unowned]: <" + camera + ">\n\n```md\n[sample](example.a2ui)\n```"
	item := api.Item{Kind: "assistant", Status: "completed", Text: "Before ordinary", ChatText: source,
		Links:     []api.ChatLink{{Destination: private, File: file}, {Destination: report, File: api.Artifact{ID: "ordinary"}}},
		Artifacts: []api.Artifact{file}}
	reads := 0
	body := projector.ProjectReply(item, func(id string) (string, error) {
		reads++
		if id != file.ID {
			t.Fatalf("read unowned link %q", id)
		}
		return fixture, nil
	}, true)
	for _, leak := range []string{private, report, camera, "SYNTHETIC_OBSCURED", "Event("} {
		if strings.Contains(body, leak) {
			t.Fatalf("leaked %q: %s", leak, body)
		}
	}
	if reads != 1 || strings.Count(body, "**卡片**") != 2 || !strings.Contains(body, "**周末工作坊**") ||
		!strings.Contains(body, "Before ordinary") || !strings.Contains(body, "Middle ") ||
		!strings.Contains(body, "[sample](example.a2ui)") || !strings.Contains(body, " after.") {
		t.Fatalf("card link projection changed placement or code: %q (reads %d)", body, reads)
	}
}

func TestBundledChartCardProjection(t *testing.T) {
	if _, err := os.Stat("../../frontend/dist/a2ui-channel.js"); err != nil {
		t.Skip("build frontend assets first")
	}
	projector := NewCardProjector(os.DirFS("../../frontend/dist"))
	file := api.Artifact{ID: "res-card", A2UI: true, Name: "resource-utilization.a2ui"}
	item := api.Item{
		Kind:      "tool",
		Status:    "completed",
		Artifacts: []api.Artifact{file},
	}
	gotZh := projector.ProjectReply(item, func(id string) (string, error) {
		if id != file.ID {
			t.Fatalf("unexpected artifact id %q", id)
		}
		return "../../script/fixtures/a2ui/resource-utilization.a2ui", nil
	}, true)
	for _, want := range []string{
		"**资源利用率与 30 天预测**",
		"上升 4.2 个百分点",
		"| 项目 | 当前利用率 | 30天预测 |",
		"| 内存 | 68.8% | 62.6% |",
		"| CPU | 63.7% | 59.4% |",
		"| Ceph | 56.2% | 60.4% |",
		"| SFS | 33.3% | 30.4% |",
		"| OSS | 0.77% | 0.73% |",
		"| 内存 | 68.8% | 62.6% | -6.2 个百分点 |",
		"| CPU | 63.7% | 59.4% | -4.3 个百分点 |",
		"| Ceph | 56.2% | 60.4% | +4.2 个百分点 |",
		"| SFS | 33.3% | 30.4% | -2.9 个百分点 |",
		"| OSS | 0.77% | 0.73% | -0.04 个百分点 |",
	} {
		if !strings.Contains(gotZh, want) {
			t.Fatalf("resource chart channel projection missing %q:\n%s", want, gotZh)
		}
	}
	for _, leak := range []string{"<a2ui>", "BarChart(", "resource-utilization.a2ui", "+4.2%", "-6.2%", "-4.3%", "-2.9%", "-0.04%", "上升 4.2%"} {
		if strings.Contains(gotZh, leak) {
			t.Fatalf("resource chart channel projection leaked %q:\n%s", leak, gotZh)
		}
	}

	inline := api.Item{
		Kind:   "assistant",
		Status: "completed",
		Text: "Summary\n\n<a2ui>\n" +
			"root = Card(Column([line,pie]))\n" +
			`line = LineChart(title="Latency",categories=["Mon","Tue","Wed","Thu"],series=[{name:"P95",values:[110,95,0.003,123456789.01]}],unit="ms")` + "\n" +
			`pie = PieChart(title="Split",slices=[{label:"Read",value:75},{label:"Write",value:25}],unit="%")` + "\n" +
			"</a2ui>",
	}
	gotEn := projector.ProjectReply(inline, nil, false)
	for _, want := range []string{
		"**Latency**",
		"| Category | P95 |",
		"| Mon | 110 ms |",
		"| Tue | 95 ms |",
		"| Wed | 0.003 ms |",
		"| Thu | 123456789.01 ms |",
		"**Split**",
		"| Item | Value | Share |",
		"| Read | 75% | 75% |",
		"| Write | 25% | 25% |",
	} {
		if !strings.Contains(gotEn, want) {
			t.Fatalf("inline chart channel projection missing %q:\n%s", want, gotEn)
		}
	}
}

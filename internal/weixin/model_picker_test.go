package weixin

import (
	"context"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

func TestWeixinModelTextCodesRequireExplicitConfirmation(t *testing.T) {
	f := newDeliveryFixture(t)
	applied := 0
	f.b.host.Resident = textchannel.ResidentControls{
		Current: func(context.Context) (textchannel.ResidentSelection, error) {
			return textchannel.ResidentSelection{Runtime: "codex", Execution: api.WorkExecutionSettings{Model: "alpha", Effort: "high"}}, nil
		},
		Models: func(context.Context, string) ([]api.ModelOption, error) {
			return []api.ModelOption{{Model: "beta"}}, nil
		},
		Apply: func(_ context.Context, _ textchannel.ResidentSelection, v api.WorkExecutionSettings) error {
			applied++
			if v.Model != "beta" {
				t.Errorf("wrong model %v", v)
			}
			return nil
		},
		Running: func() int { return 1 },
	}
	send := func(id, text string) string {
		t.Helper()
		if !localCommand(text) {
			t.Fatal(text)
		}
		f.window(id)
		f.b.handleLocalCommand(t.Context(), f.p, inbound{ID: id, Text: text})
		got := f.sent()
		if len(got) == 0 {
			t.Fatal("no reply")
		}
		return got[len(got)-1]
	}
	code := func(body, label string) string {
		t.Helper()
		for line := range strings.SplitSeq(body, "\n") {
			if strings.HasSuffix(line, " "+label) {
				return strings.Fields(line)[0]
			}
		}
		t.Fatal(body)
		return ""
	}
	pick := code(send("open", "/model"), "beta")
	if localCommand("1") || !strings.Contains(send("index", "/model 1"), "失效") {
		t.Fatal("unstable option")
	}
	confirm := code(send("pick", "/model "+pick), "确认更改")
	if applied != 0 {
		t.Fatal("committed before confirmation")
	}
	send("confirm", "/model "+confirm)
	send("replay", "/model "+confirm)
	status := send("status", "/status")
	if applied != 1 || !strings.Contains(status, "alpha · high") || !strings.Contains(status, "Worker · 1") || !strings.Contains(status, "本轮微信发送估计") {
		t.Fatal(applied, status)
	}
}

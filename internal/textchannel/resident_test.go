package textchannel

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestResidentStatusAndStableModelOptions(t *testing.T) {
	ctx := t.Context()
	current := ResidentSelection{Runtime: "codex", Revision: 1, Execution: api.WorkExecutionSettings{Model: "old", Effort: "medium", ServiceTier: "fast"}}
	catalog := []api.ModelOption{{Model: "old"}, {Model: "next", Efforts: []string{"medium", "high"}, ServiceTiers: []api.ServiceTier{{ID: "ultrafast"}}}}
	var changes []api.WorkExecutionSettings
	r := ResidentControls{
		Current: func(context.Context) (ResidentSelection, error) { return current, nil },
		Running: func() int { return 2 },
		Windows: func(context.Context) []api.SubscriptionWindow {
			return []api.SubscriptionWindow{{Minutes: 300, Remaining: 13}, {Minutes: 10080, Remaining: 90}}
		},
		Models: func(context.Context, string) ([]api.ModelOption, error) { return catalog, nil },
		Apply: func(_ context.Context, _ ResidentSelection, v api.WorkExecutionSettings) error {
			changes = append(changes, v)
			return nil
		},
	}
	status := r.Status(ctx)
	for _, part := range []string{"old · medium · Fast", "5 小时窗口剩余 13%", "7 天窗口剩余 90%", "Worker · 2"} {
		if !strings.Contains(status, part) {
			t.Fatal(status)
		}
	}
	current.Runtime = "caelis"
	if strings.Contains(r.Status(ctx), "Codex") {
		t.Fatal("quota attributed to unrelated engine")
	}
	current.Runtime = "codex"
	p := new(ModelPicker)
	v := p.Open(ctx, r, "pair")
	old := v.Buttons[1].Code
	stale := func(view ModelView) {
		t.Helper()
		if view.Text != StaleModel {
			t.Fatal(view)
		}
	}
	stale(p.Choose(ctx, r, "other", old))
	stale(new(ModelPicker).Choose(ctx, r, "pair", old))
	catalog[0], catalog[1] = catalog[1], catalog[0]
	catalog[0].Efforts[1] = "low"
	v = p.Choose(ctx, r, "pair", old)
	if v.Buttons[1].Label != "high" {
		t.Fatal(v)
	}
	stale(p.Choose(ctx, r, "pair", old))
	v = p.Choose(ctx, r, "pair", v.Buttons[1].Code)
	if len(v.Buttons) != 3 || v.Buttons[1].Label != "UltraFast" {
		t.Fatal(v)
	}
	v = p.Choose(ctx, r, "pair", v.Buttons[1].Code)
	if !strings.Contains(v.Text, "next · high · UltraFast") || len(changes) > 0 {
		t.Fatal(v, changes)
	}
	confirm := v.Buttons[0].Code
	p.Choose(ctx, r, "pair", confirm)
	stale(p.Choose(ctx, r, "pair", confirm))
	if len(changes) != 1 || changes[0] != (api.WorkExecutionSettings{Model: "next", Effort: "high", ServiceTier: "ultrafast"}) {
		t.Fatal(changes)
	}
	v = p.Open(ctx, r, "pair")
	v = p.Choose(ctx, r, "pair", v.Buttons[1].Code)
	current.Revision++
	stale(p.Choose(ctx, r, "pair", v.Buttons[0].Code))
	v = p.Open(ctx, r, "pair")
	p.draft.deadline = time.Now().Add(-time.Second)
	stale(p.Choose(ctx, r, "pair", v.Buttons[0].Code))
	if len(changes) != 1 {
		t.Fatal(changes)
	}
}

func TestExpiredNativeButtonsCannotCreateReplacementAuthority(t *testing.T) {
	s, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	a := api.Approval{ID: "approval", Status: "pending", Choices: []api.Choice{{ID: "x", Label: "Allow", Scope: "allow_once"}}}
	_, id, err := s.Card(a)
	if err != nil || id == "" || s.BindCard("telegram", "1", "2", a) != nil {
		t.Fatal(err)
	}
	old := s.NativeButtons(a)
	p := s.state.Prompts[id]
	p.IssuedAt = time.Now().Add(-shortIDMaxAge - time.Minute).Unix()
	s.state.Prompts[id] = p
	key := cardKey("telegram", "1", "2")
	card := s.state.Cards[key]
	card.IssuedAt = p.IssuedAt
	s.state.Cards[key] = card
	if len(old) != 1 || len(s.NativeButtons(a)) != 0 || s.ConfirmedCard("telegram", "1", "2", a) || len(s.state.Prompts) != 1 {
		t.Fatal("expired binding reused")
	}
	_, newID, err := s.Card(a)
	if err != nil || newID == id || s.NativeButtons(a)[0].Command == old[0].Command {
		t.Fatal(newID, id, err)
	}
}

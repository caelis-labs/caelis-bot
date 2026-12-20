package codex

import (
	"encoding/json"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/bot"
)

func continuityResident(t *testing.T, engine api.Engine) (*bot.Runtime, *backend.Service) {
	t.Helper()
	root := t.TempDir()
	r, err := bot.NewForRuntime(filepath.Join(root, "bot.json"), "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.BindEngine(engine)
	t.Cleanup(r.Stop)
	service := backend.NewService(engine, func([]string) ([]api.InputFile, error) { return nil, nil }, func([]string) error { return nil }, nil, nil)
	service.SetUserSubmitter(r.SubmitUser)
	service.SetUserActivityObserver(func() func() {
		done, err := r.BeginUserActivity()
		if err != nil {
			t.Error(err)
		}
		return done
	})
	return r, service
}

func TestAcceptedHumanSteeringNeverGetsInterruptedByRetiredDreamCall(t *testing.T) {
	s, f := sessionPair(t, "block")
	s.mu.Lock()
	s.run, s.lastTurn = "run-native", "run-native"
	s.runs[s.run] = "inProgress"
	s.state.Phase = "working"
	s.binding.Context.Injected = true
	s.update()
	s.mu.Unlock()
	var steering, interrupts atomic.Int32
	f.mu.Lock()
	f.handle = func(m wireMessage) (any, bool) {
		if m.Method == "turn/steer" {
			steering.Add(1)
		}
		if m.Method == "turn/interrupt" {
			interrupts.Add(1)
		}
		return nil, false
	}
	f.mu.Unlock()
	call := api.ToolInvocation{Provider: "codex", CallID: "stale-dream", Session: "thread-native", Turn: "run-native"}
	r, service := continuityResident(t, s)
	input := api.Submission{ID: "human-correction", Text: "Stop that plan. Keep the original records and wait for my review."}
	if receipt, err := service.Submit(t.Context(), input); err != nil || receipt.Outcome != "accepted" {
		t.Fatal(receipt, err)
	}
	result := r.CallTool(api.WithToolInvocation(t.Context(), call), "bot_dream", json.RawMessage(`{"handoff":"Old goal."}`))
	if !result.IsError {
		t.Fatal("retired tool accepted after correction")
	}
	if steering.Load() != 1 || interrupts.Load() != 0 || s.ConversationState().Session != call.Session {
		t.Fatal("human message replayed or interrupted", steering.Load(), interrupts.Load())
	}
	f.mu.Lock()
	inputJSON := string(f.lastParams["input"])
	f.mu.Unlock()
	var parts []struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(inputJSON), &parts); err != nil || len(parts) != 1 || parts[0].Text != input.Text {
		t.Fatal("human text changed", inputJSON, err)
	}
}

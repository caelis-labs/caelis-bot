package backend

import (
	"context"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

type predictionEngine struct {
	snapshotEngine
	sample func(context.Context, api.SampleRequest) (api.SampleResult, error)
}

func (e predictionEngine) ComposerSnapshot() api.Snapshot { return e.value }

func (e predictionEngine) Sample(ctx context.Context, r api.SampleRequest) (api.SampleResult, error) {
	return e.sample(ctx, r)
}

func (e predictionEngine) PredictionTarget(key string) (string, string) {
	if key == e.value.LastReceipt.ID {
		return key, ""
	}
	return "", ""
}
func (e predictionEngine) StorePrediction(key, text string) bool { return true }

func (predictionEngine) RetirePrediction() {}

func TestPredictionAdmission(t *testing.T) {
	const id = "composer-input"
	ok := api.Snapshot{LastReceipt: api.Receipt{ID: id}}
	calls := 0
	e := predictionEngine{snapshotEngine{value: ok}, func(_ context.Context, r api.SampleRequest) (api.SampleResult, error) {
		calls++
		if r.Model != "" || r.Effort != "" || r.RequestID != id || r.Prompt == "" || r.Source != "composer_predictions" {
			t.Fatal("wrong prediction request")
		}
		text := `{"suggestion":"  继续吧  "}`
		return api.SampleResult{Text: &text}, nil
	}}
	s := NewService(e, nil, nil, nil, nil)
	if s.ComposerPrediction(t.Context(), s.processEpoch, "old") != "" {
		t.Fatal("history triggered")
	}

	if s.ComposerPrediction(t.Context(), "old", id) != "" || s.ComposerPrediction(t.Context(), s.processEpoch, id) != "继续吧" {
		t.Fatal("wrong session")
	}

	if s.ComposerPrediction(t.Context(), s.processEpoch, id) != "" || calls != 1 {
		t.Fatal("duplicate sample")
	}
}

func TestPredictionCancel(t *testing.T) {
	for _, reason := range []string{"input", "switch"} {
		started := make(chan struct{})
		e := predictionEngine{snapshotEngine{value: api.Snapshot{Connection: "ready", CanSend: true, Phase: "completed", LastReceipt: api.Receipt{ID: "id", Outcome: "accepted"}}}, func(ctx context.Context, _ api.SampleRequest) (api.SampleResult, error) {
			close(started)
			<-ctx.Done()
			text := `{"suggestion":"late"}`
			return api.SampleResult{Text: &text}, nil
		}}
		s := NewService(e, nil, nil, nil, nil)

		done := make(chan string, 1)
		go func() { done <- s.ComposerPrediction(t.Context(), s.processEpoch, "id") }()
		<-started
		switch reason {
		case "input":
			s.CancelComposerPrediction("id")
		case "switch":
			s.setEngine(snapshotEngine{})
		}
		if <-done != "" {
			t.Fatal("accepted after " + reason)
		}
	}
}

func TestSuggestion(t *testing.T) {
	for _, s := range []string{"plain", `{"suggestion":"a\nb"}`, `{"suggestion":"/command"}`, `{"suggestion":"\u202eabc"}`, `{"suggestion":"` + strings.Repeat("x", 161) + `"}`} {
		if suggestion(s) != "" {
			t.Fatal("invalid preview")
		}
	}
}

type otherSampler struct{ snapshotEngine }

func (otherSampler) Sample(context.Context, api.SampleRequest) (api.SampleResult, error) {
	panic("non-Codex runtime sampled")
}
func TestPredictionGenericSamplerIsInsufficient(t *testing.T) {
	s := NewService(otherSampler{}, nil, nil, nil, nil)
	if s.ComposerPrediction(t.Context(), s.processEpoch, "key") != "" {
		t.Fatal("non-Codex prediction")
	}
}

func TestPredictionEmptyOrFailureConsumed(t *testing.T) {
	for _, err := range []error{nil, context.Canceled} {
		calls := 0
		e := predictionEngine{snapshotEngine{value: api.Snapshot{LastReceipt: api.Receipt{ID: "key"}}}, func(context.Context, api.SampleRequest) (api.SampleResult, error) {
			calls++
			return api.SampleResult{}, err
		}}
		s := NewService(e, nil, nil, nil, nil)
		for range 3 {
			s.ComposerPrediction(t.Context(), s.processEpoch, "key")
			s.CancelComposerPrediction("key")
		}
		if calls != 1 {
			t.Fatal("attempts", calls)
		}
	}
}

func TestPredictionCancellationOvertakesStart(t *testing.T) {
	e := predictionEngine{snapshotEngine{value: api.Snapshot{LastReceipt: api.Receipt{ID: "key"}}}, func(context.Context, api.SampleRequest) (api.SampleResult, error) {
		t.Fatal("started after cancel")
		return api.SampleResult{}, nil
	}}
	s := NewService(e, nil, nil, nil, nil)
	s.CancelComposerPrediction("key")
	s.ComposerPrediction(t.Context(), s.processEpoch, "key")
}

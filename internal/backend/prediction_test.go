package backend

import (
	"context"
	"path/filepath"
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

func enablePredictions(t *testing.T, s *Service) {
	t.Helper()
	if err := s.ConfigurePredictions(filepath.Join(t.TempDir(), "predictions.json")); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPredictionsEnabled(true); err != nil {
		t.Fatal(err)
	}
}

func TestPredictionAdmission(t *testing.T) {
	const id = "composer-input"
	ok := api.Snapshot{LastReceipt: api.Receipt{ID: id}}
	calls := 0
	e := predictionEngine{snapshotEngine{value: ok}, func(_ context.Context, r api.SampleRequest) (api.SampleResult, error) {
		calls++
		if r.Model != "" || r.Effort != "" || r.RequestID != id || r.Prompt == "" || r.Source != "composer_predictions" || r.GenerationTrigger != "live" {
			t.Fatal("wrong prediction request")
		}
		text := `{"suggestion":"  继续吧  "}`
		return api.SampleResult{Text: &text}, nil
	}}
	s := NewService(e, nil, nil, nil, nil)
	if s.PredictionsEnabled() || s.ComposerPrediction(t.Context(), s.processEpoch, id, true) != "" || calls != 0 {
		t.Fatal("default sampled")
	}
	enablePredictions(t, s)
	restored := NewService(e, nil, nil, nil, nil)
	if err := restored.ConfigurePredictions(s.predictionFile); err != nil || !restored.PredictionsEnabled() {
		t.Fatal("preference missing", err)
	}
	if s.ComposerPrediction(t.Context(), s.processEpoch, "old", true) != "" {
		t.Fatal("history triggered")
	}

	if err := s.SetPredictionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	if s.ComposerPrediction(t.Context(), s.processEpoch, id, true) != "" || calls != 0 {
		t.Fatal("disabled state sampled")
	}
	reloaded := NewService(e, nil, nil, nil, nil)
	if err := reloaded.ConfigurePredictions(s.predictionFile); err != nil || reloaded.PredictionsEnabled() {
		t.Fatal("disabled preference lost", err)
	}
	if err := s.SetPredictionsEnabled(true); err != nil {
		t.Fatal(err)
	}
	if s.ComposerPrediction(t.Context(), "old", id, true) != "" || s.ComposerPrediction(t.Context(), s.processEpoch, id, true) != "继续吧" {
		t.Fatal("wrong session")
	}

	if s.ComposerPrediction(t.Context(), s.processEpoch, id, true) != "" || calls != 1 {
		t.Fatal("duplicate sample")
	}
}

func TestPredictionCancel(t *testing.T) {
	for _, reason := range []string{"input", "switch", "disable"} {
		started := make(chan struct{})
		e := predictionEngine{snapshotEngine{value: api.Snapshot{Connection: "ready", CanSend: true, Phase: "completed", LastReceipt: api.Receipt{ID: "id", Outcome: "accepted"}}}, func(ctx context.Context, _ api.SampleRequest) (api.SampleResult, error) {
			close(started)
			<-ctx.Done()
			text := `{"suggestion":"late"}`
			return api.SampleResult{Text: &text}, nil
		}}
		s := NewService(e, nil, nil, nil, nil)
		enablePredictions(t, s)

		done := make(chan string, 1)
		go func() { done <- s.ComposerPrediction(t.Context(), s.processEpoch, "id", true) }()
		<-started
		switch reason {
		case "input":
			s.CancelComposerPrediction("id")
		case "disable":
			if err := s.SetPredictionsEnabled(false); err != nil {
				t.Fatal(err)
			}
			if err := s.SetPredictionsEnabled(true); err != nil {
				t.Fatal(err)
			}
		case "switch":
			s.setEngine(snapshotEngine{})
		}
		if <-done != "" {
			t.Fatal("accepted after " + reason)
		}
		if reason == "disable" && s.ComposerPrediction(t.Context(), s.processEpoch, "id", true) != "" {
			t.Fatal("revived canceled result")
		}
	}
}

func TestSuggestionPreservesCompleteMessages(t *testing.T) {
	for _, want := range []string{
		"等 CI 通过后再合并，然后继续发布。如果有检查失败，先停下来告诉我。",
		"按刚才的方案实施，改完跑一下 go test ./...，再回归一下之前失败的场景。",
		"你说取消后不会再显示旧结果，但如果服务端已经返回、前端还没处理，这时切换会话再切回来，靠什么保证迟到的响应不会覆盖新草稿？这个时序有测试吗？",
		strings.Repeat("测", 511) + "𠮷",
	} {
		if got := suggestion(`{"suggestion":"` + want + `"}`); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestSuggestionRejectsInvalidMessages(t *testing.T) {
	for _, s := range []string{
		"plain", `{"suggestion":""}`, `{"suggestion":"a\nb"}`, `{"suggestion":"a\tb"}`,
		`{"suggestion":" /command"}`, `{"suggestion":"\u202eabc"}`,
		`{"suggestion":"a\u2028b"}`, `{"suggestion":"a\u2029b"}`,
		`{"suggestion":"` + strings.Repeat("测", 512) + `𠮷"}`,
	} {
		if got := suggestion(s); got != "" {
			t.Errorf("unexpected preview %q", got)
		}
	}
}

type otherSampler struct{ snapshotEngine }

func (otherSampler) Sample(context.Context, api.SampleRequest) (api.SampleResult, error) {
	panic("non-Codex runtime sampled")
}
func TestPredictionGenericSamplerIsInsufficient(t *testing.T) {
	s := NewService(otherSampler{}, nil, nil, nil, nil)
	enablePredictions(t, s)
	if s.ComposerPrediction(t.Context(), s.processEpoch, "key", true) != "" {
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
		enablePredictions(t, s)
		for range 3 {
			s.ComposerPrediction(t.Context(), s.processEpoch, "key", true)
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
	enablePredictions(t, s)
	s.CancelComposerPrediction("key")
	s.ComposerPrediction(t.Context(), s.processEpoch, "key", true)
}

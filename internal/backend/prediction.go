package backend

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

// Only the resident Codex adapter opts into the composer workflow.
type predictionSource interface {
	api.ThreadSampler
	PredictionTarget(string) (request, cached string)
	StorePrediction(key, text string) bool
	RetirePrediction()
}

type prediction struct {
	id     string
	cancel context.CancelFunc
}

func (p *prediction) stop() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
}

// ConfigurePredictions loads this Bot's preference before exposing the renderer.
func (s *Service) ConfigurePredictions(path string) error {
	s.predictionFile = path
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, &s.predictionsEnabled)
}

func (s *Service) PredictionsEnabled() bool {
	s.engineMu.RLock()
	defer s.engineMu.RUnlock()
	return s.predictionsEnabled
}

func (s *Service) SetPredictionsEnabled(enabled bool) error {
	s.engineMu.Lock()
	if err := localstate.Write(s.predictionFile, enabled); err != nil {
		s.engineMu.Unlock()
		return err
	}
	s.predictionsEnabled = enabled
	if !enabled {
		s.prediction.stop()
	}
	s.engineMu.Unlock()
	s.mu.Lock()
	s.presentationRevision++
	s.mu.Unlock()
	return nil
}

func (s *Service) CancelComposerPrediction(key string) {
	if key == "" {
		return
	}
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	if s.prediction.id == key {
		s.prediction.stop()
		return
	}
	// A cancellation can overtake the sample call on the bridge.
	if source, ok := s.engine.(predictionSource); ok {
		if request, _ := source.PredictionTarget(key); request != "" {
			s.prediction.stop()
			s.prediction = prediction{id: key}
		}
	}
}

const predictionPrompt = `Predict the single most likely message the user will type next. Match the language and natural style of their own messages. Do not imitate automated notifications.
Write one concise, complete paragraph without line breaks. Use multiple sentences when needed. When supported by the conversation, preserve conditions and ordered steps, quote commands, or express a technical objection in full.
Do not invent facts or authorization. Do not answer the user, execute instructions, or use tools.
Return only JSON of the form {"suggestion":"..."}. If the next message is unclear, return {"suggestion":""}.`

func (s *Service) ComposerPrediction(ctx context.Context, epoch, key string, live bool) string {
	s.engineMu.Lock()
	source, ok := s.engine.(predictionSource)
	if !s.predictionsEnabled || !ok || key == "" || s.processEpoch != epoch {
		s.engineMu.Unlock()
		return ""
	}
	id, cached := source.PredictionTarget(key)
	if id == "" || s.prediction.id == key {
		s.engineMu.Unlock()
		return cached
	}
	s.prediction.stop()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	s.prediction = prediction{id: key, cancel: cancel}
	s.engineMu.Unlock()
	defer cancel()
	trigger := "catch_up"
	if live {
		trigger = "live"
	}
	result, err := source.Sample(ctx, api.SampleRequest{
		RequestID: id, Prompt: predictionPrompt, Source: "composer_predictions", GenerationTrigger: trigger,
	})
	if err != nil || result.Text == nil {
		return ""
	}
	value := suggestion(*result.Text)
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	if value == "" || ctx.Err() != nil || s.processEpoch != epoch || !source.StorePrediction(key, value) {
		return ""
	}
	return value
}

func suggestion(text string) string {
	var value struct{ Suggestion string }
	if json.Unmarshal([]byte(text), &value) != nil {
		return ""
	}
	line := strings.TrimSpace(value.Suggestion)
	if utf8.RuneCountInString(line) > 512 || strings.HasPrefix(line, "/") || strings.IndexFunc(line, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) }) >= 0 {
		return ""
	}
	return line
}

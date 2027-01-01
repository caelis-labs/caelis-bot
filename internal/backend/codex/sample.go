package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

var errSampleUnavailable = errors.New("thread sample unavailable")

// Called under s.mu, including before a new dispatch and during rebind.
func (s *Session) invalidateSample() {
	if s.sampleCancel != nil {
		s.sampleCancel()
		s.sampleScope, s.sampleCancel = nil, nil
	}
	s.liveRequest, s.liveTurn = "", ""
	s.predictionThread = ""
}

func (s *Session) Sample(ctx context.Context, r api.SampleRequest) (api.SampleResult, error) {
	s.mu.Lock()
	c, thread, turn := s.client, s.binding.ThreadID, s.lastTurn
	if c == nil || s.workerOnly || !s.state.CanSend || thread == "" || turn == "" || !terminal(s.runs[turn]) || strings.TrimSpace(r.Prompt) == "" ||
		r.ExpectedTurnKey != "" && r.ExpectedTurnKey != opaque(turn) ||
		r.RequestID != "" && (r.RequestID != s.liveRequest || s.liveTurn != turn || s.runs[turn] != "completed") {
		s.mu.Unlock()
		return api.SampleResult{}, errSampleUnavailable
	}
	// Independent consumers can sample the same turn without cancelling each
	// other. A new dispatch invalidates every request on the old context.
	if s.sampleScope == nil {
		s.sampleScope, s.sampleCancel = context.WithCancel(s.life)
	}
	scope := s.sampleScope
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	stop := context.AfterFunc(scope, cancel)
	s.mu.Unlock()
	defer stop()
	defer cancel()
	result, err := c.rpc.sample(ctx, thread, turn, r)
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return api.SampleResult{}, ctx.Err()
	}
	if scope.Err() != nil || s.client != c || s.binding.ThreadID != thread || s.lastTurn != turn || !s.state.CanSend {
		return api.SampleResult{}, context.Canceled
	}
	return result, err
}

// Deliver on a separate goroutine so even a stalled consumer cannot block
// the connection reader or delay approvals. Coalesce bursts within the native limit.
type sampleStream struct {
	wake    chan struct{}
	pending strings.Builder
	bytes   int
}

func (t *transport) sampleDelta(raw json.RawMessage) {
	var d struct {
		RequestID json.RawMessage
		Delta     string
	}
	if json.Unmarshal(raw, &d) != nil || d.Delta == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	id := string(d.RequestID)
	if stream := t.samples[id]; stream != nil && t.pending[id] != nil {
		stream.bytes += len(d.Delta)
		if stream.bytes <= 64<<10 {
			stream.pending.WriteString(d.Delta)
		}
		select {
		case stream.wake <- struct{}{}:
		default:
		}
	}
}

func (t *transport) cancelSample(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = t.observe(ctx, "thread/sample/cancel", map[string]any{"requestId": json.RawMessage(id)})
}

func (t *transport) sample(ctx context.Context, thread, turn string, r api.SampleRequest) (api.SampleResult, error) {
	var zero api.SampleResult
	if t.sampleUnsupported.Load() {
		return zero, errSampleUnavailable
	}
	params := map[string]any{"threadId": thread, "expectedTurnId": turn, "prompt": r.Prompt, "interruptOnCancel": true, "disableMcp": true}
	if r.Model != "" {
		params["model"] = r.Model
	}
	if r.Effort != "" {
		params["effort"] = r.Effort
	}
	if r.Source != "" {
		params["threadSource"] = r.Source
		params["turnTrigger"] = r.Source
	}
	if r.Source == "composer_predictions" {
		metadata := map[string]string{
			"prediction_source_thread_id": thread,
			"prediction_source_turn_id":   turn,
		}
		if r.GenerationTrigger == "live" || r.GenerationTrigger == "catch_up" {
			metadata["prediction_trigger"] = r.GenerationTrigger
		}
		params["responsesapiClientMetadata"] = metadata
	}
	var stream *sampleStream
	if r.Deltas != nil {
		params["stream"] = true
		stream = &sampleStream{wake: make(chan struct{}, 1)}
		done := make(chan struct{})
		go t.forwardSample(ctx, stream, r.Deltas, done)
		defer func() { close(stream.wake); <-done }()
	}
	raw, err := t.request(ctx, "thread/sample", params, true, stream)
	if native, ok := errors.AsType[*NativeError](err); ok && native.Code == -32601 {
		t.sampleUnsupported.Store(true)
	}
	if err != nil {
		return zero, err
	}
	var result api.SampleResult
	if json.Unmarshal(raw, &result) != nil || result.SourceTurnID != turn || result.ResponseID == "" {
		return zero, ErrProtocol
	}
	return result, nil
}

func (t *transport) forwardSample(ctx context.Context, stream *sampleStream, out chan<- string, done chan struct{}) {
	defer close(done)
	for {
		select {
		case <-ctx.Done():
			return
		case _, open := <-stream.wake:
			t.mu.Lock()
			delta := stream.pending.String()
			stream.pending.Reset()
			t.mu.Unlock()
			if delta != "" {
				select {
				case out <- delta:
				case <-ctx.Done():
					return
				}
			}
			if !open {
				return
			}
		}
	}
}

// Only the result can survive a restart. The right to sample comes exclusively
// from a fresh foreground dispatch on this connection.
type predictionRecord struct {
	Key  string `json:"key"`
	Text string `json:"text"`
}

func (s *Session) predictionKeyLocked() string {
	if s.predictionThread == "" && s.binding.Prediction == nil {
		return ""
	}
	if s.workerOnly || !s.state.CanSend || s.state.Phase != "completed" || s.run != "" ||
		s.binding.ThreadID == "" || s.lastTurn == "" || s.runs[s.lastTurn] != "completed" ||
		s.state.Maintenance != "" || s.state.Scheduled || s.state.CurrentTurn != "" {
		return ""
	}
	if s.client != nil && s.client.rpc.sampleUnsupported.Load() {
		return ""
	}
	account := s.predictionAccount
	if account == "" {
		account = fmt.Sprintf("%s:%d", s.instance, s.epoch)
	}
	key := opaque(account, s.binding.ThreadID, s.lastTurn)
	if p := s.binding.Prediction; p != nil && p.Key == key {
		return key
	}
	r := s.state.LastReceipt
	if s.predictionThread == s.binding.ThreadID && s.liveRequest != "" && s.liveTurn == s.lastTurn &&
		!r.Replayed && r.ID == s.liveRequest && r.Outcome == "accepted" {
		return key
	}
	return ""
}

func (s *Session) PredictionTarget(key string) (request, cached string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if key == "" || key != s.predictionKeyLocked() {
		return "", ""
	}
	if p := s.binding.Prediction; p != nil && p.Key == key {
		return "", p.Text
	}
	return s.liveRequest, ""
}

func (s *Session) StorePrediction(key, text string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if key == "" || key != s.predictionKeyLocked() {
		return false
	}
	s.binding.Prediction = &predictionRecord{key, text}
	_ = s.save()
	return true
}

// RetirePrediction invalidates the outgoing Runtime, including a dispatch
// that has not received its native turn ID yet.
func (s *Session) RetirePrediction() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.predictionGeneration++
	if s.predictionThread == "" && s.binding.Prediction == nil {
		return
	}
	s.predictionThread = ""
	if s.binding.Prediction != nil {
		s.binding.Prediction = nil
		_ = s.save()
	}
	s.update()
}

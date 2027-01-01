package codex

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestSampleStreamAndFinal(t *testing.T) {
	rpc, server := pair(t)
	ctx := testContext(t)
	deltas := make(chan string)
	done := make(chan error, 1)
	go func() {
		v, err := rpc.sample(ctx, "root", "turn", api.SampleRequest{Prompt: "custom", Model: "custom-model", Effort: "high", Deltas: deltas})
		if err == nil && (v.Text != nil || v.InputTokens == nil || *v.InputTokens != 11 || v.CachedInputTokens == nil || *v.CachedInputTokens != 5 || v.OutputTokens == nil || *v.OutputTokens != 2) {
			err = ErrProtocol
		}
		done <- err
	}()
	m := readWire(t, json.NewDecoder(server))
	var p map[string]any
	if m.Method != "thread/sample" || json.Unmarshal(m.Params, &p) != nil || p["threadId"] != "root" || p["expectedTurnId"] != "turn" || p["prompt"] != "custom" || p["model"] != "custom-model" || p["effort"] != "high" || p["responsesapiClientMetadata"] != nil || p["stream"] != true {
		t.Fatal("wrong sample")
	}
	for _, id := range []string{`"1"`, string(m.ID)} {
		writeWire(t, server, wireMessage{Method: "thread/sample/textDelta", Params: json.RawMessage(`{"requestId":` + id + `,"delta":"partial"}`)})
	}
	select {
	case text := <-deltas:
		if text != "partial" {
			t.Fatal("mixed streams")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	writeWire(t, server, wireMessage{ID: m.ID, Result: json.RawMessage(`{"sourceTurnId":"turn","responseId":"r","text":null,"inputTokens":11,"cachedInputTokens":5,"outputTokens":2}`)})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestSampleUnknownTriggerOmitted(t *testing.T) {
	rpc, server := pair(t)
	ctx := testContext(t)
	done := make(chan error, 1)
	go func() {
		_, err := rpc.sample(ctx, "root", "turn", api.SampleRequest{Prompt: "test", Source: "composer_predictions", GenerationTrigger: "unknown"})
		done <- err
	}()
	m := readWire(t, json.NewDecoder(server))
	var p struct{ ResponsesapiClientMetadata map[string]string }
	if json.Unmarshal(m.Params, &p) != nil || !maps.Equal(p.ResponsesapiClientMetadata, map[string]string{
		"prediction_source_thread_id": "root", "prediction_source_turn_id": "turn",
	}) {
		t.Fatal("unexpected prediction metadata")
	}
	writeWire(t, server, wireMessage{ID: m.ID, Result: raw(map[string]string{"sourceTurnId": "turn", "responseId": "r"})})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestSampleCancelOnNewTurnAndIgnoreLateResult(t *testing.T) {
	rpc, server := pair(t)
	ctx := testContext(t)
	s := NewSession(SessionOptions{StateFile: t.TempDir() + "/binding"})
	s.client = &Client{rpc: rpc}
	s.binding.ThreadID = "root"
	s.lastTurn = "turn"
	s.runs["turn"] = "completed"
	s.state.Connection = "ready"
	s.update()
	done := make(chan error, 1)
	go func() {
		_, err := s.Sample(ctx, api.SampleRequest{Prompt: "test", ExpectedTurnKey: opaque("turn")})
		done <- err
	}()
	d := json.NewDecoder(server)
	m := readWire(t, d)
	var p map[string]any
	if json.Unmarshal(m.Params, &p) != nil || p["effort"] != nil || p["model"] != nil || p["stream"] != nil {
		t.Fatal("expected inheritance")
	}
	s.mu.Lock()
	s.binding.Pending = &pendingSubmission{ID: "next"}
	s.update()
	s.mu.Unlock()
	cancel := readWire(t, d)
	if cancel.Method != "thread/sample/cancel" || string(cancel.Params) != `{"requestId":`+string(m.ID)+`}` {
		t.Fatal("wrong cancellation target")
	}
	writeWire(t, server, wireMessage{ID: m.ID, Result: json.RawMessage(`{"sourceTurnId":"turn","responseId":"r","text":"late"}`)})
	writeWire(t, server, wireMessage{ID: cancel.ID, Result: json.RawMessage("{}")})
	if !errors.Is(<-done, context.Canceled) {
		t.Fatal("late delivery")
	}
	go func() { _, err := rpc.call(ctx, "thread/read", nil); done <- err }()
	next := readWire(t, d)
	writeWire(t, server, wireMessage{ID: next.ID, Result: json.RawMessage("{}")})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestSampleUnsupportedAndStale(t *testing.T) {
	rpc, server := pair(t)
	ctx := testContext(t)
	d := json.NewDecoder(server)
	done := make(chan error, 1)
	sample := func() { _, err := rpc.sample(ctx, "source", "turn", api.SampleRequest{Prompt: "test"}); done <- err }
	go sample()
	m := readWire(t, d)
	writeWire(t, server, wireMessage{ID: m.ID, Result: json.RawMessage(`{"sourceTurnId":"another","responseId":"r","text":"wrong"}`)})
	if !errors.Is(<-done, ErrProtocol) {
		t.Fatal("stale result")
	}
	go sample()
	m = readWire(t, d)
	writeWire(t, server, wireMessage{ID: m.ID, Error: &NativeError{Code: -32601, Message: "unsupported"}})
	if <-done == nil {
		t.Fatal("accepted unsupported")
	}
	sample()
	if !errors.Is(<-done, errSampleUnavailable) {
		t.Fatal("retried unsupported method")
	}
}

func TestPredictionNoOpportunity(t *testing.T) {
	for _, mode := range []string{"background", "unsupported"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := sessionPair(t, "early-terminal")
			if mode == "unsupported" {
				s.mu.Lock()
				s.client.rpc.sampleUnsupported.Store(true)
				s.mu.Unlock()
			}
			receipt, err := s.Submit(testContext(t), api.Submission{ID: mode, Text: "synthetic", Foreground: mode == "unsupported"}, nil)
			if err != nil || receipt.Outcome != "accepted" {
				t.Fatal("submit failed", err)
			}
			v := awaitState(t, s, func(v api.Snapshot) bool { return v.Phase == "completed" })
			if v.PredictionKey != "" {
				t.Fatal("ineligible completion exposed a prediction key")
			}
		})
	}
}

func TestSampleLiveComposerOnly(t *testing.T) {
	for _, trigger := range []string{"live", "catch_up"} {
		t.Run(trigger, func(t *testing.T) { testComposerSample(t, trigger) })
	}
}

func testComposerSample(t *testing.T, trigger string) {
	session, fixture := sessionPair(t, "early-terminal")
	service := backend.NewService(session, func([]string) ([]api.InputFile, error) { return nil, nil }, func([]string) error { return nil }, nil, nil)
	ctx := testContext(t)
	if err := service.ConfigurePredictions(filepath.Join(t.TempDir(), "prediction.json")); err != nil {
		t.Fatal(err)
	}
	if err := service.SetPredictionsEnabled(true); err != nil {
		t.Fatal(err)
	}
	const id = "local-composer"
	receipt, err := service.Submit(ctx, api.Submission{ID: id, Text: "synthetic", Foreground: true})
	if err != nil || receipt.Outcome != "accepted" {
		t.Fatal("submit failed", err)
	}
	before := awaitState(t, session, func(v api.Snapshot) bool { return v.Phase == "completed" })
	var calls atomic.Int32
	fixture.mu.Lock()
	fixture.handle = func(m wireMessage) (any, bool) {
		if m.Method != "thread/sample" {
			return nil, false
		}
		calls.Add(1)
		var p struct {
			ThreadID, ExpectedTurnID, ThreadSource, TurnTrigger string
			ResponsesapiClientMetadata                          map[string]string
		}
		if json.Unmarshal(m.Params, &p) != nil || p.ThreadID != "thread-native" || p.ExpectedTurnID != "run-native" || p.ThreadSource != "composer_predictions" || p.TurnTrigger != p.ThreadSource ||
			!maps.Equal(p.ResponsesapiClientMetadata, map[string]string{
				"prediction_source_thread_id": "thread-native", "prediction_source_turn_id": "run-native", "prediction_trigger": trigger,
			}) {
			t.Error("incorrect target")
		}
		return map[string]string{"sourceTurnId": "run-native", "responseId": "response", "text": `{"suggestion":"next"}`}, true
	}
	fixture.mu.Unlock()
	epoch := service.ComposerSnapshot().ProcessEpoch
	key := before.PredictionKey
	if key == "" {
		t.Fatalf("no key %s %v", before.Phase, before.CanSend)
	}
	if got := service.ComposerPrediction(ctx, epoch, key, trigger == "live"); got != "next" {
		t.Fatal("missing prediction")
	}
	if err := service.SetPredictionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	if service.ComposerSnapshot().PredictionKey != "" || service.ComposerPrediction(ctx, epoch, key, true) != "" {
		t.Fatal("disabled preview")
	}
	if err := service.SetPredictionsEnabled(true); err != nil {
		t.Fatal(err)
	}
	if service.ComposerSnapshot().PredictionKey != key || service.ComposerPrediction(ctx, epoch, key, true) != "next" || calls.Load() != 1 {
		t.Fatal("duplicate")
	}
	if after := session.Snapshot(); after.Revision != before.Revision || len(after.Items) != len(before.Items) {
		t.Fatal("sample changed source")
	}
	session.mu.Lock()
	session.workerOnly = true
	session.mu.Unlock()
	if _, err := session.Sample(ctx, api.SampleRequest{RequestID: id, Prompt: "test"}); !errors.Is(err, errSampleUnavailable) {
		t.Fatal("sampled worker")
	}
	session.mu.Lock()
	session.workerOnly = false
	session.invalidateSample()
	session.mu.Unlock()
	if _, err := session.Sample(ctx, api.SampleRequest{RequestID: id, Prompt: "test"}); !errors.Is(err, errSampleUnavailable) {
		t.Fatal("sampled replay")
	}
}

func TestSampleBlockedConsumerDoesNotHoldMainConnection(t *testing.T) {
	rpc, server := pair(t)
	ctx := testContext(t)
	sampleCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := rpc.sample(sampleCtx, "root", "turn", api.SampleRequest{Prompt: "custom", Deltas: make(chan string)})
		done <- err
	}()
	d := json.NewDecoder(server)
	sample := readWire(t, d)
	writeWire(t, server, wireMessage{Method: "thread/sample/textDelta", Params: raw(map[string]any{"requestId": sample.ID, "delta": "pending"})})
	main := make(chan error, 1)
	go func() { _, err := rpc.call(ctx, "thread/read", nil); main <- err }()
	read := readWire(t, d)
	writeWire(t, server, wireMessage{ID: read.ID, Result: json.RawMessage("{}")})
	if err := <-main; err != nil {
		t.Fatal(err)
	}
	cancel()
	stop := readWire(t, d)
	if stop.Method != "thread/sample/cancel" {
		t.Fatal("cancel missing")
	}
	writeWire(t, server, wireMessage{ID: stop.ID, Result: json.RawMessage("{}")})
	if !errors.Is(<-done, context.Canceled) {
		t.Fatal("cancel not delivered")
	}
	if _, err := rpc.sample(sampleCtx, "root", "turn", api.SampleRequest{Prompt: "already cancelled"}); !errors.Is(err, context.Canceled) {
		t.Fatal("dispatched after cancellation")
	}
}

func TestPredictionBindingRestore(t *testing.T) {
	opts := SessionOptions{StateFile: t.TempDir() + "/binding.json"}
	load := func(account, thread, turn string) *Session {
		s := NewSession(opts)
		t.Cleanup(s.cancelLife)
		s.predictionAccount = account
		s.binding.ThreadID = thread
		s.lastTurn = turn
		s.runs[turn] = "completed"
		s.state = api.Snapshot{Connection: "ready", Phase: "completed", LastReceipt: api.Receipt{ID: "same", Outcome: "accepted"}}
		s.update()
		return s
	}
	s := load("A", "root", "latest")
	if s.state.PredictionKey != "" {
		t.Fatal("history armed")
	}
	s.predictionThread, s.liveRequest, s.liveTurn = "root", "same", "latest"
	s.update()
	key := s.state.PredictionKey
	if key == "" || !s.StorePrediction(key, "next") {
		t.Fatal("missing foreground state")
	}
	for _, v := range [][3]string{{"B", "root", "latest"}, {"A", "other", "latest"}, {"A", "root", "new"}, {"", "root", "latest"}} {
		other := load(v[0], v[1], v[2])
		if id, text := other.PredictionTarget(key); id != "" || text != "" || other.state.PredictionKey != "" {
			t.Fatal("wrong owner", v)
		}
	}
	restored := load("A", "root", "latest")
	if id, text := restored.PredictionTarget(key); id != "" || text != "next" {
		t.Fatal("did not restore cached text only")
	}
	restored.RetirePrediction()
	if load("A", "root", "latest").state.PredictionKey != "" {
		t.Fatal("revived after runtime switch")
	}
}

func TestPredictionRejectsStaleReceipt(t *testing.T) {
	for _, change := range []func(*Session){
		func(s *Session) { s.workerOnly = true },
		func(s *Session) { s.state.Scheduled = true },
		func(s *Session) { s.liveTurn = "earlier" },
		func(s *Session) { s.binding.ThreadID = "other" },
		func(s *Session) { s.liveRequest = "other" },
		func(s *Session) { s.state.LastReceipt.Replayed = true },
		func(s *Session) { s.state.LastReceipt.Outcome = "unknown" },
		func(s *Session) { s.predictionThread = "" },
		func(s *Session) { s.state.Maintenance = "dreaming" },
		func(s *Session) { s.runs["turn"] = "failed" },
		func(s *Session) { s.run = "new" },
		func(s *Session) { s.state.Connection = "offline" },
	} {
		s := NewSession(SessionOptions{})
		s.binding.ThreadID = "root"
		s.predictionThread, s.liveRequest, s.liveTurn, s.lastTurn = "root", "id", "turn", "turn"
		s.runs["turn"] = "completed"
		s.state = api.Snapshot{Connection: "ready", Phase: "completed", LastReceipt: api.Receipt{ID: "id", Outcome: "accepted"}}
		change(s)
		s.update()
		s.cancelLife()
		if s.state.PredictionKey != "" {
			t.Fatal("stale receipt armed")
		}
	}
}

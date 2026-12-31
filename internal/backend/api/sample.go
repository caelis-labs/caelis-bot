package api

import "context"

// ThreadSampler observes one response on the loaded resident context. Never
// substitute a normal turn. Deltas are provisional, only Text is authoritative.
// Deltas is caller-owned and must be drained concurrently when supplied.
type ThreadSampler interface {
	Sample(context.Context, SampleRequest) (SampleResult, error)
}

type SampleRequest struct {
	Prompt, Model, Effort string
	// Optional fences. RequestID requires a live successful submission on this binding.
	ExpectedTurnKey, RequestID string
	Source                     string
	Deltas                     chan<- string
}

type SampleResult struct {
	Text                                         *string
	ResponseID, SourceTurnID                     string
	InputTokens, CachedInputTokens, OutputTokens *int64
}

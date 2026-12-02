package eventplan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

const collectionFailureThreshold = 3

func validShellCommand(command string) bool {
	return strings.TrimSpace(command) != "" && len(command) <= 4096 && !strings.ContainsRune(command, 0)
}

func (e *Engine) runSample(ctx context.Context, v Event) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, api.ShellObservationTimeout)
	defer cancel()
	return e.runner(ctx, v)
}

// DryRun executes one inline observation without publishing to the scheduler.
func (e *Engine) DryRun(ctx context.Context, command, when, zone string, now func() time.Time) (DryRunResult, error) {
	if !validShellCommand(command) || strings.TrimSpace(when) == "" {
		return DryRunResult{}, errors.New("Notebook Shell observation requires a command and a wake condition")
	}
	p := normalizeCondition(Plan{When: when, TimeZone: zone})
	if err := validateCondition(p); err != nil {
		return DryRunResult{}, errors.New("use a valid CEL wake condition and time zone")
	}
	if e.runner == nil {
		return DryRunResult{}, ErrObservationUnavailable
	}
	at, start := now(), time.Now()
	output, err := e.runSample(ctx, Event{Kind: "shell", Command: command})
	sample := evaluateSample(p, at, now(), output, err)
	return DryRunResult{Sample: sample, DurationMS: time.Since(start).Milliseconds()}, nil
}

func unconfirmedSample(at time.Time) Sample {
	return Sample{At: at, Status: "unknown", Issue: "collection_unconfirmed",
		Diagnostic: "The Notebook Shell execution result is unconfirmed. Do not replay it automatically."}
}

func evaluateSample(p Plan, at, now time.Time, output json.RawMessage, runErr error) Sample {
	if runErr != nil {
		var confirmed interface{ ConfirmedFailure() bool }
		if !errors.As(runErr, &confirmed) || !confirmed.ConfirmedFailure() {
			return unconfirmedSample(at)
		}
		sample := Sample{At: at, Status: "failed", Issue: "collection_failed", Diagnostic: "Notebook Shell collection failed."}
		var failure api.ShellObservationError
		if errors.As(runErr, &failure) {
			sample.Diagnostic = failure.Error()
			if failure.Failure == api.ShellProcessFailed && failure.ExitCode > 0 {
				sample.ExitCode = &failure.ExitCode
			}
		}
		return sample
	}
	sample := Sample{At: at, Status: "failed", ExitCode: new(0)}
	data, err := observationObject(output)
	if err != nil {
		sample.Issue = "output_contract"
		sample.Diagnostic = "The Notebook Shell command must return one JSON object of at most 16 KiB."
		return sample
	}
	sample.Collected = true
	match := p.When == "true"
	if !match {
		match, err = testCondition(p, data, now)
	}
	switch {
	case err != nil:
		sample.Issue = "condition_error"
		sample.Diagnostic = "The saved CEL condition could not be evaluated against the sample."
	case match:
		sample.Status = "matched"
	default:
		sample.Status = "unmatched"
	}
	return sample
}

func (p *Plan) recordSample(sample Sample) {
	p.Observation.Latest = sample
	if sample.Collected {
		p.Observation.LastSuccessAt = sample.At
	}
	switch sample.Issue {
	case "collection_failed":
		p.Observation.ConsecutiveFailures++
	case "collection_unconfirmed":
		// Keep the last known streak while the arrangement is suspended.
	default:
		p.Observation.ConsecutiveFailures = 0
	}
}

func observationObject(raw json.RawMessage) (map[string]any, error) {
	if len(raw) > 16<<10 || !json.Valid(raw) {
		return nil, errors.New("observation must return a bounded JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var data map[string]any
	if dec.Decode(&data) != nil || data == nil {
		return nil, errors.New("observation must return a bounded JSON object")
	}
	return data, nil
}

package localstate

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestSubmissionWaitsForExactlyOneLocalIntent(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		writes  int
		success bool
	}{
		{"queue", 2, true}, {"queue-then-late", 2, true}, {"late", 1, true}, {"failed", 1, false}, {"uncertain", 1, false}, {"stalled", 1, false}, {"cancelled", 1, false}, {"persistent", 2, false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				writes := 0
				err := writeSubmission(ctx, func() error {
					writes++
					if writes == 2 && tc.mode != "persistent" && tc.mode != "queue-then-late" {
						return nil
					}
					failure := &WriteError{Err: context.DeadlineExceeded, Stage: "queue"}
					if tc.mode == "cancelled" {
						cancel()
					}
					if tc.mode == "queue" || tc.mode == "cancelled" || tc.mode == "persistent" || tc.mode == "queue-then-late" && writes == 1 {
						return failure
					}
					failure.MayHavePublished = true
					if tc.mode == "uncertain" {
						return failure
					}
					done := make(chan WriteCompletion, 1)
					failure.Completion = done
					if tc.mode != "stalled" {
						go func() {
							time.Sleep(60 * time.Millisecond)
							var err error
							if tc.mode == "failed" {
								err = errors.New("failed")
							}
							done <- WriteCompletion{Err: err}
						}()
					}
					return failure
				})
				if writes != tc.writes || (err == nil) != tc.success {
					t.Fatalf("writes=%d, error=%v", writes, err)
				}
			})
		})
	}
}

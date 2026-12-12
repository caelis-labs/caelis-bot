package chatlog

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestActivityDeadlineWhileOriginalWriterOwnsFlush(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l Log
		l.flushMu.Lock()
		defer l.flushMu.Unlock()
		const budget = 200 * time.Millisecond
		ctx, cancel := context.WithTimeout(t.Context(), budget)
		defer cancel()
		start := time.Now()
		if _, _, err := l.ConversationActivity(ctx, "first", nil); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != budget {
			t.Fatal(err, time.Since(start))
		}
	})
}

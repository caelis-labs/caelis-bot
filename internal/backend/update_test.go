package backend

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestUpdateShutdownJoinsBothIMWriters(t *testing.T) {
	s := NewService(&recentRevisionEngine{}, nil, nil, nil, nil)
	s.ConfigureChat(filepath.Join(t.TempDir(), "chat.sqlite"))
	t.Cleanup(s.workerInteractionLog.Close)
	if err := s.ShutdownForUpdate(); err != nil {
		t.Fatal(err)
	}
	// Neither writer has a running archive. Shutdown must wake waiters on
	// both through the log's lifetime, without waiting for a caller timeout.
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := s.chat.WaitForArchiveStartup(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("resident IM still running after handoff", err)
	}
	if err := s.workerInteractionLog.WaitForArchiveStartup(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("worker IM still running after handoff", err)
	}
}

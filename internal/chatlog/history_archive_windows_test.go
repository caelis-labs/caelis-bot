package chatlog

import (
	"errors"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestHistoryArchiveWindowsReaderDefersReplacementUntilNextBatch(t *testing.T) {
	_, db, archive := archiveFixture(t, time.UTC)
	at := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	day := localArchiveDay(at)
	path := archive.path(day)
	item := archiveItem("answer", "assistant", "completed", "original", at)
	putArchiveItems(t, db, item)
	syncArchive(t, db, archive)
	original := archiveInfo(t, path)

	// A normal os.ReadFile owns this kind of handle until Close. Hold it over
	// the replacement so the operating system makes the collision deterministic.
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	item.Text = "final reply"
	putArchiveItems(t, db, item)
	if err := archive.sync(t.Context(), db); !errors.Is(err, windows.STATUS_ACCESS_DENIED) && !errors.Is(err, windows.STATUS_SHARING_VIOLATION) {
		t.Fatalf("replacing archive with an open reader returned %v", err)
	} else {
		t.Logf("held reader blocked native replacement: %v", err)
	}
	assertArchiveUnchanged(t, path, original)
	checkArchive(t, path, "[12:00]\noriginal\n")
	pending, err := pendingArchiveBuckets(t.Context(), db)
	if err != nil || len(pending) != 1 || pending[0].start != day {
		t.Fatalf("blocked update lost its pending date: %v, %v", pending, err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}

	syncArchive(t, db, archive)
	checkArchive(t, path, "[12:00]\nfinal reply\n")
	pending, err = pendingArchiveBuckets(t.Context(), db)
	if err != nil || len(pending) != 0 {
		t.Fatalf("published update was not acknowledged: %v, %v", pending, err)
	}
}

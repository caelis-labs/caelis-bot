package chatlog

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/notebook"
)

func TestHistoryArchiveUpgradeRetiresOnlyVerifiedCopiesAfterCatchUp(t *testing.T) {
	log, db, archive := archiveFixture(t, time.UTC)
	legacyJSON := writeLegacyArchive(t, archive)
	date := time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)
	legacy := make([]string, 4)
	for i, body := range []string{"first", "older version", "third", "untracked"} {
		day := localArchiveDay(date.AddDate(0, 0, i))
		legacy[i] = filepath.Join(archive.dataRoot, notebook.HistoryDirectory, archiveName(day))
		writeArchiveFixture(t, legacy[i], "[12:00]\n"+body+"\n", 0400)
	}
	first := localArchiveDay(date)
	calendar := archiveCalendarKey(time.UTC)
	// Recreate the old schema, where a clean bucket could have only a sibling
	// projection. The previous ledger has dates and calendars, without hashes.
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := createArchiveSchema(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT INTO chat_archive_calendar VALUES(1,?)", calendar); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if _, err := tx.Exec("INSERT INTO chat_archive_files VALUES(?,?)", first+int64(i)*archiveDayMicros, calendar); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	putArchiveItems(t, db, archiveItem("first", "assistant", "completed", "first", date),
		archiveItem("second", "assistant", "completed", "second", date.AddDate(0, 0, 1)),
		archiveItem("third", "assistant", "completed", "third", date.AddDate(0, 0, 2)),
		archiveItem("fourth", "assistant", "completed", "untracked", date.AddDate(0, 0, 3)))
	if _, err := db.Exec("DELETE FROM chat_archive_dirty"); err != nil {
		t.Fatal(err)
	}
	conflict := archive.path(first + 2*archiveDayMicros)
	// Even an exact byte match is a user file when the new ledger has no entry.
	writeArchiveFixture(t, conflict, "[12:00]\nthird\n", 0400)
	if err := archive.sync(t.Context(), db); !errors.Is(err, errArchiveConflict) {
		t.Fatalf("expected a destination conflict, got %v", err)
	}
	checkArchive(t, legacy[0], "[12:00]\nfirst\n")
	checkArchive(t, legacy[2], "[12:00]\nthird\n")
	firstFile := archiveInfo(t, archive.path(first))
	checkArchive(t, conflict, "[12:00]\nthird\n")
	if err := os.Rename(conflict, filepath.Join(archive.dataRoot, "kept-user-file.log")); err != nil {
		// Windows needs to clear the read-only attribute for this user move.
		if chmodErr := os.Chmod(conflict, 0600); chmodErr != nil {
			t.Fatal(chmodErr)
		}
		if err := os.Rename(conflict, filepath.Join(archive.dataRoot, "kept-user-file.log")); err != nil {
			t.Fatal(err)
		}
	}
	log.Close()
	db = reopenArchiveDB(t, log.path)
	reopened := testArchive(t, archive.dataRoot, time.UTC)
	syncArchive(t, db, reopened)
	checkArchive(t, conflict, "[12:00]\nthird\n")
	assertArchiveUnchanged(t, archive.path(first), firstFile)
	checkArchiveFixture(t, filepath.Join(archive.dataRoot, "kept-user-file.log"), "[12:00]\nthird\n")
	checkArchive(t, archive.path(first+archiveDayMicros), "[12:00]\nsecond\n")
	for _, i := range []int{0, 2} {
		if _, err := os.Lstat(legacy[i]); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("verified legacy day %d should be retired: %v", i, err)
		}
	}
	checkArchive(t, legacy[1], "[12:00]\nolder version\n")
	checkArchive(t, legacy[3], "[12:00]\nuntracked\n")
	checkArchive(t, legacyJSON, "old-format-only")
	// A later restart must not recreate or retire anything based on stale state.
	syncArchive(t, db, testArchive(t, archive.dataRoot, time.UTC))
	assertArchiveUnchanged(t, archive.path(first), firstFile)
}

func TestHistoryArchiveRecoversPublishedFileBeforeSQLiteAcknowledgement(t *testing.T) {
	log, db, archive := archiveFixture(t, time.UTC)
	syncArchive(t, db, archive)
	date := time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)
	day := localArchiveDay(date)
	putArchiveItems(t, db, archiveItem("message", "assistant", "completed", "initial", date))
	root, err := os.OpenRoot(archive.rootPath())
	if err != nil {
		t.Fatal(err)
	}
	signature, err := publishArchiveDay(t.Context(), db, root, day, []byte("[12:00]\ninitial\n"))
	root.Close()
	if err != nil {
		t.Fatal(err)
	}
	before := archiveInfo(t, archive.path(day))
	log.Close()
	db = reopenArchiveDB(t, log.path)
	syncArchive(t, db, testArchive(t, archive.dataRoot, time.UTC))
	assertArchiveUnchanged(t, archive.path(day), before)
	entries, err := notebookArchiveEntries(t.Context(), db)
	if err != nil || len(entries) != 1 || entries[0].signature != signature || entries[0].pending != "" {
		t.Fatalf("archive acknowledgement after restart: %v, %v", entries, err)
	}
	path := archive.path(day)
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, filepath.Join(archive.dataRoot, "kept-original.log")); err != nil {
		t.Fatal(err)
	}
	writeArchiveFixture(t, path, "[12:00]\ninitial\n", 0400)
	putArchiveItems(t, db, archiveItem("message", "assistant", "completed", "newer", date))
	if err := archive.sync(t.Context(), db); !errors.Is(err, errArchiveConflict) {
		t.Fatalf("a replacement with identical bytes was accepted as a projection: %v", err)
	}
	checkArchive(t, path, "[12:00]\ninitial\n")
}

func TestHistoryArchiveDoesNotFollowDirectoryOrFileLinks(t *testing.T) {
	for _, kind := range []string{"notebook", "archive", "year", "month", "date", "dangling"} {
		t.Run(kind, func(t *testing.T) {
			_, db, archive := archiveFixture(t, time.UTC)
			dir := t.TempDir()
			marker := filepath.Join(dir, "outside")
			writeArchiveFixture(t, marker, "outside fixture", 0600)
			date := time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)
			path, target := archive.path(localArchiveDay(date)), dir
			switch kind {
			case "notebook":
				path = filepath.Dir(archive.rootPath())
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			case "archive":
				path = archive.rootPath()
			case "year":
				path = filepath.Dir(filepath.Dir(path))
			case "month":
				path = filepath.Dir(path)
			case "date":
				target = marker
			case "dangling":
				target = filepath.Join(dir, "absent")
			}
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, path); err != nil {
				if errors.Is(err, os.ErrPermission) {
					t.Skipf("host symlinks unavailable: %v", err)
				}
				t.Fatal(err)
			}
			putArchiveItems(t, db, archiveItem("message", "assistant", "completed", "source", date))
			if err := archive.sync(t.Context(), db); !errors.Is(err, errArchiveConflict) {
				t.Fatalf("expected rejected archive path, got %v", err)
			}
			if got, err := os.Readlink(path); err != nil || got != target {
				t.Fatalf("archive changed a link: %q, %v", got, err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 || entries[0].Name() != "outside" {
				t.Fatalf("outside fixture changed: %v, %v", entries, err)
			}
			checkArchiveFixture(t, marker, "outside fixture")
		})
	}
}

func checkArchiveFixture(t *testing.T, path, want string) {
	t.Helper()
	if actual, err := os.ReadFile(path); err != nil || string(actual) != want {
		t.Fatalf("expected unchanged fixture at %q, got %q (%v)", path, actual, err)
	}
}

func reopenArchiveDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func writeArchiveFixture(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

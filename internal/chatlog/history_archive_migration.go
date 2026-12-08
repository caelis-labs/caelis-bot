package chatlog

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"github.com/caelis-labs/caelis-bot/internal/notebook"
)

func (a *historyArchive) retireLegacy(ctx context.Context, db *sql.DB, app, root *os.Root) error {
	var done bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM chat_archive_notebook_retired)").Scan(&done); err != nil || done {
		a.retired = done
		return err
	}
	legacy, err := openArchiveDirectory(app, notebook.HistoryDirectory, false)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, errArchiveConflict) {
		return a.finishRetirement(ctx, db)
	}
	if err != nil {
		return err
	}
	defer legacy.Close()
	oldInfo, err := legacy.Stat(".")
	if err != nil {
		return err
	}
	newInfo, err := root.Stat(".")
	if err != nil {
		return err
	}
	if os.SameFile(oldInfo, newInfo) {
		return a.finishRetirement(ctx, db)
	}
	dates, err := legacyArchiveDates(ctx, db, a.calendar)
	if err != nil {
		return err
	}
	if len(dates) == 0 {
		return a.finishRetirement(ctx, db)
	}
	complete, err := archiveQueueDrained(ctx, db)
	if err != nil || !complete || len(a.repair) != 0 {
		return err
	}
	entries, err := notebookArchiveEntries(ctx, db)
	if err != nil {
		return err
	}
	// Compare every published date to its committed digest before touching
	// the old archive. The SQLite queue also covers messages arriving now.
	verified := make(map[int64]string, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		match, err := verifyArchiveFile(root, archiveName(entry.day), entry.signature, false)
		if err != nil || !match || entry.pending != "" || entry.calendar != a.calendar {
			a.repair[entry.day] = struct{}{}
			return errors.Join(errArchiveConflict, err)
		}
		verified[entry.day] = archiveContentDigest(entry.signature)
	}
	complete, err = archiveQueueDrained(ctx, db)
	if err != nil || !complete {
		return err
	}
	for _, day := range dates {
		if err := ctx.Err(); err != nil {
			return err
		}
		if digest := verified[day]; digest != "" {
			if _, err := verifyArchiveFile(legacy, archiveName(day), digest, true); err != nil {
				return err
			}
		}
	}
	return a.finishRetirement(ctx, db)
}

func legacyArchiveDates(ctx context.Context, db *sql.DB, calendar string) ([]int64, error) {
	rows, err := db.QueryContext(ctx, "SELECT day FROM chat_archive_files WHERE calendar=?", calendar)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var days []int64
	for rows.Next() {
		var day int64
		if err := rows.Scan(&day); err != nil {
			return nil, err
		}
		days = append(days, day)
	}
	return days, rows.Err()
}

func archiveQueueDrained(ctx context.Context, db *sql.DB) (bool, error) {
	var empty bool
	err := db.QueryRowContext(ctx, "SELECT NOT EXISTS(SELECT 1 FROM chat_archive_dirty)").Scan(&empty)
	return empty, err
}

func verifyArchiveFile(root *os.Root, path, want string, retire bool) (bool, error) {
	dir, err := openArchiveDirectory(root, filepath.Dir(path), false)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, errArchiveConflict) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer dir.Close()
	name := filepath.Base(path)
	info, err := dir.Lstat(name)
	if errors.Is(err, os.ErrNotExist) || err == nil && !archiveReadOnly(info) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	digest, err := archiveFileSignature(dir, name, info)
	if errors.Is(err, errArchiveConflict) {
		return false, nil
	}
	if retire {
		digest = archiveContentDigest(digest)
	}
	if err != nil || digest != want {
		return false, err
	}
	if retire {
		err = retireArchiveFile(dir, name, info)
	}
	return true, err
}

func (a *historyArchive) finishRetirement(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, "INSERT OR IGNORE INTO chat_archive_notebook_retired(id) VALUES(1)")
	a.retired = err == nil
	return err
}

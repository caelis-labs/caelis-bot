package chatlog

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var errArchiveConflict = errors.New("chat archive path conflicts with existing content")

// Open each real directory from a pinned parent. A link cannot serve as the
// Notebook, the archive root, a year or a month, even if its target is local.
func openArchiveDirectory(root *os.Root, path string, create bool) (*os.Root, error) {
	dir, err := root.OpenRoot(".")
	if err != nil || path == "." {
		return dir, err
	}
	for name := range strings.SplitSeq(path, string(filepath.Separator)) {
		info, err := dir.Lstat(name)
		if create && errors.Is(err, os.ErrNotExist) {
			err = dir.Mkdir(name, 0700)
			if err == nil {
				err = syncHistoryDirectory(dir)
			}
			if err == nil || errors.Is(err, os.ErrExist) {
				info, err = dir.Lstat(name)
			}
		}
		if err != nil || !info.IsDir() {
			dir.Close()
			if err != nil {
				return nil, err
			}
			return nil, errArchiveConflict
		}
		child, err := dir.OpenRoot(name)
		dir.Close()
		if err != nil {
			return nil, err
		}
		if current, err := child.Stat("."); err != nil || !os.SameFile(info, current) {
			child.Close()
			return nil, errArchiveConflict
		}
		dir = child
	}
	return dir, nil
}

func archiveReadOnly(info os.FileInfo) bool {
	return info.Mode().IsRegular() && info.Mode().Perm()&0222 == 0
}

func archiveDigest(body []byte) string {
	if len(body) == 0 {
		return "" // No projection for that date.
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func archiveFileSignature(dir *os.Root, name string, info os.FileInfo) (string, error) {
	if !archiveReadOnly(info) {
		return "", errArchiveConflict
	}
	file, err := dir.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	if current, err := file.Stat(); err != nil || !os.SameFile(info, current) || !archiveReadOnly(current) {
		return "", errArchiveConflict
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(file, info.Size()+1))
	if err != nil {
		return "", err
	}
	if n != info.Size() {
		return "", errArchiveConflict
	}
	return archiveSignature(file, hex.EncodeToString(hash.Sum(nil)))
}

// Bind the digest to the physical file. A user replacement with the same
// bytes cannot inherit a pending or committed projection's ownership.
func archiveSignature(file *os.File, digest string) (string, error) {
	identity, err := historyFileIdentity(file)
	if err != nil {
		return "", err
	}
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	return digest + ":" + identity + ":" + info.ModTime().UTC().Format(time.RFC3339Nano), nil
}

func archiveContentDigest(signature string) string {
	digest, _, _ := strings.Cut(signature, ":")
	return digest
}

func publishArchiveDay(ctx context.Context, db *sql.DB, root *os.Root, day int64, body []byte) (string, error) {
	path := archiveName(day)
	dir, err := openArchiveDirectory(root, filepath.Dir(path), len(body) != 0)
	if len(body) == 0 && errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer dir.Close()
	name := filepath.Base(path)
	info, err := dir.Lstat(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var current string
	var pending string
	if info != nil {
		var written string
		err = db.QueryRowContext(ctx, "SELECT signature,pending FROM chat_archive_notebook_files WHERE day=?", day).Scan(&written, &pending)
		if errors.Is(err, sql.ErrNoRows) {
			return "", errArchiveConflict
		}
		if err != nil {
			return "", err
		}
		current, err = archiveFileSignature(dir, name, info)
		if err != nil {
			return "", err
		}
		if current != written && current != pending {
			return "", errArchiveConflict
		}
	}
	want := archiveDigest(body)
	if want == archiveContentDigest(current) {
		if current != "" && current == pending {
			return current, syncHistoryDirectory(dir)
		}
		return current, nil
	}
	if want == "" {
		return "", retireArchiveFile(dir, name, info)
	}
	// Record the staged file before publishing it. Restart can identify the
	// actual completed write or continue from the previous copy.
	return writeArchiveFile(dir, name, info, body, want, func(staged string) error {
		_, err := db.ExecContext(ctx, `INSERT INTO chat_archive_notebook_files(day,calendar,signature,pending) VALUES(?,'',?,?)
			ON CONFLICT(day) DO UPDATE SET signature=excluded.signature,pending=excluded.pending`, day, current, staged)
		return err
	})
}

func writeArchiveFile(dir *os.Root, name string, prior os.FileInfo, body []byte, digest string, record func(string) error) (string, error) {
	tmp := ".chat-history-" + rand.Text()
	file, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer deleteHistoryFile(dir, tmp)
	if _, err = file.Write(body); err == nil {
		err = file.Chmod(0400)
	}
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return "", err
	}
	// Windows finalizes the write time on close, before it becomes part of the
	// file identity recorded for restart recovery.
	staged, err := dir.Open(tmp)
	if err != nil {
		return "", err
	}
	signature, err := archiveSignature(staged, digest)
	if err = errors.Join(err, staged.Close()); err != nil {
		return "", err
	}
	if err := record(signature); err != nil {
		return "", err
	}
	if prior == nil {
		// The initial publish must fail if a destination appeared after the
		// ownership check. Link publishes the complete file without replacing.
		err = dir.Link(tmp, name)
	} else if archiveFileUnchanged(dir, name, prior) {
		err = replaceHistoryFile(dir, tmp, name)
	} else {
		return "", errArchiveConflict
	}
	if err != nil {
		return "", err
	}
	return signature, syncHistoryDirectory(dir)
}

func archiveFileUnchanged(dir *os.Root, name string, prior os.FileInfo) bool {
	info, err := dir.Lstat(name)
	return err == nil && archiveReadOnly(info) && os.SameFile(prior, info) && prior.Size() == info.Size() && prior.ModTime().Equal(info.ModTime())
}

func retireArchiveFile(dir *os.Root, name string, info os.FileInfo) error {
	if !archiveFileUnchanged(dir, name, info) {
		return errArchiveConflict
	}
	if err := deleteHistoryFile(dir, name); err != nil {
		return err
	}
	return syncHistoryDirectory(dir)
}

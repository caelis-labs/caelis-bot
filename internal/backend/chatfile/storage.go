package chatfile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

const attachmentRetention = 30 * 24 * time.Hour

type cacheEntry struct {
	path   string
	info   os.FileInfo
	files  int
	bytes  int64
	latest time.Time
}

// Only host-created, flat directories of ordinary copies are eligible.
// Never follow symlinks or traverse the user's source/results directories.
func (c Cache) entries() ([]cacheEntry, error) {
	root := c.Root
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("附件存储暂时无法读取")
	}
	children, err := os.ReadDir(root)
	if err != nil {
		return nil, errors.New("附件存储暂时无法读取")
	}
	var result []cacheEntry
	for _, child := range children {
		if !c.DirectoryName.MatchString(child.Name()) || !child.IsDir() {
			continue
		}
		path := filepath.Join(root, child.Name())
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			continue
		}
		entry := cacheEntry{path: path, info: info, latest: info.ModTime()}
		files, err := os.ReadDir(path)
		if err != nil {
			return nil, errors.New("部分附件副本暂时无法读取")
		}
		safe := true
		for _, file := range files {
			fi, err := file.Info()
			if err != nil || !fi.Mode().IsRegular() {
				safe = false
				break
			}
			entry.files++
			entry.bytes += fi.Size()
			if fi.ModTime().After(entry.latest) {
				entry.latest = fi.ModTime()
			}
		}
		if safe {
			result = append(result, entry)
		}
	}
	return result, nil
}

// Cache restricts storage accounting and explicit cleanup to the adapter's
// managed input directories. The adapter serializes cleanup with dispatch.
type Cache struct {
	Root          string
	DirectoryName *regexp.Regexp
	Idle          func() bool
}

func (c Cache) Storage() (api.AttachmentStorage, error) {
	entries, err := c.entries()
	if err != nil {
		return api.AttachmentStorage{}, err
	}
	var info api.AttachmentStorage
	cutoff := time.Now().Add(-attachmentRetention)
	for _, entry := range entries {
		info.Files += entry.files
		info.Bytes += entry.bytes
		if entry.latest.Before(cutoff) {
			info.EligibleFiles += entry.files
			info.EligibleBytes += entry.bytes
		}
	}
	idle := c.Idle()
	info.CanClean = idle && info.EligibleFiles > 0
	if !idle {
		info.Notice = "连接就绪且工作结束后才能清理。"
	}
	return info, nil
}
func (c Cache) TrashOld(ctx context.Context, trash func(string) error) (api.AttachmentStorage, error) {
	if trash == nil || !c.Idle() {
		return api.AttachmentStorage{}, errors.New("请在连接就绪且工作结束后清理")
	}
	entries, err := c.entries()
	if err != nil {
		return api.AttachmentStorage{}, err
	}
	cutoff := time.Now().Add(-attachmentRetention)
	for _, entry := range entries {
		if !entry.latest.Before(cutoff) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return api.AttachmentStorage{}, err
		}
		if !c.Idle() {
			return api.AttachmentStorage{}, errors.New("有新工作开始，已停止继续清理")
		}
		current, err := os.Lstat(entry.path)
		if err != nil || !os.SameFile(entry.info, current) || !current.IsDir() {
			return api.AttachmentStorage{}, errors.New("附件存储已变化，请刷新后重试")
		}
		if err = trash(entry.path); err != nil {
			return api.AttachmentStorage{}, errors.New("部分附件未能移到废纸篓，请刷新后重试")
		}
	}
	return c.Storage()
}

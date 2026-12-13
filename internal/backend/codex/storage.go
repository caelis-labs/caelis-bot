package codex

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/chatfile"
)

var cacheDirectoryName = regexp.MustCompile(`^input-[0-9]+$`)

func (s *Session) attachmentCache() chatfile.Cache {
	return chatfile.Cache{Root: filepath.Join(s.opts.Directory, ".attachments"), DirectoryName: cacheDirectoryName, Idle: func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.maintenanceIdle()
	}}
}
func (s *Session) maintenanceIdle() bool {
	return s.state.Connection == "ready" && s.binding.Pending == nil && s.run == "" && len(s.childRuns) == 0 && len(s.prompts) == 0 && s.state.Phase != "unknown" && !s.closed && !s.closing
}
func (s *Session) AttachmentStorage() (api.AttachmentStorage, error) {
	return s.attachmentCache().Storage()
}
func (s *Session) TrashOldAttachments(ctx context.Context, trash func(string) error) (api.AttachmentStorage, error) {
	s.op.Lock()
	defer s.op.Unlock()
	ctx, cancel := s.operation(ctx, 15*time.Second)
	defer cancel()
	s.mu.Lock()
	idle, c, thread := s.maintenanceIdle(), s.client, s.binding.ThreadID
	ids := []string{thread}
	for child := range s.children {
		ids = append(ids, child)
	}
	s.mu.Unlock()
	if !idle || c == nil || trash == nil {
		return api.AttachmentStorage{}, errors.New("请在连接就绪且工作结束后清理")
	}
	// Completed model turns may still own background terminals.
	for _, id := range ids {
		var terminals struct {
			Data       []any  `json:"data"`
			NextCursor string `json:"nextCursor"`
		}
		if callDecode(ctx, c, "thread/backgroundTerminals/list", map[string]any{"threadId": id, "limit": 1}, &terminals) != nil || terminals.Data == nil {
			return api.AttachmentStorage{}, errors.New("暂时无法确认后台工作状态，未清理附件")
		}
		if len(terminals.Data) > 0 || terminals.NextCursor != "" {
			return api.AttachmentStorage{}, errors.New("仍有后台工具运行，请结束后再清理")
		}
	}
	return s.attachmentCache().TrashOld(ctx, trash)
}

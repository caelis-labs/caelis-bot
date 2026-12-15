package caelis

import (
	"context"
	"path/filepath"
	"regexp"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/chatfile"
)

var residentInputDirectory = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (s *Session) attachmentCache() chatfile.Cache {
	return chatfile.Cache{Root: filepath.Join(filepath.Dir(s.path), residentInputs), DirectoryName: residentInputDirectory, Idle: func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		state := s.conversationLocked()
		return state.Observed && state.Idle
	}}
}

func (s *Session) AttachmentStorage() (api.AttachmentStorage, error) {
	return s.attachmentCache().Storage()
}

func (s *Session) TrashOldAttachments(ctx context.Context, trash func(string) error) (api.AttachmentStorage, error) {
	unlock, lockErr := s.lockNativeStep(ctx, "resident")
	if lockErr != nil {
		return api.AttachmentStorage{}, lockErr
	}
	defer unlock()
	return s.attachmentCache().TrashOld(ctx, trash)
}

package desktop

import (
	"errors"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Like the workbench text draft, selections live only for the editor session.
// Never persist them in the resident selection or expose host paths.
type workerDraft struct {
	task, selection string
	file            draftFile
}

func (s *Service) PasteWorkerAttachments(task string) (PasteResult, error) {
	if strings.TrimSpace(task) == "" {
		return PasteResult{}, errors.New(s.text("native.attachmentExpired", nil))
	}
	return s.pasteAttachments(task)
}

func (s *Service) workerOwnsPath(path string) bool {
	for _, d := range s.workerDrafts {
		if d.file.owned && d.file.path == path {
			return true
		}
	}
	return false
}

func (s *Service) resolveWorkerFiles(task string, ids []string) ([]api.InputFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var selection []draftFile
	for _, id := range ids {
		d, ok := s.workerDrafts[id]
		if !ok || d.task != task || d.selection != s.selectionFile {
			return nil, errors.New(s.text("native.attachmentExpired", nil))
		}
		selection = append(selection, d.file)
	}
	return s.resolveSelection(selection, ids)
}

func (s *Service) RemoveWorkerFiles(task string, ids []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if d, ok := s.workerDrafts[id]; ok && d.task == task {
			delete(s.workerDrafts, id)
			s.removeOwnedFiles([]draftFile{d.file}, s.files)
		}
	}
}

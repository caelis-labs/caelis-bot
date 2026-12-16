package desktop

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

const workerReadPrefix = "worker-read:"

type workerRead struct {
	task, workspace string
	file            localChatFile
}

// Only the host can register the original structured location. A relative
// location is relative to this session's canonical workspace, never our cwd.
func (s *Service) registerWorkerRead(task api.Task, item api.Item) *api.WorkerReadFile {
	root, path := task.Workspace, item.WorkerReadLocation
	if task.ID == "" || task.Machine != "" || path == "" || len(path) > 4096 || strings.ContainsAny(path, "\x00\r\n") ||
		!textArtifact(path) || strings.EqualFold(filepath.Ext(path), ".a2ui") || api.ValidateTaskWorkspace(root) != nil {
		return nil
	}
	if !filepath.IsAbs(path) {
		if !filepath.IsLocal(path) || filepath.Clean(path) != path {
			return nil
		}
		path = filepath.Join(root, path)
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) || filepath.Join(root, rel) != path {
		return nil
	}
	file, ok := resolveLocalChatFile(path)
	if !ok || file.path != path {
		return nil
	}
	id := workerReadPrefix + api.WorkFingerprint([]string{task.ID, item.TurnKey, item.ID, path, file.info.ModTime().String()})
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.workerReads == nil {
		s.workerReads = make(map[string]workerRead)
	}
	if _, known := s.workerReads[id]; !known && len(s.workerReads) >= 4096 {
		for key := range s.workerReads {
			if key != s.artifactPreview.ID {
				delete(s.workerReads, key)
				break
			}
		}
	}
	s.workerReads[id] = workerRead{task.ID, root, file}
	return &api.WorkerReadFile{ID: id, Name: filepath.Base(path), Path: path}
}

func (s *Service) openWorkerRead(id string) (*os.File, error) {
	s.mu.Lock()
	ref, ok := s.workerReads[id]
	s.mu.Unlock()
	if !ok || s.workerTasks == nil {
		return nil, errLocalChatFile
	}
	for _, task := range s.workerTasks() {
		if task.ID == ref.task && task.Machine == "" && task.Workspace == ref.workspace && api.ValidateTaskWorkspace(ref.workspace) == nil {
			f, _, err := openVerifiedLocalFile(ref.file)
			return f, err
		}
	}
	return nil, errLocalChatFile
}

// Native-only. These references cannot be used by artifact export or Web.
func (s *Service) PreviewWorkerRead(id string) (ArtifactPreview, error) {
	f, err := s.openWorkerRead(id)
	if err != nil {
		return ArtifactPreview{}, err
	}
	defer f.Close()
	return readArtifactFile(f, artifactPreviewLimit, true)
}

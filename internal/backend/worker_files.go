package backend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func (s *Service) ConfigureWorkerFiles(root string, reader api.TaskFileReader) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.workerFileRoot = root
	s.workerFiles = reader
}

// Recovery may publish the file reader while a surface is already open.
// Capture the pair together and release the service lock before any I/O.
func (s *Service) workerFileSource() (string, api.TaskFileReader) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.workerFileRoot, s.workerFiles
}

func (s *Service) taskArtifact(id string) (string, bool, error) {
	value, handled, err := s.taskArtifactCopy(id)
	return value.Path, handled, err
}

func validArtifactName(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= 255 && filepath.Base(name) == name && !strings.ContainsAny(name, "/\\\x00\r\n")
}

func (s *Service) taskArtifactCopy(id string) (api.TaskFileCopy, bool, error) {
	ref, ok := api.ParseTaskArtifactID(id)
	if !ok {
		return api.TaskFileCopy{}, false, nil
	}
	root, reader := s.workerFileSource()
	if reader == nil {
		return api.TaskFileCopy{}, true, errors.New("worker_file_unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if p, ok := reader.(api.TaskFileMaterializer); ok {
		v, err := p.MaterializeTaskFile(ctx, ref.TaskID, ref.ID, false)
		if err == nil && (!validArtifactName(v.Name) || v.Path == "") {
			err = errors.New("invalid_worker_file")
		}
		return v, true, err
	}
	v, err := reader.ReadTaskFile(ctx, ref.TaskID, ref.ID)
	if err != nil {
		return api.TaskFileCopy{}, true, err
	}
	if !validArtifactName(v.Name) || len(v.Data) > api.MaxWorkFileBytes {
		return api.TaskFileCopy{}, true, errors.New("invalid_worker_file")
	}
	dir := filepath.Join(root, api.WorkFingerprint(struct {
		Task, ID string
		Data     []byte
	}{ref.TaskID, ref.ID, v.Data}))
	if err = os.MkdirAll(dir, 0700); err != nil {
		return api.TaskFileCopy{}, true, err
	}
	path := filepath.Join(dir, v.Name)
	if err = os.WriteFile(path, v.Data, 0600); err != nil {
		return api.TaskFileCopy{}, true, err
	}
	return api.TaskFileCopy{ID: id, Name: v.Name, MediaType: v.MediaType, Bytes: int64(len(v.Data)), Path: path}, true, nil
}

// WorkerFileCopy is a renderer-safe freshness view; no local or remote path.
func (s *Service) WorkerFileCopy(id string, refresh bool) (api.TaskFileCopy, error) {
	ref, ok := api.ParseTaskArtifactID(id)
	if !ok {
		return api.TaskFileCopy{}, errors.New("invalid_worker_file_reference")
	}
	_, reader := s.workerFileSource()
	p, ok := reader.(api.TaskFileMaterializer)
	if !ok {
		return api.TaskFileCopy{}, errors.New("worker_file_copy_unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return p.MaterializeTaskFile(ctx, ref.TaskID, ref.ID, refresh)
}

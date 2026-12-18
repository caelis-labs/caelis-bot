package chatfile

import (
	"errors"
	"io"
	"net/http"
	"path/filepath"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/markdownfile"
)

// WorkerCitations maps workspace links to the owning adapter's opaque IDs.
// Only the adapter retains the resolved paths.
func WorkerCitations(workspace, text string, identify func(string) string) ([]api.Artifact, []api.ChatLink, map[string]string) {
	artifacts := []api.Artifact{}
	links := []api.ChatLink{}
	paths := map[string]string{}
	for _, c := range markdownfile.ResolveWorkspaceCitations(workspace, text) {
		id := identify(c.RealPath)
		file := api.Artifact{ID: id, Name: c.Name}
		link := api.ChatLink{Destination: c.Destination, File: file}
		if c.Image {
			link.Image = &api.MediaImage{ID: id, Name: c.Name}
		}
		links = append(links, link)
		if _, exists := paths[id]; exists {
			continue
		}
		artifacts = append(artifacts, file)
		paths[id] = c.RealPath
	}
	return artifacts, links, paths
}

// ReadWorkerFile reopens a proven path under the assigned workspace and
// enforces the transfer limit even if the file grows during the read.
func ReadWorkerFile(workspace, path string) (api.WorkFileContent, error) {
	f, real, err := markdownfile.OpenContainedFile(workspace, path)
	if err != nil {
		return api.WorkFileContent{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > api.MaxWorkFileBytes {
		return api.WorkFileContent{}, errors.New("Worker file is not a bounded regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, api.MaxWorkFileBytes+1))
	if err != nil || len(data) > api.MaxWorkFileBytes {
		return api.WorkFileContent{}, errors.New("Worker file exceeds limit")
	}
	return api.WorkFileContent{Name: filepath.Base(real), MediaType: http.DetectContentType(data), Data: data}, nil
}

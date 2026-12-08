package acp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/markdownfile"
	"github.com/caelis-labs/caelis-bot/internal/workerfiles"
)

const maxInputBytes = 4 << 20

func (e *Engine) ValidateWorkFiles(ctx context.Context, _ string, files []api.InputFile) error {
	metadata, err := api.WorkFileMetadataFor(files)
	if err != nil {
		return err
	}
	if err = api.ValidateWorkFileMetadata(metadata, api.WorkCapabilities{InputMaxFiles: 4, InputMaxFileBytes: maxInputBytes}); err != nil {
		return err
	}
	return ctx.Err()
}

func (e *Engine) retainInputs(ctx context.Context, s *session, request, text string, files []api.InputFile) ([]api.InputFile, error) {
	if len(files) == 0 {
		return files, nil
	}
	if err := e.ValidateWorkFiles(ctx, s.Task.ID, files); err != nil {
		return nil, err
	}
	owner, err := workerfiles.OpenInputs(filepath.Join(e.options.Directory, "acp-inputs", s.Task.ID))
	if err != nil {
		return nil, err
	}
	kept, _, err := owner.Retain(ctx, request, text, files)
	return kept, err
}

// Only bytes carried by typed ACP content can create a new artifact. Resource
// URIs and Markdown remain display data even when they name an existing file.
func (e *Engine) appendContent(s *session, t *turn, id, kind string, block wire.ContentBlock, replace bool) {
	if replace {
		e.replaceContent(s, id)
	}
	var item *api.Item
	for i := len(s.Items) - 1; i >= 0 && s.Items[i].TurnKey == t.id; i-- {
		if s.Items[i].ID == id {
			item = &s.Items[i]
			break
		}
	}
	if item == nil {
		s.Items = append(s.Items, api.Item{ID: id, TurnKey: t.id, Kind: kind, Status: "running", SeenAt: time.Now().UnixMicro()})
		item = &s.Items[len(s.Items)-1]
	}
	if block.Text != nil {
		item.Text += block.Text.Text
		if item.ChatText != "" {
			item.ChatText += block.Text.Text
		}
		if s.Task.ID != "" && kind == "assistant" {
			s.Task.Result += block.Text.Text
		}
		return
	}
	if len(item.Artifacts) >= 16 {
		return
	}
	name, image, data := contentBytes(block)
	if len(data) == 0 || t.artifactBytes+len(data) > 32<<20 {
		return
	}
	sum := sha256.Sum256(data)
	artifact := api.Artifact{
		ID:   "acp-file-" + api.WorkFingerprint([]string{e.owner(s), id, name, fmt.Sprint(len(item.Artifacts)), hex.EncodeToString(sum[:])}),
		Name: name,
	}
	path := e.artifactPath(artifact)
	if localstate.EnsurePrivateDirectory(filepath.Dir(path)) != nil || os.WriteFile(path, data, 0600) != nil {
		return
	}
	t.artifactBytes += len(data)
	item.Artifacts = append(item.Artifacts, artifact)
	if image {
		destination := "acp-attachment:" + artifact.ID
		link := api.ChatLink{Destination: destination, File: artifact}
		if s.Task.ID != "" {
			link.Image = &api.MediaImage{ID: artifact.ID, Name: artifact.Name}
		}
		item.Links = append(item.Links, link)
		if item.ChatText == "" {
			item.ChatText = item.Text
		}
		item.ChatText += fmt.Sprintf("\n\n![%s](%s)\n\n", name, destination)
	}
}

func (e *Engine) replaceContent(s *session, id string) {
	for i := len(s.Items) - 1; i >= 0; i-- {
		item := &s.Items[i]
		if item.ID == id {
			item.Text, item.ChatText = "", ""
			item.Artifacts, item.Links = nil, nil
			if s.Task.ID != "" && item.Kind == "assistant" {
				rebuildWorkerResult(s, item.TurnKey)
			}
			return
		}
	}
}

func rebuildWorkerResult(s *session, turnKey string) {
	var text strings.Builder
	for _, item := range s.Items {
		if item.TurnKey == turnKey && item.Kind == "assistant" {
			text.WriteString(item.Text)
		}
	}
	s.Task.Result = text.String()
}

func (e *Engine) replaceToolContent(s *session, t *turn, toolID string, blocks []wire.ToolCallContent) {
	id := t.id + "/tool/" + toolID
	if s.Task.ID == "" {
		e.replaceContent(s, id)
	} else {
		for i := len(s.Items) - 1; i >= 0 && s.Items[i].TurnKey == t.id; i-- {
			if s.Items[i].ID == id {
				s.Items[i].Artifacts = nil
				break
			}
		}
	}
	for _, block := range blocks {
		if block.Content != nil && block.Content.Content.Text == nil {
			e.appendContent(s, t, id, "tool", block.Content.Content, false)
		}
	}
}

func contentBytes(block wire.ContentBlock) (name string, image bool, data []byte) {
	var encoded, mime string
	switch {
	case block.Image != nil:
		encoded, mime = block.Image.Data, block.Image.MimeType
	case block.Audio != nil:
		encoded, mime = block.Audio.Data, block.Audio.MimeType
	case block.Resource != nil:
		r := block.Resource.Resource
		if r.TextResourceContents != nil && len(r.TextResourceContents.Text) <= maxInputBytes {
			return "resource.txt", false, []byte(r.TextResourceContents.Text)
		}
		if r.BlobResourceContents != nil {
			encoded = r.BlobResourceContents.Blob
			if r.BlobResourceContents.MimeType != nil {
				mime = *r.BlobResourceContents.MimeType
			}
		}
	}
	if len(encoded) == 0 || len(encoded) > base64.StdEncoding.EncodedLen(maxInputBytes) {
		return "", false, nil
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(data) > maxInputBytes {
		return "", false, nil
	}
	if suffix := imageExtension(mime); suffix != "" && http.DetectContentType(data) == mime {
		return "image" + suffix, true, data
	}
	if block.Image != nil {
		return "", false, nil
	}
	extension := ".bin"
	switch mime {
	case "audio/wav", "audio/wave", "audio/x-wav":
		extension = ".wav"
	case "audio/mpeg":
		extension = ".mp3"
	case "audio/ogg":
		extension = ".ogg"
	case "application/pdf":
		extension = ".pdf"
	}
	return "attachment" + extension, false, data
}

func imageExtension(mime string) string {
	switch mime {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return ""
	}
}

func (e *Engine) artifactPath(file api.Artifact) string {
	return filepath.Join(e.options.Directory, "acp-artifacts", file.ID, file.Name)
}

// Rebuild host-only openers from saved artifact handles after restart.
func (e *Engine) chatItem(s *session, item api.Item) api.Item {
	item.ChatOwner = e.owner(s)
	if len(item.Links) == 0 {
		return item
	}
	item.Links = slices.Clone(item.Links)
	for i := range item.Links {
		link := &item.Links[i]
		if !strings.HasPrefix(link.Destination, "acp-attachment:") {
			continue
		}
		path, err := e.artifact(s, link.File.ID)
		if err == nil {
			link.Source = &api.ChatImageSource{Name: link.File.Name, Open: func() (*os.File, error) { return os.Open(path) }}
		}
	}
	return item
}

func (e *Engine) Artifact(id string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, s := range e.residents() {
		if path, err := e.artifact(s, id); err == nil {
			return path, nil
		}
	}
	return "", errors.New("ACP attachment is unavailable from its original session.")
}
func (e *Engine) artifact(s *session, id string) (string, error) {
	if s != nil && strings.HasPrefix(id, "acp-file-") && filepath.IsLocal(id) && filepath.Base(id) == id {
		for _, item := range s.Items {
			for _, file := range item.Artifacts {
				if file.ID == id && filepath.IsLocal(file.Name) && filepath.Base(file.Name) == file.Name {
					path := e.artifactPath(file)
					info, err := os.Lstat(path)
					if err == nil && info.Mode().IsRegular() {
						return path, nil
					}
				}
			}
		}
	}
	return "", errors.New("ACP attachment is unavailable from its original session.")
}

const workerWorkspaceArtifactPrefix = "acp-work-file-"

// workerWorkspaceCitations resolves only Markdown file citations proven inside
// this Worker's own assigned workspace. Resident sessions never call this.
func workerWorkspaceCitations(s *session, text string) ([]api.Artifact, []api.ChatLink, map[string]string) {
	if s == nil || s.Task.ID == "" || s.Workspace == "" {
		return nil, nil, nil
	}
	citations := markdownfile.ResolveWorkspaceCitations(s.Workspace, text)
	if len(citations) == 0 {
		return nil, nil, nil
	}
	artifacts := make([]api.Artifact, 0, len(citations))
	links := make([]api.ChatLink, 0, len(citations))
	paths := make(map[string]string, len(citations))
	for _, c := range citations {
		id := workerWorkspaceArtifactPrefix + api.WorkFingerprint([]string{s.Task.ID, c.RelPath})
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

func projectWorkerItemMedia(s *session, item api.Item) api.Item {
	if s == nil || s.Task.ID == "" {
		return item
	}
	item.Artifacts = slices.Clone(item.Artifacts)
	item.Links = slices.Clone(item.Links)
	artifactIDs := make(map[string]bool, len(item.Artifacts))
	for _, a := range item.Artifacts {
		artifactIDs[a.ID] = true
	}
	linkKeys := make(map[string]bool, len(item.Links))
	for i := range item.Links {
		link := &item.Links[i]
		if strings.HasPrefix(link.Destination, "acp-attachment:") && link.Image == nil && link.File.ID != "" && markdownfile.IsImageExt(link.File.Name) {
			link.Image = &api.MediaImage{ID: link.File.ID, Name: link.File.Name}
		}
		linkKeys[markdownfile.Decode(link.Destination)] = true
	}
	if (item.Kind == "assistant" || item.Kind == "user") && item.Status == "completed" {
		artifacts, links, _ := workerWorkspaceCitations(s, item.Text)
		for _, a := range artifacts {
			if !artifactIDs[a.ID] {
				item.Artifacts = append(item.Artifacts, a)
				artifactIDs[a.ID] = true
			}
		}
		for _, link := range links {
			key := markdownfile.Decode(link.Destination)
			if !linkKeys[key] {
				item.Links = append(item.Links, link)
				linkKeys[key] = true
			}
		}
	}
	return item
}

func (e *Engine) ReadWorkFile(ctx context.Context, taskID, id string) (api.WorkFileContent, error) {
	if err := ctx.Err(); err != nil {
		return api.WorkFileContent{}, err
	}
	e.mu.Lock()
	s := e.workers[taskID]
	path, err := e.artifact(s, id)
	workspace, workPath := "", ""
	if err != nil && s != nil && s.Workspace != "" && strings.HasPrefix(id, workerWorkspaceArtifactPrefix) {
		workspace = s.Workspace
		for _, item := range s.Items {
			if (item.Kind == "assistant" || item.Kind == "user") && item.Status == "completed" {
				_, _, paths := workerWorkspaceCitations(s, item.Text)
				if p := paths[id]; p != "" {
					workPath = p
					break
				}
			}
		}
	}
	e.mu.Unlock()
	if err == nil {
		data, readErr := os.ReadFile(path)
		if readErr != nil || ctx.Err() != nil {
			return api.WorkFileContent{}, errors.Join(readErr, ctx.Err())
		}
		return api.WorkFileContent{Name: filepath.Base(path), MediaType: http.DetectContentType(data), Data: data}, nil
	}
	if workPath == "" {
		return api.WorkFileContent{}, err
	}
	f, real, openErr := markdownfile.OpenContainedFile(workspace, workPath)
	if openErr != nil {
		return api.WorkFileContent{}, openErr
	}
	defer f.Close()
	info, statErr := f.Stat()
	if statErr != nil || !info.Mode().IsRegular() || info.Size() > api.MaxWorkFileBytes {
		return api.WorkFileContent{}, errors.New("Worker file is not a bounded regular file")
	}
	data, readErr := io.ReadAll(io.LimitReader(f, api.MaxWorkFileBytes+1))
	if readErr != nil || len(data) > api.MaxWorkFileBytes || ctx.Err() != nil {
		return api.WorkFileContent{}, errors.Join(readErr, ctx.Err(), errors.New("Worker file exceeds limit"))
	}
	return api.WorkFileContent{Name: filepath.Base(real), MediaType: http.DetectContentType(data), Data: data}, nil
}

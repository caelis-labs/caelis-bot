package acp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	wire "github.com/caelis-labs/acp-go-sdk"
	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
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
	if image && s.Task.ID == "" {
		destination := "acp-attachment:" + artifact.ID
		item.Links = append(item.Links, api.ChatLink{Destination: destination, File: artifact})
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
func (e *Engine) ReadWorkFile(ctx context.Context, taskID, id string) (api.WorkFileContent, error) {
	e.mu.Lock()
	path, err := e.artifact(e.workers[taskID], id)
	e.mu.Unlock()
	if err != nil {
		return api.WorkFileContent{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil || ctx.Err() != nil {
		return api.WorkFileContent{}, errors.Join(err, ctx.Err())
	}
	return api.WorkFileContent{Name: filepath.Base(path), MediaType: http.DetectContentType(data), Data: data}, nil
}

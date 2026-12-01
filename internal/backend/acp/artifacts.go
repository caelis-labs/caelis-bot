package acp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/markdownfile"
	"github.com/caelis-labs/caelis-bot/internal/workerfiles"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	mdtext "github.com/yuin/goldmark/text"
)

const maxInputBytes = 4 << 20

var markdownLink = regexp.MustCompile(`!?\[([^\]]+)\]\(([^)]+)\)`)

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

// Only a parsed link to an existing file within the original visible workspace
// can acquire a handle. Retained bytes keep earlier cards stable after edits.
func (e *Engine) publishLinks(s *session, item *api.Item) {
	if s.Workspace == "" || item.Text == "" {
		return
	}
	root, err := os.OpenRoot(s.Workspace)
	if err != nil {
		return
	}
	defer root.Close()
	seen := map[string]bool{}
	admitted := map[string]bool{}
	input := []byte(item.Text)
	doc := goldmark.DefaultParser().Parse(mdtext.NewReader(input))
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering || len(item.Links) >= 16 {
			return ast.WalkContinue, nil
		}
		var raw []byte
		switch v := n.(type) {
		case *ast.Link:
			raw = v.Destination
		case *ast.Image:
			raw = v.Destination
		default:
			return ast.WalkContinue, nil
		}
		destination, name := markdownfile.LinkTarget(raw)
		if seen[destination] {
			return ast.WalkContinue, nil
		}
		seen[destination] = true
		file, digest, _ := strings.Cut(name, "#sha256=")
		parsed, err := url.Parse(file)
		if err != nil || parsed.Host != "" || parsed.Scheme != "" && parsed.Scheme != "file" {
			return ast.WalkContinue, nil
		}
		p := markdownfile.ScopePath(markdownfile.Path(file))
		if filepath.IsAbs(p) {
			p, err = filepath.Rel(s.Workspace, p)
		}
		if err != nil || !visiblePath(p) {
			return ast.WalkContinue, nil
		}
		real, err := filepath.EvalSymlinks(filepath.Join(s.Workspace, p))
		if err != nil {
			return ast.WalkContinue, nil
		}
		base, err := filepath.EvalSymlinks(s.Workspace)
		if err != nil {
			return ast.WalkContinue, nil
		}
		rel, err := filepath.Rel(base, real)
		if err != nil || !visiblePath(rel) {
			return ast.WalkContinue, nil
		}
		info, err := root.Stat(rel)
		if err != nil || !info.Mode().IsRegular() || info.Size() > api.MaxWorkFileBytes {
			return ast.WalkContinue, nil
		}
		f, err := root.Open(rel)
		if err != nil {
			return ast.WalkContinue, nil
		}
		data, err := io.ReadAll(io.LimitReader(f, api.MaxWorkFileBytes+1))
		_ = f.Close()
		if err != nil || len(data) > api.MaxWorkFileBytes {
			return ast.WalkContinue, nil
		}
		a2ui := strings.EqualFold(filepath.Ext(p), ".a2ui")
		sum := sha256.Sum256(data)
		if a2ui && (len(data) > 8192 || !utf8.Valid(data) || digest != hex.EncodeToString(sum[:])) {
			return ast.WalkContinue, nil
		}
		id := "acp-file-" + api.WorkFingerprint([]string{e.owner(s), item.ID, destination, hex.EncodeToString(sum[:])})
		artifact := api.Artifact{ID: id, Name: filepath.Base(p), A2UI: a2ui}
		dir := filepath.Join(e.options.Directory, "acp-artifacts", id)
		if err = os.MkdirAll(dir, 0700); err != nil {
			return ast.WalkContinue, nil
		}
		target := filepath.Join(dir, artifact.Name)
		if err = os.WriteFile(target, data, 0600); err != nil {
			return ast.WalkContinue, nil
		}
		item.Artifacts = append(item.Artifacts, artifact)
		link := api.ChatLink{Destination: destination, File: artifact}
		switch strings.ToLower(filepath.Ext(p)) {
		case ".png", ".jpg", ".jpeg", ".gif", ".webp":
			link.Source = &api.ChatImageSource{Name: artifact.Name, Open: func() (*os.File, error) { return os.Open(target) }}
		}
		item.Links = append(item.Links, link)
		admitted[string(raw)] = true
		return ast.WalkContinue, nil
	})
	if len(item.Links) > 0 {
		item.ChatText = item.Text
		item.Text = markdownLink.ReplaceAllStringFunc(item.Text, func(match string) string {
			parts := markdownLink.FindStringSubmatch(match)
			if admitted[strings.Trim(parts[2], "<>")] {
				return parts[1]
			}
			return match
		})
	}
}

func visiblePath(path string) bool {
	if !filepath.IsLocal(path) || path == "." {
		return false
	}
	for _, part := range strings.Split(filepath.Clean(path), string(filepath.Separator)) {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}

func (e *Engine) Artifact(id string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.artifact(e.resident, id)
}
func (e *Engine) artifact(s *session, id string) (string, error) {
	if s != nil && strings.HasPrefix(id, "acp-file-") && filepath.IsLocal(id) && filepath.Base(id) == id {
		for _, item := range s.Items {
			for _, file := range item.Artifacts {
				if file.ID == id && filepath.IsLocal(file.Name) && filepath.Base(file.Name) == file.Name {
					path := filepath.Join(e.options.Directory, "acp-artifacts", id, file.Name)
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

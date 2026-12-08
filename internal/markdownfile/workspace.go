package markdownfile

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// WorkspaceCitation is a Markdown link or image destination verified to point
// to a regular file strictly inside a specific owned workspace root.
type WorkspaceCitation struct {
	Destination string
	RealPath    string
	RelPath     string
	Name        string
	Image       bool
}

// IsImageExt reports whether path has a supported chat preview image extension.
func IsImageExt(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	default:
		return false
	}
}

// ResolveWorkspaceCitations parses Markdown links and images in source and
// returns only citations that resolve (after percent-decoding, file:// URI
// parsing, and symlink evaluation) to regular files strictly inside workspace
// (excluding .attachments). Unowned, escaping, or missing paths are ignored.
func ResolveWorkspaceCitations(workspace, source string) []WorkspaceCitation {
	if workspace == "" || !strings.Contains(source, "]") {
		return nil
	}
	root, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return nil
	}
	document := goldmark.DefaultParser().Parse(text.NewReader([]byte(source)))
	var out []WorkspaceCitation
	indexByKey := make(map[string]int)
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		var target []byte
		var isImageNode bool
		switch n := node.(type) {
		case *ast.Link:
			target = n.Destination
		case *ast.Image:
			target, isImageNode = n.Destination, true
		default:
			return ast.WalkContinue, nil
		}
		destination, name := LinkTarget(target)
		key := Decode(destination)
		if idx, seen := indexByKey[key]; seen {
			if isImageNode && IsImageExt(out[idx].RealPath) {
				out[idx].Image = true
			}
			return ast.WalkContinue, nil
		}
		if destination == "" || strings.HasPrefix(destination, "#") {
			return ast.WalkContinue, nil
		}
		rawPath := Path(name)
		if rawPath == "" {
			return ast.WalkContinue, nil
		}
		if !filepath.IsAbs(rawPath) {
			u, err := url.Parse(name)
			if err != nil || u.Scheme != "" || u.Host != "" || filepath.VolumeName(rawPath) != "" {
				return ast.WalkContinue, nil
			}
			rawPath = filepath.Join(workspace, rawPath)
		}
		rawPath = filepath.Clean(rawPath)
		file, ok := RegularFile(rawPath)
		if !ok {
			return ast.WalkContinue, nil
		}
		real, err := filepath.EvalSymlinks(file)
		if err != nil {
			return ast.WalkContinue, nil
		}
		rel, ok := workspaceRelative(root, real)
		if !ok {
			return ast.WalkContinue, nil
		}
		indexByKey[key] = len(out)
		out = append(out, WorkspaceCitation{
			Destination: destination,
			RealPath:    real,
			RelPath:     rel,
			Name:        filepath.Base(real),
			Image:       IsImageExt(real),
		})
		return ast.WalkContinue, nil
	})
	return out
}

func workspaceRelative(root, real string) (string, bool) {
	rel, err := filepath.Rel(root, real)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return "", false
	}
	first, _, _ := strings.Cut(rel, string(filepath.Separator))
	if strings.EqualFold(first, ".attachments") {
		return "", false
	}
	return rel, true
}

// OpenContainedFile revalidates that target resolves to a regular file inside
// workspace (excluding .attachments) and opens it via os.OpenRoot to prevent
// symlink escapes between validation and read.
func OpenContainedFile(workspace, target string) (*os.File, string, error) {
	root, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return nil, "", errors.New("original Worker file unavailable")
	}
	real, err := filepath.EvalSymlinks(target)
	if err != nil {
		return nil, "", errors.New("original Worker file unavailable")
	}
	rel, ok := workspaceRelative(root, real)
	if !ok {
		return nil, "", errors.New("original Worker file unavailable")
	}
	scope, err := os.OpenRoot(root)
	if err != nil {
		return nil, "", errors.New("original Worker file unavailable")
	}
	defer scope.Close()
	info, err := scope.Lstat(rel)
	if err != nil || !info.Mode().IsRegular() {
		return nil, "", errors.New("original Worker file unavailable")
	}
	f, err := scope.Open(rel)
	if err != nil {
		return nil, "", errors.New("original Worker file unavailable")
	}
	current, err := f.Stat()
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(info, current) {
		_ = f.Close()
		return nil, "", errors.New("original Worker file unavailable")
	}
	return f, real, nil
}

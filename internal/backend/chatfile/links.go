// Package chatfile projects assistant Markdown under an adapter-owned file scope.
package chatfile

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/markdownfile"
	"github.com/caelis-labs/caelis-bot/internal/messageimage"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

const CitationPrefix = "chat-citation-"

// A linked screenshot is a single delivery in the text-only projection.
// Keep its title instead of leaking the outer document path.
// Match the whole linked image first, even if only its inner image is local.
const linkPath = `(?:<[^>\n]+>|[^)\n]+)`

var artifactLink = regexp.MustCompile(`\[(?:!\[([^\]\n]*)\]\(` + linkPath + `\)|([^\]\n]+))\]\((` + linkPath + `)\)`)

// The adapter owns the durable handle map. Only Codex also binds temporary
// results from native activity outside the Notebook.
type Projector struct {
	Notebook, StateFile, Namespace string
	History                        bool
	Artifacts                      map[string]string
	Register                       func(id, path string) bool
	BoundTemp                      func(string) bool
}

func (s Projector) boundTemp(path string) bool {
	return s.BoundTemp != nil && s.BoundTemp(path)
}

// Preserve the original Codex handle format. Other owners scope the same
// message and destination to their own conversation.
func (s Projector) opaque(a, b string) string {
	sum := sha256.Sum256([]byte(s.Namespace + a + "\x00" + b))
	return hex.EncodeToString(sum[:16])
}

// CardTarget separates a checker's optional pin before decoding file URLs.
// A malformed pin can never fall back to reading the unchecked draft.
func CardTarget(name string) (string, string, bool) {
	base, pin, found := strings.Cut(name, "#sha256=")
	if !strings.EqualFold(filepath.Ext(markdownfile.Path(base)), ".a2ui") {
		return name, "", false
	}
	if found {
		if _, err := hex.DecodeString(pin); len(pin) != 64 || err != nil || strings.ToLower(pin) != pin {
			return "", "", false
		}
	}
	return base, pin, true
}

func (s Projector) Project(view *api.Item) {
	if s.Notebook == "" || !strings.Contains(view.Text, "]") {
		return
	}
	document := goldmark.DefaultParser().Parse(text.NewReader([]byte(view.Text)))
	seen := make(map[string]string)
	destinations := make(map[string]string)
	artifacts := make(map[string]bool)
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		var target []byte
		switch n := node.(type) {
		case *ast.Link:
			target = n.Destination
		case *ast.Image:
			target = n.Destination
		default:
			return ast.WalkContinue, nil
		}
		destination, name := markdownfile.LinkTarget(target)
		value := markdownfile.Decode(destination)
		filename, visited := seen[value]
		if !visited {
			link, ok := s.chatLink(view.ID, destination, name)
			if ok {
				filename = link.File.Name
				view.Links = append(view.Links, link)
				if link.File.ID != "" && !artifacts[link.File.ID] {
					view.Artifacts = append(view.Artifacts, link.File)
					artifacts[link.File.ID] = true
				}
			}
			seen[value] = filename
		}
		if filename != "" {
			destinations[string(target)] = filename
		}
		return ast.WalkContinue, nil
	})
	if len(view.Links) == 0 {
		return
	}
	view.ChatText = view.Text
	// Keep the established text-only projection for the channels. Only the
	// parsed links admitted above participate in this compatibility path.
	view.Text = artifactLink.ReplaceAllStringFunc(view.Text, func(match string) string {
		parts := artifactLink.FindStringSubmatch(match)
		filename := destinations[strings.Trim(parts[3], "<>")]
		if filename == "" {
			return match
		}
		label := parts[1] + parts[2] // image alt or ordinary link text
		if strings.TrimSpace(label) == "" {
			return filename
		}
		return label
	})
}

func (s Projector) chatLink(messageID, destination, name string) (api.ChatLink, bool) {
	name, digest, card := CardTarget(name)
	path := markdownfile.Path(name)
	if path == "" || strings.HasPrefix(destination, "#") {
		return api.ChatLink{}, false
	}
	if !filepath.IsAbs(path) {
		u, err := url.Parse(name)
		if err != nil || u.Scheme != "" || u.Host != "" || filepath.VolumeName(path) != "" {
			return api.ChatLink{}, false
		}
		path = filepath.Join(s.Notebook, path)
	}
	path = filepath.Clean(path)
	scope := markdownfile.ScopePath(path)
	// Only Notebook paths (except private uploads) or already-bound temporary
	// results can become file citations. A missing Notebook path has no handle.
	if scope == "" || privateChatAttachment(s.Notebook, scope) ||
		!notebookRelative(s.Notebook, scope) && !s.boundTemp(path) {
		return api.ChatLink{}, false
	}
	if card {
		return s.chatA2uiLink(messageID, destination, path, digest)
	}
	link := api.ChatLink{Destination: destination, File: api.Artifact{Name: filepath.Base(path)}}
	if messageID != "" && strings.HasPrefix(filepath.Base(filepath.Dir(path)), notebook.DeliveryPrefix) {
		id := notebook.SnapshotPrefix + s.opaque(messageID, path)
		snapshot := s.Artifacts[id]
		if snapshot != "" {
			// Replays keep the original binding even after the staged file
			// is gone. A broken snapshot cannot fall back to a newer file.
			if _, err := notebook.VerifiedSnapshot(snapshot); err != nil {
				return link, true
			}
		} else if !s.History {
			if saved, ok := notebook.RetainSnapshot(s.Notebook, path); ok {
				if !s.Register(id, saved) {
					return link, true
				}
				snapshot = saved
			}
		}
		if snapshot != "" {
			link.File.ID = id
			if markdownfile.IsImageExt(path) {
				if s.History {
					link.Image = &api.MediaImage{Name: filepath.Base(path), ID: messageimage.ResultImageID(id)}
				} else {
					link.Source = ImageSource(filepath.Dir(snapshot), snapshot)
				}
			}
			return link, true
		}
	}
	if s.History && notebookRelative(s.Notebook, scope) && markdownfile.IsImageExt(scope) {
		link.Image = s.historicalImage(messageID, path)
		return link, true
	}
	file, root, ok := s.CitationFile(path)
	if !ok {
		return link, true
	}
	id := s.opaque("artifact", path)
	if root != "" && markdownfile.IsImageExt(file) {
		if s.History { // A symlink or line citation may resolve to an image.
			link.Image = s.historicalImage(messageID, path)
			return link, true
		}
		id = s.imageID(messageID, path)
		link.Source = ImageSource(root, file)
	}
	if !s.Register(CitationPrefix+id, path) {
		link.Source = nil
		return link, true
	}
	link.File.ID = id
	return link, true
}

func (s Projector) imageID(messageID, path string) string {
	return s.opaque("image\x00"+messageID, path)
}

// RestoreImages reconnects a saved binding (which omits file openers) to
// the media store. Older path-only citations cannot identify a reply's image.
func (s Projector) RestoreImages(item *api.Item) {
	for i := range item.Links {
		link := &item.Links[i]
		if link.Source != nil || link.Image != nil || link.File.ID == "" || link.File.A2UI {
			continue
		}
		if strings.HasPrefix(link.File.ID, notebook.SnapshotPrefix) && markdownfile.IsImageExt(s.Artifacts[link.File.ID]) {
			link.Image = &api.MediaImage{Name: link.File.Name, ID: messageimage.ResultImageID(link.File.ID)}
			continue
		}
		path := s.Artifacts[CitationPrefix+link.File.ID]
		if markdownfile.IsImageExt(path) {
			link.Image = s.historicalImage(item.ID, path)
		}
	}
}

// A replay can look up a message's retained image, never capture today's
// contents of the path. Keep the placeholder even when no file exists so
// the native desktop cannot resolve an absolute link a second time.
func (s Projector) historicalImage(messageID, path string) *api.MediaImage {
	image := &api.MediaImage{Name: filepath.Base(path), Unavailable: true}
	id := s.imageID(messageID, path)
	if messageID != "" && s.Artifacts[CitationPrefix+id] == path {
		image.ID = messageimage.ResultImageID(id)
	}
	return image
}

func notebookRelative(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return false
	}
	return !privateChatAttachment(root, path)
}

func privateChatAttachment(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	first, _, _ := strings.Cut(rel, string(filepath.Separator))
	return strings.EqualFold(first, ".attachments")
}

func (s Projector) CitationFile(path string) (file, root string, ok bool) {
	file, ok = markdownfile.RegularFile(path)
	if !ok || privateChatAttachment(s.Notebook, file) {
		return "", "", false
	}
	if !notebookRelative(s.Notebook, file) {
		if s.boundTemp(path) {
			return file, "", true
		}
		return "", "", false
	}
	root, err := filepath.EvalSymlinks(s.Notebook)
	real, realErr := filepath.EvalSymlinks(file)
	if err == nil && realErr == nil && notebookRelative(root, real) {
		return real, root, true
	}
	// The installed bot-core link is a specific, existing file citation.
	if s.BoundTemp != nil && file == filepath.Join(s.Notebook, ".agents", "skills", "bot-core", "SKILL.md") && realErr == nil {
		want, err := filepath.EvalSymlinks(filepath.Join(filepath.Dir(s.Notebook), "app-skills", "bot-core", "SKILL.md"))
		if err == nil && real == want {
			return file, "", true
		}
	}
	return "", "", false
}

func ImageSource(root, file string) *api.ChatImageSource {
	rel, err := filepath.Rel(root, file)
	if err != nil || !filepath.IsLocal(rel) {
		return nil
	}
	return &api.ChatImageSource{Name: filepath.Base(file), Open: func() (*os.File, error) {
		if real, err := filepath.EvalSymlinks(root); err != nil || real != root {
			return nil, errors.New("chat image unavailable")
		}
		scope, err := os.OpenRoot(root)
		if err != nil {
			return nil, err
		}
		defer scope.Close()
		info, err := scope.Lstat(rel)
		if err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("chat image unavailable")
		}
		f, err := scope.Open(rel)
		if err != nil {
			return nil, err
		}
		current, err := f.Stat()
		if err != nil || !os.SameFile(info, current) {
			f.Close()
			return nil, errors.New("chat image unavailable")
		}
		return f, nil
	}}
}

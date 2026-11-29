package codex

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

const chatA2uiPrefix = "chat-a2ui-"
const chatA2uiLimit = 8192 // Same UTF-8 source limit as the renderer.

func chatA2uiDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func chatA2uiBytes(f *os.File) ([]byte, error) {
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, chatA2uiLimit+1))
	if err != nil || len(data) > chatA2uiLimit || !utf8.Valid(data) {
		return nil, errors.New("invalid A2UI source")
	}
	return data, nil
}

// A link from the authoring tool carries the digest of the checked bytes.
// Reprojection may recover those exact bytes, even after a missed event.
func (s *Session) chatA2uiLink(messageID, destination, path, digest string) (api.ChatLink, bool) {
	name := filepath.Base(path)
	link := api.ChatLink{Destination: destination, File: api.Artifact{Name: name, A2UI: true}}
	id := chatA2uiPrefix + opaque(messageID, destination)
	if stored := s.artifacts[id]; stored != "" {
		if _, err := verifiedChatA2ui(stored); err == nil {
			link.File.ID = id
		}
		return link, true
	}
	if s.opts.StateFile == "" || messageID == "" {
		return link, true
	}

	file, root, admitted := s.citationFile(path)
	if !admitted {
		return link, true
	}
	if root == "" {
		root = filepath.Dir(file) // Already-bound temporary artifact.
	}
	source := chatImageSource(root, file)
	if source == nil {
		return link, true
	}
	opened, err := source.Open()
	if err != nil {
		return link, true
	}
	data, err := chatA2uiBytes(opened)
	if err != nil || chatA2uiDigest(data) != digest {
		return link, true
	}
	dir := filepath.Join(filepath.Dir(s.opts.StateFile), "chat-a2ui", digest)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return link, true
	}
	retained := filepath.Join(dir, name)
	if err := retainChatA2ui(retained, data); err != nil || !s.registerArtifact(id, retained) {
		return link, true
	}
	link.File.ID = id
	return link, true
}

func retainChatA2ui(path string, data []byte) error {
	if _, err := verifiedChatA2ui(path); err == nil {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".retain-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Chmod(0400)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func verifiedChatA2ui(path string) (string, error) {
	unavailable := errors.New("文件已不可用")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(path), ".a2ui") {
		return "", unavailable
	}
	f, err := os.Open(path)
	if err != nil {
		return "", unavailable
	}
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) {
		f.Close()
		return "", unavailable
	}
	data, err := chatA2uiBytes(f)
	if err != nil || chatA2uiDigest(data) != filepath.Base(filepath.Dir(path)) {
		return "", unavailable
	}
	return path, nil
}

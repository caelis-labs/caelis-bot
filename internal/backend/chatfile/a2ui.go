package chatfile

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

const A2UIPrefix = "chat-a2ui-"

func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func ReadA2UI(f io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(f, api.MaxA2UISourceBytes+1))
	if err != nil || len(data) > api.MaxA2UISourceBytes || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, errors.New("invalid A2UI source")
	}
	return data, nil
}

// A link from the authoring tool carries the digest of the checked bytes.
// Reprojection may recover those exact bytes, even after a missed event.
func (s Projector) chatA2uiLink(messageID, destination, path, digest string) (api.ChatLink, bool) {
	name := filepath.Base(path)
	link := api.ChatLink{Destination: destination, File: api.Artifact{Name: name, A2UI: true}}
	id := A2UIPrefix + s.opaque(messageID, destination)
	if stored := s.Artifacts[id]; stored != "" {
		if _, err := VerifiedA2UI(stored); err == nil {
			link.File.ID = id
		}
		return link, true
	}
	// A replacement, catch-up or older page is not evidence that today's
	// draft is the one that was shown when the message was sent.
	if s.StateFile == "" || messageID == "" || s.History && digest == "" {
		return link, true
	}

	file, root, admitted := s.CitationFile(path)
	if !admitted || !strings.EqualFold(filepath.Ext(file), ".a2ui") {
		return link, true
	}
	if root == "" {
		root = filepath.Dir(file) // Already-bound temporary artifact.
	}
	source := ImageSource(root, file)
	if source == nil {
		return link, true
	}
	opened, err := source.Open()
	if err != nil {
		return link, true
	}
	data, err := ReadA2UI(opened)
	opened.Close()
	if err != nil || digest != "" && Digest(data) != digest {
		return link, true
	}
	rootDir := filepath.Join(filepath.Dir(s.StateFile), "chat-a2ui")
	dir := filepath.Join(rootDir, Digest(data))
	if !privateDirectory(rootDir) || !privateDirectory(dir) {
		return link, true
	}
	retained := filepath.Join(dir, name)
	if err := retainChatA2ui(retained, data); err != nil || !s.Register(id, retained) {
		return link, true
	}
	link.File.ID = id
	return link, true
}

func privateDirectory(path string) bool {
	if err := localstate.EnsurePrivateDirectory(path); err != nil {
		return false
	}
	info, err := os.Lstat(path)
	return err == nil && info.IsDir() && localstate.HasPrivateMode(path, info, 0700)
}

func retainChatA2ui(path string, data []byte) error {
	if _, err := VerifiedA2UI(path); err == nil {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".retain-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err = localstate.ProtectOpenFile(tmp); err == nil {
		_, err = tmp.Write(data)
	}
	if err == nil {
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

func VerifiedA2UI(path string) (string, error) {
	unavailable := errors.New("文件已不可用")
	parent := filepath.Dir(path)
	for _, dir := range []string{parent, filepath.Dir(parent)} {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || !localstate.HasPrivateMode(dir, info, 0700) {
			return "", unavailable
		}
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || !localstate.RestrictedAccess(path, info) || !strings.EqualFold(filepath.Ext(path), ".a2ui") {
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
	data, err := ReadA2UI(f)
	f.Close()
	if err != nil || Digest(data) != filepath.Base(filepath.Dir(path)) {
		return "", unavailable
	}
	return path, nil
}

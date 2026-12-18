package caelis

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/backend/chatfile"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/notebook"
)

// Only retained transcripts can carry these handles. Decode both historical
// result shapes here until the last such transcript is retired.
func historicalArtifact(sid string, raw json.RawMessage) (api.Artifact, bool) {
	var output struct {
		Resource *wire.SessionResource `json:"resource"`
		Result   string                `json:"result"`
	}
	if json.Unmarshal(raw, &output) != nil {
		return api.Artifact{}, false
	}
	if output.Resource == nil && output.Result != "" {
		if json.Unmarshal([]byte(output.Result), &output) != nil {
			return api.Artifact{}, false
		}
	}
	r := output.Resource
	if sid == "" || r == nil || r.Id == "" || r.SessionId != sid {
		return api.Artifact{}, false
	}
	name := artifactName(r.Name)
	return api.Artifact{ID: "resource:" + sid + ":" + r.Id, Name: name, A2UI: strings.EqualFold(filepath.Ext(name), ".a2ui")}, true
}

func artifactName(name string) string {
	switch base := path.Base(strings.ReplaceAll(name, "\\", "/")); base {
	case ".", "..", "/":
		return "artifact"
	default:
		return base
	}
}

func (s *Session) readResource(ctx context.Context, sid, id, owner string) ([]byte, wire.SessionResource, error) {
	s.mu.Lock()
	c := s.client
	owned := sid == s.state.Session.SessionId || slices.Contains(s.state.PastSessions, sid)
	if owner != "" {
		owned = owned && owner == s.chatOwner(sid)
	} else {
		for _, w := range s.state.Workers {
			if sid == w.Binding.SessionId {
				owned = true
			}
		}
	}
	s.mu.Unlock()
	var result wire.SessionResourceContent
	if !owned || c == nil {
		return nil, result.Resource, errors.New("资源不属于当前 Bot")
	}
	e := c.json(ctx, "GET", "/sessions/"+idPath(sid)+"/resources/"+idPath(id)+"/content", nil, &result, "", "")
	if e != nil {
		return nil, result.Resource, e
	}
	data, e := base64.StdEncoding.DecodeString(result.Data)
	if e != nil || len(data) > 8<<20 || result.Resource.Size != len(data) || result.Resource.SessionId != sid || result.Resource.Id != id || result.Resource.Sha256 != digest(data) {
		return nil, result.Resource, errors.New("Caelis 下载完整性校验失败")
	}
	return data, result.Resource, nil
}

// Artifact resolves only registered chat citations and historical native output.
func (s *Session) Artifact(id string) (string, error) {
	return s.ArtifactWithHistory(id, nil)
}

func (s *Session) ArtifactWithHistory(id string, find func(context.Context, string) (api.Item, error)) (string, error) {
	s.mu.Lock()
	if strings.HasPrefix(id, notebook.SnapshotPrefix) {
		retained := s.state.ChatFiles[id]
		s.mu.Unlock()
		return notebook.VerifiedSnapshot(retained)
	}
	if strings.HasPrefix(id, chatfile.A2UIPrefix) {
		path := s.state.ChatFiles[id]
		s.mu.Unlock()
		return chatfile.VerifiedA2UI(path)
	}
	if path := s.state.ChatFiles[chatfile.CitationPrefix+id]; path != "" {
		projector := s.chatFiles(s.state.Session.SessionId)
		s.mu.Unlock()
		if file, _, ok := projector.CitationFile(path); ok {
			return file, nil
		}
		return "", errors.New("文件已不可用")
	}
	parts := strings.Split(id, ":")
	if len(parts) != 3 || parts[0] != "resource" || parts[1] == "" || parts[2] == "" {
		s.mu.Unlock()
		return "", errors.New("未知的文件")
	}
	sid := parts[1]
	hasFile := func(item api.Item) bool {
		return slices.ContainsFunc(item.Artifacts, func(a api.Artifact) bool { return a.ID == id })
	}
	v := s.state.Views[sid]
	owned := v != nil && slices.ContainsFunc(v.Items, hasFile)
	owner := ""
	if !owned && (sid == s.state.Session.SessionId || slices.Contains(s.state.PastSessions, sid)) {
		owner = s.chatOwner(sid)
	}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !owned {
		if find == nil || owner == "" {
			return "", errors.New("未知的文件")
		}
		// Only canonical PublishArtifact results use the resource handle as
		// their native item ID. Neither Markdown nor a known Session suffices.
		row, err := find(ctx, api.ChatID(owner, id))
		if err != nil || row.ChatOwner != owner || row.Kind != "tool" || row.Status != "completed" || !hasFile(row) {
			return "", errors.New("未知的文件")
		}
	}
	data, resource, e := s.readResource(ctx, sid, parts[2], owner)
	if e != nil {
		return "", e
	}
	dir := filepath.Join(filepath.Dir(s.path), "downloads")
	if e = localstate.EnsurePrivateDirectory(dir); e != nil {
		return "", e
	}
	if e = privateDir(dir); e != nil {
		return "", e
	}
	target := filepath.Join(dir, digest([]byte(id))[:16]+"-"+artifactName(resource.Name))
	f, e := os.CreateTemp(dir, ".download-*")
	if e != nil {
		return "", e
	}
	defer os.Remove(f.Name())
	if e = localstate.ProtectOpenFile(f); e == nil {
		_, e = f.Write(data)
	}
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e == nil {
		e = closeErr
	}
	if e != nil {
		return "", e
	}
	if e = os.Rename(f.Name(), target); e != nil {
		return "", e
	}
	return target, nil
}

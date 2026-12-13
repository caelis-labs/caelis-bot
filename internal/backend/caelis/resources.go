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
)

func projectPublishedArtifact(v *view, turn string, raw json.RawMessage) {
	var output struct {
		Resource *wire.SessionResource `json:"resource"`
		Result   string                `json:"result"`
	}
	if json.Unmarshal(raw, &output) != nil {
		return
	}
	if output.Resource == nil && output.Result != "" {
		// Older retained events wrapped the descriptor in JSON text.
		if err := json.Unmarshal([]byte(output.Result), &output); err != nil {
			return
		}
	}
	resource := output.Resource
	if resource == nil || resource.Id == "" || resource.SessionId != v.State.SessionId {
		return
	}
	id := "resource:" + v.State.SessionId + ":" + resource.Id
	if slices.ContainsFunc(v.Items, func(item api.Item) bool { return item.ID == id }) {
		return
	}
	name := artifactName(resource.Name)
	v.Items = append(v.Items, api.Item{ID: id, TurnKey: turn, Kind: "tool", Text: "文件已生成", Status: "completed",
		Artifacts: []api.Artifact{{ID: id, Name: name, A2UI: strings.EqualFold(filepath.Ext(name), ".a2ui")}}})
}

func artifactName(name string) string {
	switch base := path.Base(strings.ReplaceAll(name, "\\", "/")); base {
	case ".", "..", "/":
		return "artifact"
	default:
		return base
	}
}

func (s *Session) UploadResource(ctx context.Context, op, name, media string, data []byte) (wire.SessionResource, error) {
	s.step.Lock()
	defer s.step.Unlock()
	s.mu.Lock()
	sid := s.state.Session.SessionId
	s.mu.Unlock()
	return s.uploadResource(ctx, sid, op, name, media, data)
}
func (s *Session) uploadResource(ctx context.Context, sid, op, name, media string, data []byte) (wire.SessionResource, error) {
	var out wire.SessionResource
	if len(data) > 8<<20 {
		return out, errors.New("附件超过 8 MB")
	}
	body := wire.SessionResourceRequest{OperationId: &op, SessionId: &sid, Name: name, MediaType: media, Data: base64.StdEncoding.EncodeToString(data), Sha256: digest(data)}
	path := "/sessions/" + idPath(sid) + "/resources"
	e := s.typedMutation(ctx, op, path, body, &out)
	if e != nil {
		return out, e
	}
	if out.SessionId != sid || out.Id == "" || out.Size != len(data) || out.Sha256 != digest(data) {
		return out, errors.New("Caelis 上传摘要不匹配")
	}
	return out, nil
}
func (s *Session) ReadResource(ctx context.Context, sid, id string) ([]byte, wire.SessionResource, error) {
	s.mu.Lock()
	c := s.client
	owned := sid == s.state.Session.SessionId || slices.Contains(s.state.PastSessions, sid)
	for _, w := range s.state.Workers {
		if sid == w.Binding.SessionId {
			owned = true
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
	s.mu.Lock()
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
	owned := false
	for _, v := range s.state.Views {
		for _, item := range v.Items {
			for _, a := range item.Artifacts {
				if a.ID == id {
					owned = true
				}
			}
		}
	}
	s.mu.Unlock()
	parts := strings.Split(id, ":")
	if !owned || len(parts) != 3 || parts[0] != "resource" {
		return "", errors.New("未知的文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	data, resource, e := s.ReadResource(ctx, parts[1], parts[2])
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

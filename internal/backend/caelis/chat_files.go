package caelis

import (
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/chatfile"
)

func (s *Session) chatFiles(sid string) chatfile.Projector {
	var notebook string
	if s.tools != nil && !s.retainedWorkers {
		notebook = s.tools.NotebookDirectory
	}
	return chatfile.Projector{Notebook: notebook, StateFile: s.path, Namespace: "caelis\x00" + sid + "\x00",
		Artifacts: s.state.ChatFiles, Register: func(id, path string) bool {
			if s.state.ChatFiles == nil {
				s.state.ChatFiles = make(map[string]string)
			}
			s.state.ChatFiles[id] = path
			return true
		}}
}

// The JSON clone omits the host-only opener needed by the image store.
func copyChatSources(dst, src []api.Item) {
	for i := range dst {
		for j := range dst[i].Links {
			if source := src[i].Links[j].Source; source != nil {
				dst[i].Links[j].Source = pointer(*source)
			}
		}
	}
}

// Apply only to committed resident pages. The original item, its registered
// references and the feed cursor share one checkpoint, including on replay.
func (s *Session) projectResidentFiles(sid string, items []api.Item, history bool) {
	if s.tools == nil || s.tools.NotebookDirectory == "" || s.retainedWorkers || sid == "" {
		return
	}
	for i := range items {
		item := &items[i]
		if item.Kind != "assistant" || item.Status != "completed" {
			continue
		}
		if history && item.ChatText != "" {
			s.chatFiles(sid).RestoreImages(item)
		} else if item.ChatText == "" && strings.Contains(item.Text, "]") {
			files := s.chatFiles(sid)
			files.History = history
			files.Project(item)
		}
	}
}

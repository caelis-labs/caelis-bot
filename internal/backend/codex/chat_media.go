package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/chatfile"
)

func chatItemText(item api.Item) string {
	if item.ChatText != "" {
		return item.ChatText
	}
	return item.Text
}

func (s *Session) chatFiles() chatfile.Projector {
	return chatfile.Projector{Notebook: s.opts.Directory, StateFile: s.opts.StateFile,
		Artifacts: s.artifacts, Register: s.registerArtifact, BoundTemp: s.boundTempArtifact}
}

func (s *Session) projectChatLinks(view *api.Item, history bool) {
	files := s.chatFiles()
	files.History = history
	files.Project(view)
}

func (s *Session) projectImageOutput(thread string, view *api.Item, file string) {
	if s.client == nil || thread == "" || thread != s.binding.ThreadID || filepath.Base(thread) != thread || !filepath.IsLocal(thread) ||
		!filepath.IsAbs(s.client.home) || !filepath.IsAbs(file) {
		return
	}
	root := filepath.Join(s.client.home, "generated_images", thread)
	file = filepath.Clean(file)
	if filepath.Dir(file) != root || !strings.EqualFold(filepath.Ext(file), ".png") {
		return
	}
	home, err := filepath.EvalSymlinks(s.client.home)
	canonical := filepath.Join(home, "generated_images", thread)
	real, realErr := filepath.EvalSymlinks(root)
	if err != nil || realErr == nil && real != canonical || realErr != nil && !errors.Is(realErr, os.ErrNotExist) {
		return
	}
	view.Kind, view.Text = "tool", ""
	view.ImageOutput = chatfile.ImageSource(canonical, filepath.Join(canonical, filepath.Base(file)))
}

// The native summary omits ImageGen items and older Markdown. Restore missing
// displays from one recent page after admission. This read does not apply
// historical turn or tool lifecycle.
func (s *Session) observeRecentChatMedia(c *Client, epoch uint64, thread string) {
	if !filepath.IsAbs(c.home) || !filepath.IsLocal(thread) || filepath.Base(thread) != thread {
		return
	}
	dir := filepath.Join(c.home, "generated_images", thread)
	s.mu.Lock()
	hasFiles := len(s.binding.Artifacts) > 0
	s.mu.Unlock()
	if !hasFiles {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return
		}
	}
	ctx, cancel := s.operation(context.Background(), 5*time.Second)
	defer cancel()
	const limit = 5
	var page turnPage
	if err := callDecode(ctx, c, "thread/turns/list", map[string]any{
		"threadId": thread, "limit": limit, "sortDirection": "desc", "itemsView": "full",
	}, &page); err != nil || len(page.Data) > limit {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != c || s.epoch != epoch || s.binding.ThreadID != thread || s.closed || s.closing {
		return
	}
	changed := false
	var repairs []api.Item
	for _, turn := range slices.Backward(page.Data) {
		if turn.ID == "" {
			continue
		}
		anchors := imageReplyAnchors(turn)
		for _, item := range turn.Items {
			if item.ID == "" {
				continue
			}
			key := opaque(turn.ID, item.ID)
			switch {
			case item.Type == "agentMessage" && terminal(turn.Status) && len(item.Questions) == 0 && len(repairs) < 100:
				reply := api.Item{ID: key, TurnKey: opaque(turn.ID), Text: item.Text, ChatOwner: opaque("codex", thread)}
				s.projectChatLinks(&reply, true)
				if len(reply.Links) > 0 {
					repairs = append(repairs, reply)
				}
			case item.Type == "imageGeneration" && item.Status == "completed":
				_, alreadyObserved := s.items[key]
				s.applyItem(thread, turn.ID, item, true)
				if index, ok := s.items[key]; ok && s.state.Items[index].ImageOutput != nil {
					if !alreadyObserved {
						s.state.Items[index].ChatHistoryOnly = true
					}
					if before := anchors[item.ID]; before != "" {
						s.state.Items[index].BeforeItem = before
					}
					changed = true
				}
			}
		}
	}
	s.state.ChatLinkRepairs = repairs
	if changed || len(repairs) > 0 {
		s.update()
	}
}

func imageReplyAnchors(turn nativeTurn) map[string]string {
	var nextReply string
	anchors := make(map[string]string)
	for _, item := range slices.Backward(turn.Items) {
		switch item.Type {
		case "agentMessage":
			if item.ID != "" && strings.TrimSpace(item.Text) != "" {
				nextReply = opaque(turn.ID, item.ID)
			}
		case "imageGeneration":
			anchors[item.ID] = nextReply
		}
	}
	return anchors
}

// A delayed completion can arrive after an already visible final reply.
func (s *Session) positionLateImage(turn, id string) {
	index, ok := s.items[opaque(turn, id)]
	if !ok || s.state.Items[index].ImageOutput == nil || s.state.Items[index].BeforeItem != "" {
		return
	}
	result := &s.state.Items[index]
	for _, reply := range slices.Backward(s.state.Items) {
		if reply.TurnKey == result.TurnKey && reply.Kind == "assistant" && strings.TrimSpace(reply.Text) != "" {
			result.BeforeItem = reply.ID
			return
		}
	}
}

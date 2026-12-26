package backend

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/messageimage"
)

func ConfigureMessageMedia(s *Service, root string) error {
	s.messageMedia, s.messageMediaError = messageimage.Open(root)
	if s.messageMediaError == nil {
		s.mu.Lock()
		for _, item := range s.messageMedia.Pending() {
			s.outbox = append(s.outbox, outgoingMessage{item: item, after: restoredOutgoingTail})
		}
		s.mu.Unlock()
	}
	return s.messageMediaError
}

const restoredOutgoingTail = "__restored_outgoing_tail__"

// MediaImage is an opaque, read-only, App-owned byte lookup for ordinary chat
// images and task-owned Worker image artifacts. It cannot be used to address an
// arbitrary local file.
func (s *Service) MediaImage(id string, thumbnail bool) (string, error) {
	if copy, handled, err := s.taskArtifactCopy(id); handled {
		if err != nil || copy.Path == "" {
			return "", errors.New("image unavailable")
		}
		return s.taskImageDataURL(copy, thumbnail)
	}
	return s.messageMedia.DataURL(id, thumbnail)
}

// OriginalMediaImage keeps paths and full-size clipboard bytes inside the host.
func OriginalMediaImage(s *Service, id string) (api.InputFile, []byte, error) {
	if copy, handled, err := s.taskArtifactCopy(id); handled {
		if err != nil || copy.Path == "" {
			return api.InputFile{}, nil, errors.New("image unavailable")
		}
		f, err := os.Open(copy.Path)
		if err != nil {
			return api.InputFile{}, nil, err
		}
		defer f.Close()
		data, err := messageimage.OriginalFileBytes(f)
		return api.InputFile{Name: copy.Name, Path: copy.Path}, data, err
	}
	file, data, _, err := s.messageMedia.Original(id)
	return file, data, err
}

func (s *Service) quotedMediaFile(item api.Item, id string) (api.InputFile, error) {
	if item.Kind == "user" && item.RequestID != "" {
		item = s.presentChatItem(item)
	}
	if screenID, ok := strings.CutPrefix(id, "screen:"); ok && item.Screen != nil &&
		slices.ContainsFunc(item.Screen.Images, func(image api.ScreenImage) bool { return image.ID == screenID }) {
		file, _, err := OriginalScreenImage(s, screenID)
		return file, err
	}
	matches := func(image api.MediaImage) bool { return image.ID == id && !image.Unavailable }
	if item.Media != nil && slices.ContainsFunc(item.Media.Images, matches) ||
		slices.ContainsFunc(item.Links, func(link api.ChatLink) bool { return link.Image != nil && matches(*link.Image) }) {
		file, _, err := OriginalMediaImage(s, id)
		return file, err
	}
	return api.InputFile{}, errors.New("image is not attached to the original chat message")
}

func (s *Service) taskImageDataURL(copy api.TaskFileCopy, thumbnail bool) (string, error) {
	f, err := os.Open(copy.Path)
	if err != nil {
		return "", errors.New("image unavailable")
	}
	defer f.Close()
	cachePath := ""
	root, _ := s.workerFileSource()
	if thumbnail && copy.SHA256 != "" && root != "" {
		dir := filepath.Join(root, "thumbs")
		if localstate.EnsurePrivateDirectory(dir) == nil {
			cachePath = filepath.Join(dir, copy.SHA256+".thumb2")
		}
	}
	return messageimage.CachedFileDataURL(f, cachePath, thumbnail)
}

func (s *Service) retainMessageMedia(in api.Submission, files []api.InputFile) error {
	if in.ScreenInput || len(files) == 0 || s.messageMedia == nil {
		return s.messageMediaError
	}
	if err := s.messageMedia.Save(in.ID, in.Text, files); err != nil {
		return err
	}
	if len(in.AttachmentOffsets) != 0 {
		if media := s.messageMedia.Presentation(in.ID); media != nil {
			for _, image := range media.Images {
				if image.Unavailable {
					return errors.New("unavailable input image")
				}
			}
		}
	}
	text := in.Text
	for _, file := range files {
		text += "\n" + file.Name
	}
	return s.messageMedia.Mark(in.ID, strings.TrimSpace(text), "sending")
}

// Only sources admitted by the owning adapter reach the private media store.
func (s *Service) retainChatImages(item api.Item) api.Item {
	if item.ImageOutput != nil {
		item.Media = s.messageMedia.RetainResult(item.ID, item.ImageOutput)
		item.ImageOutput = nil
	}
	if len(item.Links) > 0 {
		item.Links = append([]api.ChatLink(nil), item.Links...)
		for i := range item.Links {
			link := &item.Links[i]
			if link.Source != nil {
				if retained := s.messageMedia.RetainResult(link.File.ID, link.Source); retained != nil {
					link.Image = &retained.Images[0]
				}
				link.Source = nil
			} else if link.Image != nil && link.Image.Unavailable && link.Image.ID != "" {
				if original := s.messageMedia.RetainedImage(link.Image.ID); original != nil {
					link.Image = original
				}
			}
		}
	}
	return item
}

// The native item's reply boundary also applies when the IM already held that
// reply before the image arrived, such as during recovery from an earlier build.
func positionChatResults(items []api.Item) []api.Item {
	var positions map[string][]api.Item
	for _, item := range items {
		if item.BeforeItem != "" && item.HasToolResult() {
			if positions == nil {
				positions = make(map[string][]api.Item)
			}
			positions[item.BeforeItem] = append(positions[item.BeforeItem], item)
		}
	}
	if len(positions) == 0 {
		return items
	}
	found := make(map[string]api.Item)
	for _, item := range items {
		id := api.ChatID(item.ChatOwner, item.ID)
		if item.Kind == "assistant" && len(positions[id]) > 0 {
			found[id] = item
		}
	}
	ordered := make([]api.Item, 0, len(items))
	for _, item := range items {
		if reply, ok := found[item.BeforeItem]; ok && item.TurnKey == reply.TurnKey && item.HasToolResult() {
			continue
		}
		for _, result := range positions[api.ChatID(item.ChatOwner, item.ID)] {
			if item.Kind == "assistant" && item.TurnKey == result.TurnKey {
				result.SeenAt = item.SeenAt
				ordered = append(ordered, result)
			}
		}
		ordered = append(ordered, item)
	}
	return ordered
}

// The same file handle remains available to the text channels, while the
// desktop renders its action at the original Markdown position.
func presentInlineChatLinks(item api.Item) api.Item {
	if item.ChatText == "" {
		return item
	}
	item.Text, item.ChatText = item.ChatText, ""
	inline := make(map[string]bool, len(item.Links))
	for _, link := range item.Links {
		inline[link.File.ID] = true
	}
	if len(item.Artifacts) > 0 {
		files := make([]api.Artifact, 0, len(item.Artifacts))
		for _, file := range item.Artifacts {
			if !inline[file.ID] {
				files = append(files, file)
			}
		}
		item.Artifacts = files
	}
	return item
}

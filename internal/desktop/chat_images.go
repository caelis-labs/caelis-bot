package desktop

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/messageimage"
)

func (s *Service) originalChatImage(id string) (string, []byte, error) {
	if strings.HasPrefix(id, localChatFilePrefix) {
		f, err := s.openLocalChatFile(id)
		if err != nil {
			return "", nil, err
		}
		defer f.Close()
		data, err := messageimage.OriginalFileBytes(f)
		return f.Name(), data, err
	}
	if s.originalMediaImage == nil {
		return "", nil, errors.New("image unavailable")
	}
	file, data, err := s.originalMediaImage(id)
	return file.Path, data, err
}

func (s *Service) CopyChatImage(id string) error {
	_, data, err := s.originalChatImage(id)
	if err != nil {
		return err
	}
	return s.copyImage(data)
}

func (s *Service) RevealChatImage(id string) error {
	path, _, err := s.originalChatImage(id)
	if err != nil || path == "" || s.revealMediaFile == nil {
		return errors.New("image file unavailable")
	}
	return s.revealMediaFile(path)
}

// A native-only quote may refer to an image that the desktop resolved at the
// original message's Markdown position. It must still match that citation.
func (s *Service) SubmitLocalImageQuote(ctx context.Context, input api.Submission) (api.Receipt, error) {
	if input.Quoted == nil || input.Quoted.LocalID == "" || !strings.HasPrefix(input.Quoted.ImageID, localChatFilePrefix) || s.submitLocalImageQuote == nil {
		return api.Receipt{ID: input.ID, Outcome: "rejected", Deferred: true}, nil
	}
	return s.submitLocalImageQuote(ctx, input, s.quotedLocalImage)
}

func (s *Service) quotedLocalImage(item api.Item, id string) (api.InputFile, error) {
	if item.ChatText != "" {
		item.Text = item.ChatText
	}
	projectLocalChatFiles(&item, make(map[string]localChatFile))
	if !slices.ContainsFunc(item.Links, func(link api.ChatLink) bool { return link.Image != nil && link.Image.ID == id }) {
		return api.InputFile{}, errLocalChatFile
	}
	path, _, err := s.originalChatImage(id)
	return api.InputFile{Name: filepath.Base(path), Path: path}, err
}

func (s *Service) RevealScreenImage(id string) error {
	if s.originalScreenImage == nil || s.revealMediaFile == nil {
		return errors.New("image file unavailable")
	}
	file, err := s.originalScreenImage(id)
	if err != nil {
		return err
	}
	return s.revealMediaFile(file.Path)
}

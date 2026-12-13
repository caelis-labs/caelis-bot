package desktop

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/messageimage"
)

func (s *Service) originalChatImage(id string) (api.InputFile, []byte, error) {
	if strings.HasPrefix(id, localChatFilePrefix) {
		f, _, err := s.openLocalChatFile(id)
		if err != nil {
			return api.InputFile{}, nil, err
		}
		defer f.Close()
		data, err := messageimage.OriginalFileBytes(f)
		return api.InputFile{Name: artifactDisplayName(f.Name()), Path: f.Name()}, data, err
	}
	if s.originalMediaImage == nil {
		return api.InputFile{}, nil, errors.New("image unavailable")
	}
	return s.originalMediaImage(id)
}

func (s *Service) CopyChatImage(id string) error {
	_, data, err := s.originalChatImage(id)
	if err != nil {
		return err
	}
	return s.copyImage(data)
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
	file, _, err := s.originalChatImage(id)
	return file, err
}

func (s *Service) screenImage(id string) (api.InputFile, []byte, error) {
	if s.originalScreenImage == nil {
		return api.InputFile{}, nil, errors.New("image file unavailable")
	}
	return s.originalScreenImage(id)
}

func (s *Service) revealImage(file api.InputFile, _ []byte, err error) error {
	if err != nil || file.Path == "" || s.revealMediaFile == nil {
		return errors.New("image file unavailable")
	}
	return s.revealMediaFile(file.Path)
}

func (s *Service) copyImagePath(file api.InputFile, _ []byte, err error) error {
	if err != nil || file.Path == "" {
		return errors.New("image file unavailable")
	}
	return s.CopyText(file.Path)
}

func (s *Service) saveImageAs(file api.InputFile, data []byte, err error) error {
	if err != nil || len(data) == 0 {
		return errors.New("image file unavailable")
	}
	return s.saveFileAs(file.Path, file.Name, bytes.NewReader(data))
}

func (s *Service) RevealChatImage(id string) error {
	return s.revealImage(s.originalChatImage(id))
}

func (s *Service) CopyChatImagePath(id string) error {
	return s.copyImagePath(s.originalChatImage(id))
}

func (s *Service) SaveChatImageAs(id string) error {
	return s.saveImageAs(s.originalChatImage(id))
}

func (s *Service) RevealScreenImage(id string) error {
	return s.revealImage(s.screenImage(id))
}

func (s *Service) CopyScreenImagePath(id string) error {
	return s.copyImagePath(s.screenImage(id))
}

func (s *Service) SaveScreenImageAs(id string) error {
	return s.saveImageAs(s.screenImage(id))
}

package desktop

import (
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const pastedTextName = "pasted-text.txt"

var pasteID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// StagePastedText keeps the original bytes in the ordinary owned draft
// selection. A retry of the same paste can recover a lost staging response.
func (s *Service) StagePastedText(request, text string) ([]DraftFile, error) {
	if !pasteID.MatchString(request) || len(text) == 0 || len(text) > maxDraftFile || !utf8.ValidString(text) {
		return nil, errors.New("pasted text unavailable")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.selectionError != nil || !s.started || s.stopped || s.selectionFile == "" {
		return nil, errors.New("attachment selection unavailable")
	}
	id := "paste-" + request
	for _, file := range s.files {
		if file.ID != id {
			continue
		}
		if !file.owned || file.Name != pastedTextName {
			return nil, errors.New("pasted text unavailable")
		}
		data, err := os.ReadFile(file.path)
		if err != nil || string(data) != text {
			return nil, errors.New("pasted text changed")
		}
		return s.draftFiles(), nil
	}
	if len(s.files) >= 8 {
		return nil, errors.New(s.text("native.maxFilesExceeded", nil))
	}
	path, err := writeOwnedDraftAt(s.imageDirectory(), "paste-*.txt", []byte(text))
	if err != nil {
		return nil, err
	}
	files := append(slices.Clone(s.files), draftFile{
		DraftFile: DraftFile{ID: id, Name: pastedTextName, Size: int64(len(text)), Type: "text/plain"},
		path:      path,
		owned:     true,
	})
	if err = s.persistSelection(files, s.nextFile); err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	s.files = files
	return s.draftFiles(), nil
}

func (s *Service) DraftTextPreview(id string) (ArtifactPreview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, file := range s.files {
		if file.ID == id && file.owned && strings.HasPrefix(id, "paste-") {
			return readArtifactText(file.path, artifactPreviewLimit, true)
		}
	}
	return ArtifactPreview{}, errors.New("pasted text unavailable")
}

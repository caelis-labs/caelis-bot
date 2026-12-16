package api

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// AttachmentText splits the native model text around the files. Host-added
// context goes before the first chunk and upload references after the last.
func (s Submission) AttachmentText(fileCount int) ([]string, error) {
	if len(s.AttachmentOffsets) == 0 {
		return nil, nil
	}
	invalid := errors.New("invalid attachment positions")
	if len(s.AttachmentOffsets) != fileCount {
		return nil, invalid
	}
	model := s.ModelInputText()
	// Offsets refer only to the visible body. Retention appends metadata
	// to the complete quoted input. Never search for body text inside a quote.
	prefix := s.quotePrefix()
	suffix, ok := strings.CutPrefix(model, prefix+s.Text)
	if !ok {
		return nil, invalid
	}
	var chunks []string
	start := 0
	for _, end := range s.AttachmentOffsets {
		if end < start || end > len(s.Text) || end < len(s.Text) && !utf8.RuneStart(s.Text[end]) {
			return nil, invalid
		}
		chunks = append(chunks, s.Text[start:end])
		start = end
	}
	chunks[0] = prefix + chunks[0]
	return append(chunks, s.Text[start:]+suffix), nil
}

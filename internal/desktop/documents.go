package desktop

import (
	"encoding/base64"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

const documentLimit = 16 << 20

func documentKind(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html", ".htm":
		return "html"
	case ".md", ".markdown":
		return "markdown"
	case ".csv", ".tsv", ".docx", ".xlsx", ".pptx", ".pdf":
		return strings.ToLower(filepath.Ext(path)[1:])
	case ".jpg", ".jpeg", ".webp", ".png", ".gif":
		return "image"
	}
	if textArtifact(path) {
		return "text"
	}
	return ""
}

// Only native document actions accept desktop-local and Worker read handles.
func (s *Service) documentSelection(id string) (api.TaskFileCopy, error) {
	if !strings.HasPrefix(id, localChatFilePrefix) {
		return s.artifactPreviewCopy(id)
	}
	path, err := s.localChatFilePath(id)
	if strings.EqualFold(filepath.Ext(path), ".a2ui") {
		return api.TaskFileCopy{}, errLocalChatFile
	}
	return api.TaskFileCopy{Path: path, Name: filepath.Base(path)}, err
}

// OpenHTMLDocument is an explicit desktop action. Reading a preview or an
// attachment excerpt must never launch an application.
func (s *Service) OpenHTMLDocument(id string) error {
	file, err := s.documentSelection(id)
	if err != nil || documentKind(file.Path) != "html" || !safeDocumentFile(file.Path) {
		return errLocalChatFile
	}
	if s.openHTMLFile == nil || s.openHTMLFile(file.Path) != nil {
		return errLocalChatFile
	}
	return nil
}

func (s *Service) PreviewLocalDocument(id string) (ArtifactPreview, error) {
	f, pin, err := s.openLocalChatFile(id)
	if err != nil {
		return ArtifactPreview{}, err
	}
	defer f.Close()
	if pin != nil || documentKind(f.Name()) == "" || strings.EqualFold(filepath.Ext(f.Name()), ".a2ui") {
		return ArtifactPreview{}, errLocalChatFile
	}
	return readArtifactFile(f, artifactPreviewLimit, true)
}

func (s *Service) CopyLocalDocumentContent(id string) error {
	f, pin, err := s.openLocalChatFile(id)
	if err != nil {
		return err
	}
	defer f.Close()
	if pin != nil || !textArtifact(f.Name()) || strings.EqualFold(filepath.Ext(f.Name()), ".a2ui") {
		return errLocalChatFile
	}
	content, err := readArtifactFile(f, artifactCopyLimit, false)
	if err != nil {
		return err
	}
	return s.CopyText(content.Text)
}

func previewMedia(f *os.File, kind string, size int64) (ArtifactPreview, error) {
	if size > documentLimit {
		return ArtifactPreview{Kind: kind, Size: size, Truncated: true}, nil
	}
	data, err := io.ReadAll(io.LimitReader(f, documentLimit+1))
	if err != nil || int64(len(data)) != size {
		return ArtifactPreview{}, errLocalChatFile
	}
	mime := http.DetectContentType(data)
	if kind == "image" && mime != "image/webp" {
		config, _, err := image.DecodeConfig(io.NewSectionReader(f, 0, size))
		if err != nil || config.Width < 1 || config.Height < 1 || config.Width > 32768 || config.Height > 32768 ||
			int64(config.Width)*int64(config.Height) > 40_000_000 || !strings.HasPrefix(mime, "image/") {
			return ArtifactPreview{}, errLocalChatFile
		}
	} else if kind == "pdf" && mime != "application/pdf" {
		return ArtifactPreview{}, errLocalChatFile
	}
	return ArtifactPreview{Kind: kind, Size: size, Data: "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)}, nil
}

// Both native launch paths check the resolved file, not its display label.
// The renderer can only request an already owned ID. Do not hand scripts,
// shortcuts, applications or executable content to the default handler.
func ordinaryDocument(path string) bool {
	return ordinaryName(path) && safeDocumentFile(path)
}

func safeDocumentFile(path string) bool {
	if !filepath.IsAbs(path) || strings.ContainsAny(strings.TrimPrefix(path, filepath.VolumeName(path)), ":\r\n\x00") {
		return false
	}
	f, err := openLocalRegularFile(path)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 != 0 {
		return false
	}
	var header [8]byte
	n, err := f.Read(header[:])
	if err != nil && err != io.EOF {
		return false
	}
	for _, signature := range []string{"#!", "MZ", "\x7fELF", "\xfe\xed\xfa", "\xcf\xfa\xed\xfe", "\xce\xfa\xed\xfe", "\xca\xfe\xba\xbe", "\xca\xfe\xba\xbf"} {
		if strings.HasPrefix(string(header[:n]), signature) {
			return false
		}
	}
	return true
}

func ordinaryName(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown", ".txt", ".log", ".json", ".csv", ".tsv", ".yaml", ".yml", ".toml", ".pdf",
		".rtf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".odt", ".ods", ".odp", ".pages", ".numbers", ".key", ".epub",
		".png", ".gif", ".jpg", ".jpeg", ".webp", ".heic", ".bmp", ".tiff", ".tif", ".mp4", ".mov", ".m4v", ".wav", ".mp3", ".m4a", ".ogg", ".flac":
		return true
	default:
		return false
	}
}

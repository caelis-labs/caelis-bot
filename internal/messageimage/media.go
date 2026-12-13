// Package messageimage retains chat images independently of native model input
// and screen capture. The renderer reads opaque IDs from saved records.
package messageimage

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

const maxImage = 20 << 20
const maxImages = 8

type Store struct {
	root string
	mu   sync.Mutex
}
type record struct {
	Version      int              `json:"version"`
	Created      time.Time        `json:"created"`
	Request      string           `json:"request,omitempty"`
	Text         string           `json:"text,omitempty"`
	Caption      string           `json:"caption,omitempty"`
	Status       string           `json:"status,omitempty"`
	Images       []api.MediaImage `json:"images"`
	MIMEs        []string         `json:"mimes"`
	InputIndices []int            `json:"inputIndices,omitempty"`
}

var imageID = regexp.MustCompile(`^((?:result-)?[a-f0-9]{64})-([0-7])$`)

func key(request string) string {
	hash := sha256.Sum256([]byte(request))
	return hex.EncodeToString(hash[:])
}
func Open(root string) (*Store, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("image presentation storage unavailable")
	}
	return &Store{root: root}, nil
}
func candidate(name, mime string) bool {
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}
	return false
}
func supported(data []byte, mime string) (int, int, bool) {
	if len(data) == 0 || len(data) > maxImage {
		return 0, 0, false
	}
	if mime == "image/webp" {
		// The WebKit renderer decodes WebP; the RIFF signature is checked here.
		return 0, 0, len(data) >= 16 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP"
	}
	if mime != "image/png" && mime != "image/jpeg" && mime != "image/gif" {
		return 0, 0, false
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 16384 || cfg.Height > 16384 || int64(cfg.Width)*int64(cfg.Height) > 64e6 {
		return 0, 0, false
	}
	return cfg.Width, cfg.Height, true
}

const maxThumbnailBytes = 1 << 20

func thumbnail(data []byte, mime string, width, height int) ([]byte, string, error) {
	return EncodeThumbnail(data, mime, width, height, MaxThumbnailWidth, MaxThumbnailHeight)
}
func (s *Store) read(name string, limit int64) ([]byte, error) {
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("image unavailable")
	}
	return io.ReadAll(io.LimitReader(f, limit+1))
}
func (s *Store) record(k string) (record, error) {
	data, err := s.read(k+"/media.json", 256<<10)
	if err != nil {
		return record{}, err
	}
	var r record
	if json.Unmarshal(data, &r) != nil || r.Version != 1 || len(r.Images) == 0 || len(r.Images) > maxImages || len(r.MIMEs) != len(r.Images) {
		return record{}, errors.New("invalid image presentation record")
	}
	if len(r.Text) > 128<<10 || len(r.Caption) > 128<<10 || r.Request != "" && key(r.Request) != k || r.Status != "" && r.Status != "sending" && r.Status != "accepted" && r.Status != "rejected" && r.Status != "unknown" {
		return record{}, errors.New("invalid image presentation record")
	}
	if len(r.InputIndices) != 0 && len(r.InputIndices) != len(r.Images) {
		return record{}, errors.New("invalid image presentation record")
	}
	for i, img := range r.Images {
		if img.ID != k+"-"+string(rune('0'+i)) || len(img.Name) > 512 || !candidate(img.Name, r.MIMEs[i]) {
			return record{}, errors.New("invalid image presentation record")
		}
	}
	return r, nil
}

// Save is completed before native dispatch. Repeated reads of an existing
// request return its original display record and never rewrite or resend it.
func (s *Store) Save(request, caption string, files []api.InputFile) error {
	if s == nil || request == "" || len(request) > 256 || len(caption) > 128<<10 {
		return errors.New("image presentation storage unavailable")
	}
	return s.save(key(request), caption, files, os.Open)
}

// ResultImageID identifies the single image stored for an adapter result.
func ResultImageID(id string) string {
	return "result-" + key(id) + "-0"
}

// RetainedImage reads only the saved presentation, without importing a file.
func (s *Store) RetainedImage(id string) *api.MediaImage {
	if s == nil || id == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, _, index, err := s.lookup(id)
	if err != nil {
		return nil
	}
	return &r.Images[index]
}

// RetainResult reuses the same bounded image storage and thumbnail pipeline.
// The result namespace is independent of user-supplied request IDs.
func (s *Store) RetainResult(id string, source *api.ChatImageSource) *api.MediaPresentation {
	if s == nil || id == "" || source == nil || source.Open == nil {
		return nil
	}
	k := "result-" + key(id)
	if err := s.save(k, "", []api.InputFile{{Name: source.Name}}, func(string) (*os.File, error) {
		return source.Open()
	}); err == nil {
		if retained := s.presentation(k); retained != nil {
			return retained
		}
	}
	// Keep the original item visible even if its file disappeared before Bot
	// could copy it. The unavailable handle has no readable media record.
	return &api.MediaPresentation{Images: []api.MediaImage{{
		ID: ResultImageID(id), Name: source.Name, Unavailable: true,
	}}}
}

func (s *Store) save(k, caption string, files []api.InputFile, open func(string) (*os.File, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.record(k); err == nil {
		return nil
	}
	dir, err := os.MkdirTemp(s.root, ".pending-")
	if err != nil {
		return errors.New("image presentation storage unavailable")
	}
	defer os.RemoveAll(dir)
	r := record{Version: 1, Created: time.Now(), Caption: caption}
	for index, file := range files {
		if len(r.Images) == maxImages {
			break
		}
		f, err := open(file.Path)
		if err != nil {
			return errors.New("image attachment unavailable")
		}
		info, statErr := f.Stat()
		if statErr != nil || !info.Mode().IsRegular() {
			f.Close()
			return errors.New("image attachment unavailable")
		}
		prefix := make([]byte, 512)
		n, _ := f.Read(prefix)
		mime := http.DetectContentType(prefix[:n])
		if !candidate(file.Name, mime) {
			f.Close()
			continue
		}
		if _, err = f.Seek(0, io.SeekStart); err != nil {
			f.Close()
			return errors.New("image attachment unavailable")
		}
		img := api.MediaImage{ID: k + "-" + string(rune('0'+len(r.Images))), Name: filepath.Base(file.Name)}
		if len(img.Name) > 512 {
			img.Name = img.Name[:512]
		}
		data, readErr := io.ReadAll(io.LimitReader(f, maxImage+1))
		f.Close()
		if readErr != nil {
			return errors.New("image attachment unavailable")
		}
		var valid bool
		img.Width, img.Height, valid = supported(data, mime)
		img.Unavailable = !valid
		if valid {
			if mime != "image/webp" {
				preview, _, err := thumbnail(data, mime, img.Width, img.Height)
				if err != nil {
					img.Unavailable = true
				} else if err := os.WriteFile(filepath.Join(dir, string(rune('0'+len(r.Images)))+".thumb2"), preview, 0600); err != nil {
					return errors.New("image presentation storage unavailable")
				}
			}
		}
		if valid && !img.Unavailable {
			if err := os.WriteFile(filepath.Join(dir, string(rune('0'+len(r.Images)))), data, 0600); err != nil {
				return errors.New("image presentation storage unavailable")
			}
		}
		r.Images = append(r.Images, img)
		r.MIMEs = append(r.MIMEs, mime)
		r.InputIndices = append(r.InputIndices, index)
	}
	if len(r.Images) == 0 {
		return nil
	}
	if err := localstate.Write(filepath.Join(dir, "media.json"), r); err != nil {
		return errors.New("image presentation storage unavailable")
	}
	if err := os.Rename(dir, filepath.Join(s.root, k)); err != nil {
		return errors.New("image presentation storage unavailable")
	}
	return nil
}

// Mark records only display state. A sending marker restored after a crash is
// uncertain; neither this file nor its bytes authorize a new submission.
func (s *Store) Mark(request, text, status string) error {
	if s == nil || request == "" || len(text) > 128<<10 || status != "sending" && status != "accepted" && status != "rejected" && status != "unknown" {
		return errors.New("image presentation unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := key(request)
	r, err := s.record(k)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} // No image in this message.
	if err != nil {
		return err
	}
	if r.Status != "" && status == "sending" {
		return nil
	}
	r.Request, r.Text, r.Status = request, text, status
	return localstate.Write(filepath.Join(s.root, k, "media.json"), r)
}
func (s *Store) Resolve(request string) {
	if s == nil || request == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := key(request)
	r, err := s.record(k)
	if err != nil || r.Request != "" && r.Request != request {
		return
	}
	r.Request, r.Text, r.Status = "", "", ""
	_ = localstate.Write(filepath.Join(s.root, k, "media.json"), r)
}

// ReceiptStatus is evidence from the original native submission that the
// presentation store durably observed. It never creates or replays an input.
func (s *Store) ReceiptStatus(request string) string {
	if s == nil || request == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.record(key(request))
	if err != nil || r.Request != request {
		return ""
	}
	if r.Status == "accepted" || r.Status == "rejected" {
		return r.Status
	}
	return ""
}
func (s *Store) Pending() []api.Item {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dirs, err := os.ReadDir(s.root)
	if err != nil {
		return nil
	}
	type entry struct {
		created time.Time
		item    api.Item
	}
	var rows []entry
	for _, dir := range dirs {
		if !dir.IsDir() || len(dir.Name()) != 64 {
			continue
		}
		r, err := s.record(dir.Name())
		// Only uncertain input needs a restored presentation. Accepted and
		// rejected are terminal receipts, not new conversation input after a
		// Runtime reconnect or Bot upgrade.
		if err != nil || r.Request == "" || r.Status != "sending" && r.Status != "unknown" {
			continue
		}
		status := r.Status
		if status == "sending" {
			status = "unknown"
		}
		rows = append(rows, entry{r.Created, api.Item{ID: "outgoing:" + r.Request, RequestID: r.Request, Kind: "user", Text: r.Text, Status: status, Media: &api.MediaPresentation{Images: r.Images, Caption: r.Caption, InputIndices: r.InputIndices}}})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].created.Before(rows[j].created) })
	out := make([]api.Item, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.item)
	}
	return out
}
func (s *Store) Images(request string) []api.MediaImage {
	presentation := s.Presentation(request)
	if presentation == nil {
		return nil
	}
	return presentation.Images
}
func (s *Store) Presentation(request string) *api.MediaPresentation {
	if s == nil || request == "" {
		return nil
	}
	return s.presentation(key(request))
}
func (s *Store) presentation(k string) *api.MediaPresentation {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.record(k)
	if err != nil {
		return nil
	}
	return &api.MediaPresentation{Images: r.Images, Caption: r.Caption, InputIndices: r.InputIndices}
}

// Original resolves only a registered image and validates the full-size bytes.
func (s *Store) Original(id string) (api.InputFile, []byte, string, error) {
	if s == nil {
		return api.InputFile{}, nil, "", errors.New("image unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, k, index, err := s.lookup(id)
	if err != nil {
		return api.InputFile{}, nil, "", err
	}
	idx := string(rune('0' + index))
	data, err := s.read(k+"/"+idx, maxImage)
	mime := r.MIMEs[index]
	if _, _, ok := supported(data, mime); err != nil || !ok {
		return api.InputFile{}, nil, "", errors.New("image unavailable")
	}
	return api.InputFile{Name: r.Images[index].Name, Path: filepath.Join(s.root, k, idx)}, data, mime, nil
}

func (s *Store) lookup(id string) (record, string, int, error) {
	match := imageID.FindStringSubmatch(id)
	if match == nil {
		return record{}, "", 0, errors.New("image unavailable")
	}
	r, err := s.record(match[1])
	index := int(match[2][0] - '0')
	if err != nil || index >= len(r.Images) || r.Images[index].Unavailable {
		return record{}, "", 0, errors.New("image unavailable")
	}
	return r, match[1], index, nil
}

func (s *Store) DataURL(id string, thumbnail bool) (string, error) {
	if thumbnail && s != nil {
		s.mu.Lock()
		r, k, index, err := s.lookup(id)
		if err != nil {
			s.mu.Unlock()
			return "", err
		}
		mime := r.MIMEs[index]
		if mime != "image/webp" {
			data, thumbMIME, err := s.thumbnailBytes(k, string(rune('0'+index)), mime)
			s.mu.Unlock()
			if err != nil {
				return "", err
			}
			return "data:" + thumbMIME + ";base64," + base64.StdEncoding.EncodeToString(data), nil
		}
		s.mu.Unlock()
	}
	_, data, mime, err := s.Original(id)
	if err != nil {
		return "", err
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

func (s *Store) thumbnailBytes(k, idx, originalMIME string) ([]byte, string, error) {
	base := k + "/" + idx
	if data, err := s.read(base+".thumb2", maxThumbnailBytes); err == nil && int64(len(data)) <= maxThumbnailBytes {
		mime := http.DetectContentType(data)
		if _, _, ok := supported(data, mime); ok {
			return data, mime, nil
		}
	}
	// Lazily upgrade legacy low-res .thumb entries from their stored original
	// without exposing full-size originals to the renderer.
	if original, err := s.read(base, maxImage); err == nil && int64(len(original)) <= maxImage {
		w, h, ok := supported(original, originalMIME)
		if ok {
			if preview, mime, err := thumbnail(original, originalMIME, w, h); err == nil && int64(len(preview)) <= maxThumbnailBytes {
				_ = writeAtomic(filepath.Join(s.root, k, idx+".thumb2"), preview)
				return preview, mime, nil
			}
		}
	}
	data, err := s.read(base+".thumb", maxThumbnailBytes)
	if err != nil || int64(len(data)) > maxThumbnailBytes {
		return nil, "", errors.New("image unavailable")
	}
	mime := http.DetectContentType(data)
	if _, _, ok := supported(data, mime); !ok {
		return nil, "", errors.New("image unavailable")
	}
	return data, mime, nil
}

func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".thumb-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// FileDataURL displays a checked open file without retaining another copy.
// Its caller owns the file and authorization for the original path.
func FileDataURL(file *os.File, preview bool) (string, error) {
	data, err := readImageFile(file)
	if err != nil {
		return "", err
	}
	return BytesDataURL(data, preview)
}

// OriginalFileBytes validates the full-size bytes of an already authorized file.
func OriginalFileBytes(file *os.File) ([]byte, error) {
	data, err := readImageFile(file)
	if _, _, ok := supported(data, detectImageMIME(data)); err != nil || !ok {
		return nil, errors.New("image unavailable")
	}
	return data, nil
}

func readImageFile(file *os.File) ([]byte, error) {
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxImage {
		return nil, errors.New("image unavailable")
	}
	return io.ReadAll(io.LimitReader(file, maxImage+1))
}

// BytesDataURL validates image bytes and encodes either a crisp Retina
// thumbnail (preview=true) or the original bytes (preview=false).
func BytesDataURL(data []byte, preview bool) (string, error) {
	mime := detectImageMIME(data)
	width, height, ok := supported(data, mime)
	if !ok {
		return "", errors.New("image unavailable")
	}
	if preview && mime != "image/webp" {
		var err error
		data, mime, err = thumbnail(data, mime, width, height)
		if err != nil {
			return "", errors.New("image unavailable")
		}
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

// CachedFileDataURL serves an already-authorized regular file, caching its
// bounded thumbnail at cachePath (when non-empty and preview=true) so repeated
// refreshes and reopens avoid re-decoding large originals.
func CachedFileDataURL(file *os.File, cachePath string, preview bool) (string, error) {
	if preview && cachePath != "" {
		if info, err := os.Lstat(cachePath); err == nil && info.Mode().IsRegular() && info.Size() <= maxThumbnailBytes {
			if cached, err := os.ReadFile(cachePath); err == nil && int64(len(cached)) <= maxThumbnailBytes {
				mime := detectImageMIME(cached)
				if _, _, ok := supported(cached, mime); ok {
					return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(cached), nil
				}
			}
		}
	}
	data, err := readImageFile(file)
	if err != nil {
		return "", errors.New("image unavailable")
	}
	mime := detectImageMIME(data)
	width, height, ok := supported(data, mime)
	if !ok {
		return "", errors.New("image unavailable")
	}
	if preview && mime != "image/webp" {
		data, mime, err = thumbnail(data, mime, width, height)
		if err != nil {
			return "", errors.New("image unavailable")
		}
		if cachePath != "" && int64(len(data)) <= maxThumbnailBytes {
			_ = writeAtomic(cachePath, data)
		}
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

func detectImageMIME(data []byte) string {
	if len(data) >= 16 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp"
	}
	return http.DetectContentType(data)
}

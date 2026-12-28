package contentpack

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/resources"
)

// Only the embedded manifest can opt models into the shared storage format.
// Imported packs and ordinary GLBs continue through their existing handlers.
func wardrobeHashes() map[string]string {
	var pack struct {
		Characters []struct {
			ID       string
			Variants []struct {
				Model        string
				Capabilities []string
			}
		}
		Files []File
	}
	if err := json.Unmarshal([]byte(resources.CharacterPack), &pack); err != nil {
		panic(err)
	}
	hashes := map[string]string{}
	for _, c := range pack.Characters {
		if c.ID != "caelis" {
			continue
		}
		for _, v := range c.Variants {
			if !slices.Contains(v.Capabilities, "body-v1") {
				continue
			}
			for _, f := range pack.Files {
				if f.Path == v.Model {
					hashes[strings.TrimPrefix(v.Model, "frontend/public")] = f.SHA256
				}
			}
		}
	}
	if len(hashes) < 2 {
		return nil
	}
	return hashes
}

type sharedBody struct {
	data io.ReaderAt
	hash [sha256.Size]byte
}

// WardrobeHandler restores the original GLB before the renderer sees it.
// Bound live responses, including slow readers. Only the shared digest
// survives requests. A bad costume must not affect another model or selection.
func WardrobeHandler(assets fs.FS, next http.Handler) http.Handler {
	hashes := wardrobeHashes()
	slots := make(chan struct{}, 2)
	const basePath = "models/caelis.base"
	// embed.FS.ReadFile would keep a second copy of the entire base on the
	// heap. Hash the immutable file once and read spans into each response.
	commonHash := sync.OnceValues(func() ([sha256.Size]byte, error) {
		var digest [sha256.Size]byte
		f, err := assets.Open(basePath)
		if err != nil {
			return digest, err
		}
		defer f.Close()
		h := sha256.New()
		_, err = io.Copy(h, f)
		h.Sum(digest[:0])
		return digest, err
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expected, ok := hashes[r.URL.Path]
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-r.Context().Done():
			return
		}
		if r.Context().Err() != nil {
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		delta, err := assets.Open(name + ".delta")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer delta.Close()
		base, err := assets.Open(basePath)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer base.Close()
		data, ok := base.(io.ReaderAt)
		records, readable := delta.(io.ReaderAt)
		hash, err := commonHash()
		if !ok || !readable || err != nil {
			http.NotFound(w, r)
			return
		}
		body := sharedBody{data, hash}
		glb := body.restore(records, expected)
		if glb == nil {
			http.NotFound(w, r)
			return
		}
		if r.Context().Err() != nil {
			return
		}
		w.Header().Set("Content-Type", "model/gltf-binary")
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, name, time.Time{}, glb)
	})
}

// A request owns only an index into the two immutable embedded files.
// SectionReader handles seeking for HTTP ranges, including across spans.
type modelSpan struct {
	source             io.ReaderAt
	start, end, offset int64
}
type modelSpans []modelSpan

func (spans modelSpans) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fs.ErrInvalid
	}
	written := 0
	for i := sort.Search(len(spans), func(i int) bool { return spans[i].end > off }); written < len(p); i++ {
		if i == len(spans) {
			return written, io.EOF
		}
		span := spans[i]
		count := min(len(p)-written, int(span.end-off))
		n, err := span.source.ReadAt(p[written:written+count], span.offset+off-span.start)
		written += n
		if err != nil {
			return written, err
		}
		off += int64(n)
	}
	return written, nil
}

// CW01 is emitted by frontend/wardrobe.ts. Verify the entire reconstructed
// file against the original pack, even for HEAD and Range requests.
func (body sharedBody) restore(delta io.ReaderAt, expected string) *io.SectionReader {
	var header [8 + sha256.Size]byte
	if _, err := delta.ReadAt(header[:], 0); err != nil || string(header[:4]) != "CW01" || !bytes.Equal(header[8:], body.hash[:]) {
		return nil
	}
	size := int64(binary.LittleEndian.Uint32(header[4:]))
	if size == 0 || size > MaxFile {
		return nil
	}
	var spans modelSpans
	pos := int64(len(header))
	var record [8]byte
	for start := int64(0); start < size; {
		if _, err := delta.ReadAt(record[:], pos); err != nil {
			return nil
		}
		pos += 8
		offset, n := binary.LittleEndian.Uint32(record[:]), int64(binary.LittleEndian.Uint32(record[4:]))
		if n == 0 || n > size-start {
			return nil
		}
		span := modelSpan{body.data, start, start + n, int64(offset)}
		if offset == 0xffffffff {
			span.source, span.offset = delta, pos
			pos += n
		}
		spans = append(spans, span)
		start += n
	}
	if n, err := delta.ReadAt(record[:1], pos); n != 0 || err != io.EOF {
		return nil
	}
	h := sha256.New()
	if n, err := io.Copy(h, io.NewSectionReader(spans, 0, size)); err != nil || n != size || hex.EncodeToString(h.Sum(nil)) != expected {
		return nil
	}
	return io.NewSectionReader(spans, 0, size)
}

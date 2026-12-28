package contentpack

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"slices"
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
	data []byte
	hash [sha256.Size]byte
}

// WardrobeHandler restores the original GLB before the renderer sees it.
// Bound live responses, including slow readers. Only immutable common bytes
// survive requests. A bad costume must not affect another model or selection.
func WardrobeHandler(assets fs.FS, next http.Handler) http.Handler {
	hashes := wardrobeHashes()
	slots := make(chan struct{}, 2)
	common := sync.OnceValues(func() (sharedBody, error) {
		data, err := fs.ReadFile(assets, "models/caelis.base")
		return sharedBody{data, sha256.Sum256(data)}, err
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
		body, err := common()
		if err != nil {
			http.NotFound(w, r)
			return
		}
		glb := body.restore(delta, expected)
		if glb == nil {
			http.NotFound(w, r)
			return
		}
		if r.Context().Err() != nil {
			return
		}
		w.Header().Set("Content-Type", "model/gltf-binary")
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(glb))
	})
}

// CW01 is emitted by frontend/wardrobe.ts. Verify the entire reconstructed
// file against the original pack, even for HEAD and Range requests.
func (body sharedBody) restore(delta io.Reader, expected string) []byte {
	var header [8 + sha256.Size]byte
	if _, err := io.ReadFull(delta, header[:]); err != nil || string(header[:4]) != "CW01" || !bytes.Equal(header[8:], body.hash[:]) {
		return nil
	}
	size := binary.LittleEndian.Uint32(header[4:])
	if size == 0 || size > MaxFile {
		return nil
	}
	// Read literals directly into the response buffer. The delta itself stays
	// in the embedded filesystem even during overlapping requests.
	out := make([]byte, size)
	var record [8]byte
	for remaining := out; len(remaining) > 0; {
		if _, err := io.ReadFull(delta, record[:]); err != nil {
			return nil
		}
		offset, n := binary.LittleEndian.Uint32(record[:]), binary.LittleEndian.Uint32(record[4:])
		if n == 0 || n > uint32(len(remaining)) {
			return nil
		}
		if offset == 0xffffffff {
			if _, err := io.ReadFull(delta, remaining[:n]); err != nil {
				return nil
			}
		} else {
			if uint64(offset)+uint64(n) > uint64(len(body.data)) {
				return nil
			}
			copy(remaining[:n], body.data[offset:])
		}
		remaining = remaining[n:]
	}
	if _, err := io.ReadFull(delta, record[:1]); err != io.EOF || Hash(out) != expected {
		return nil
	}
	return out
}

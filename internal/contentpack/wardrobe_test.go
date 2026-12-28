package contentpack

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

func TestWardrobeRejectsDamagedRecords(t *testing.T) {
	common := []byte("BODY")
	b := sharedBody{bytes.NewReader(common), sha256.Sum256(common)}
	delta := append([]byte("CW01\x08\x00\x00\x00"), b.hash[:]...)
	for _, word := range []uint32{0, 4, 0xffffffff, 4} {
		delta = binary.LittleEndian.AppendUint32(delta, word)
	}
	delta = append(delta, "COAT"...)
	want := Hash([]byte("BODYCOAT"))
	model := b.restore(bytes.NewReader(delta), want)
	if model == nil {
		t.Fatal("invalid model")
	}
	part := make([]byte, 4)
	if _, err := model.ReadAt(part, 2); err != nil || string(part) != "DYCO" {
		t.Fatal("cross-span range", err)
	}
	result, err := io.ReadAll(model)
	if err != nil || !bytes.Equal(result, []byte("BODYCOAT")) {
		t.Fatal("round trip")
	}
	if b.restore(bytes.NewReader(append(bytes.Clone(delta), 0)), want) != nil {
		t.Fatal("trailing data")
	}
	for i := range delta {
		if b.restore(bytes.NewReader(delta[:i]), want) != nil {
			t.Fatalf("truncation %d", i)
		}
		damaged := bytes.Clone(delta)
		damaged[i] ^= 0x80
		if b.restore(bytes.NewReader(damaged), want) != nil {
			t.Fatalf("corruption %d", i)
		}
	}
	if b.restore(bytes.NewReader(delta), Hash([]byte("BODYHATS"))) != nil {
		t.Fatal("wrong manifest hash")
	}
}

func builtWardrobe(t *testing.T) fs.FS {
	t.Helper()
	assets := os.DirFS("../../frontend/dist")
	if _, err := fs.Stat(assets, "index.html"); os.IsNotExist(err) {
		t.Skip("requires npm run build")
	}
	return assets
}

func TestBuiltWardrobe(t *testing.T) {
	assets := builtWardrobe(t)
	handler := WardrobeHandler(assets, http.NotFoundHandler())
	hashes := wardrobeHashes()
	if len(hashes) != 4 {
		t.Fatalf("expected four outfits, got %d", len(hashes))
	}
	base, err := fs.Stat(assets, "models/caelis.base")
	if err != nil {
		t.Fatal(err)
	}
	stored := base.Size()
	var complete int64
	for path, expected := range hashes {
		name := strings.TrimPrefix(path, "/")
		delta, err := fs.Stat(assets, name+".delta")
		if err != nil {
			t.Fatal(err)
		}
		original, err := fs.Stat(os.DirFS("../../frontend/public"), name)
		if err != nil {
			t.Fatal(err)
		}
		stored += delta.Size()
		complete += original.Size()
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			if _, err := fs.Stat(assets, name); !os.IsNotExist(err) {
				t.Fatal("unexpected complete GLB", err)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || Hash(w.Body.Bytes()) != expected {
				t.Fatal("incorrect model", w.Code)
			}
			req := httptest.NewRequest("GET", path, nil)
			req.Header.Set("Range", "bytes=0-3")
			part := httptest.NewRecorder()
			handler.ServeHTTP(part, req)
			if part.Code != 206 || part.Body.String() != "glTF" {
				t.Fatal("range", part.Code)
			}
		})
	}
	if stored >= complete {
		t.Fatalf("shared storage %d >= originals %d", stored, complete)
	}
}

func TestWardrobeFailureIsolation(t *testing.T) {
	assets := builtWardrobe(t)
	const path = "/models/caelis-sakura-tea-v1.glb"
	const delta = "models/caelis-sakura-tea-v1.glb.delta"
	files := fstest.MapFS{}
	for _, name := range []string{"models/caelis.base", delta} {
		data, err := fs.ReadFile(assets, name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = &fstest.MapFile{Data: data}
	}
	handler := WardrobeHandler(files, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	check := func(url string, status int) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", url, nil))
		if w.Code != status {
			t.Fatalf("%s: %d", url, w.Code)
		}
	}
	check(path, 200)
	files[delta].Data[0] ^= 1
	check(path, 404)
	check("/models/stick.glb", 204)
	check("/content/digest/custom.glb", 204)
	files[delta].Data[0] ^= 1
	check(path, 200)
	files["models/caelis.base"].Data[0] ^= 1
	// Even after the digest has been initialized, the handler reads from
	// the backing file and checks the reconstructed GLB before serving it.
	check(path, 404)
	handler = WardrobeHandler(files, http.NotFoundHandler())
	check(path, 404)
	delete(files, "models/caelis.base")
	handler = WardrobeHandler(files, http.NotFoundHandler())
	check(path, 404)
}

type heldModel struct {
	*httptest.ResponseRecorder
	started chan<- struct{}
	release <-chan struct{}
}

func (w heldModel) Write(p []byte) (int, error) {
	if w.Body.Len() == 0 {
		w.started <- struct{}{}
		<-w.release
	}
	return w.ResponseRecorder.Write(p)
}

func TestWardrobeCanceledWaiterReleasesCapacity(t *testing.T) {
	assets := builtWardrobe(t)
	handler := WardrobeHandler(assets, http.NotFoundHandler())
	const path = "/models/caelis-garden-outfit-v3.glb"
	started, release := make(chan struct{}, 2), make(chan struct{})
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			w := heldModel{httptest.NewRecorder(), started, release}
			handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			if w.Code != 200 {
				t.Errorf("model response %d", w.Code)
			}
		})
	}
	for range 2 {
		select {
		case <-started:
		case <-time.After(10 * time.Second):
			close(release)
			t.Fatal("two simultaneous responses did not start")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	w := httptest.NewRecorder()
	go func() { defer close(done); handler.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", path, nil)) }()
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		close(release)
		t.Fatal("canceled request blocked")
	}
	close(release)
	wg.Wait()
	if w.Body.Len() != 0 {
		t.Fatal("canceled waiter wrote response")
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("HEAD", path, nil))
	if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Length") == "" {
		t.Fatal("HEAD after release", w.Code)
	}
}

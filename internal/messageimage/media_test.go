package messageimage

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

func TestRetainedWebPUsesOpaqueReadAfterSourceRemoval(t *testing.T) {
	original, err := os.ReadFile("../../frontend/public/portraits/caelis-sage-v2/focus.webp")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "sticker.webp")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(t.TempDir(), "MessageMedia"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save("telegram:123:7", "Sticker caption", []api.InputFile{{Name: "sticker.webp", Path: path}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Mark("telegram:123:7", "caption", "accepted"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	images := s.Images("telegram:123:7")
	if len(images) != 1 || images[0].Unavailable {
		t.Fatal(images)
	}
	url, err := s.DataURL(images[0].ID, false)
	if err != nil || !strings.HasPrefix(url, "data:image/webp;base64,") {
		t.Fatal(err)
	}
	if thumb, err := s.DataURL(images[0].ID, true); err != nil || !strings.HasPrefix(thumb, "data:image/webp;base64,") {
		t.Fatal(err)
	}
	if _, err := s.DataURL(path, false); err == nil {
		t.Fatal("arbitrary renderer path read")
	}
}

func decodeDataURL(t *testing.T, dataURL string) (image.Image, string, []byte) {
	t.Helper()
	prefix, encoded, ok := strings.Cut(dataURL, ";base64,")
	if !ok || !strings.HasPrefix(prefix, "data:") {
		t.Fatalf("unexpected data URL prefix: %q", prefix)
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return img, strings.TrimPrefix(prefix, "data:"), raw
}

func TestThumbnailPreservesRetinaResolutionAspectAndThinLines(t *testing.T) {
	// 1920x1200 synthetic UI canvas with 1px horizontal dark lines every 5 rows
	// on a white background. Nearest-neighbor downscaling drops lines; area
	// averaging preserves visible contrast on every band.
	src := image.NewNRGBA(image.Rect(0, 0, 1920, 1200))
	for y := 0; y < 1200; y++ {
		dark := y%5 == 2
		for x := 0; x < 1920; x++ {
			if dark {
				src.SetNRGBA(x, y, color.NRGBA{R: 20, G: 24, B: 30, A: 255})
			} else {
				src.SetNRGBA(x, y, color.NRGBA{R: 250, G: 250, B: 252, A: 255})
			}
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, src); err != nil {
		t.Fatal(err)
	}
	thumbURL, err := BytesDataURL(pngBuf.Bytes(), true)
	if err != nil {
		t.Fatal(err)
	}
	thumb, mime, thumbBytes := decodeDataURL(t, thumbURL)
	if mime != "image/png" {
		t.Fatalf("crisp UI screenshot should encode as PNG, got %s", mime)
	}
	b := thumb.Bounds()
	if b.Dx() != 960 || b.Dy() != 600 {
		t.Fatalf("unexpected Retina thumbnail dimensions: got %dx%d want 960x600", b.Dx(), b.Dy())
	}
	if len(thumbBytes) > maxThumbnailBytes {
		t.Fatalf("thumbnail exceeded bounded size: %d bytes", len(thumbBytes))
	}
	// Verify every 2.5px band shows non-white averaged pixels (no 1px line dropouts).
	darkRows := 0
	for y := 0; y < b.Dy(); y++ {
		r, _, _, _ := thumb.At(480, y).RGBA()
		if r>>8 < 230 {
			darkRows++
		}
	}
	if darkRows < 200 {
		t.Fatalf("area-averaging lost thin lines: only %d darkened rows out of %d", darkRows, b.Dy())
	}
	// Small image must never be upscaled.
	small := image.NewNRGBA(image.Rect(0, 0, 320, 180))
	var smallBuf bytes.Buffer
	if err := png.Encode(&smallBuf, small); err != nil {
		t.Fatal(err)
	}
	smallURL, err := BytesDataURL(smallBuf.Bytes(), true)
	if err != nil {
		t.Fatal(err)
	}
	smallImg, _, _ := decodeDataURL(t, smallURL)
	if smallImg.Bounds().Dx() != 320 || smallImg.Bounds().Dy() != 180 {
		t.Fatalf("small image was upscaled or distorted: %v", smallImg.Bounds())
	}
}

func TestThumbnailFallsBackToJPEGForPhotographicNoiseAndUpgradesLegacyThumb(t *testing.T) {
	// High-entropy noise PNG exceeds PNG thumbnail byte budget -> falls back to JPEG.
	rng := rand.New(rand.NewPCG(7, 42))
	noisy := image.NewNRGBA(image.Rect(0, 0, 1600, 1000))
	for i := 0; i < len(noisy.Pix); i += 4 {
		noisy.Pix[i+0] = uint8(rng.Uint32())
		noisy.Pix[i+1] = uint8(rng.Uint32())
		noisy.Pix[i+2] = uint8(rng.Uint32())
		noisy.Pix[i+3] = 255
	}
	var noisyBuf bytes.Buffer
	if err := png.Encode(&noisyBuf, noisy); err != nil {
		t.Fatal(err)
	}
	noisyPath := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(noisyPath, noisyBuf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	storeRoot := filepath.Join(t.TempDir(), "MessageMedia")
	s, err := Open(storeRoot)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save("req-photo", "photo", []api.InputFile{{Name: "photo.png", Path: noisyPath}}); err != nil {
		t.Fatal(err)
	}
	id := s.Images("req-photo")[0].ID
	thumbURL, err := s.DataURL(id, true)
	if err != nil {
		t.Fatal(err)
	}
	thumbImg, mime, thumbRaw := decodeDataURL(t, thumbURL)
	if mime != "image/jpeg" || thumbImg.Bounds().Dx() != 960 || thumbImg.Bounds().Dy() != 600 {
		t.Fatalf("expected 960x600 JPEG fallback, got %s %v", mime, thumbImg.Bounds())
	}
	if len(thumbRaw) >= len(noisyBuf.Bytes())/2 {
		t.Fatalf("thumbnail should be much smaller than full original: thumb=%d orig=%d", len(thumbRaw), len(noisyBuf.Bytes()))
	}

	// Simulate a legacy on-disk record that only has a blurry 420x262 .thumb file.
	k := key("req-photo")
	if err := os.Remove(filepath.Join(storeRoot, k, "0.thumb2")); err != nil {
		t.Fatal(err)
	}
	legacy := image.NewNRGBA(image.Rect(0, 0, 420, 262))
	var legacyBuf bytes.Buffer
	if err := jpeg.Encode(&legacyBuf, legacy, &jpeg.Options{Quality: 82}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storeRoot, k, "0.thumb"), legacyBuf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	upgradedURL, err := s.DataURL(id, true)
	if err != nil {
		t.Fatal(err)
	}
	upgradedImg, _, _ := decodeDataURL(t, upgradedURL)
	if upgradedImg.Bounds().Dx() != 960 || upgradedImg.Bounds().Dy() != 600 {
		t.Fatalf("legacy thumbnail did not lazily upgrade: got %v", upgradedImg.Bounds())
	}
	if _, err := os.Stat(filepath.Join(storeRoot, k, "0.thumb2")); err != nil {
		t.Fatalf("upgraded .thumb2 was not persisted: %v", err)
	}
}

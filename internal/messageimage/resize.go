package messageimage

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
)

const (
	// MaxThumbnailWidth and MaxThumbnailHeight target 2x Retina rendering for
	// inline chat and screenshot cards (up to 420x280 CSS px) while keeping
	// history thumbnails bounded and avoiding full-size original transfers.
	MaxThumbnailWidth  = 960
	MaxThumbnailHeight = 640

	maxPNGThumbnailBytes = 320 << 10
	jpegThumbnailQuality = 90
)

// FitBounds scales (width, height) to fit within (maxW, maxH) while preserving
// aspect ratio. Images already within bounds are never upscaled.
func FitBounds(width, height, maxW, maxH int) (int, int) {
	if width <= 0 || height <= 0 || maxW <= 0 || maxH <= 0 {
		return max(1, width), max(1, height)
	}
	if width <= maxW && height <= maxH {
		return width, height
	}
	factor := min(float64(maxW)/float64(width), float64(maxH)/float64(height))
	w := max(1, int(math.Round(float64(width)*factor)))
	h := max(1, int(math.Round(float64(height)*factor)))
	if w > maxW {
		w = maxW
	}
	if h > maxH {
		h = maxH
	}
	return w, h
}

// Resize downscales src to fit within (maxW, maxH) using exact separable
// area-averaging (box filtering) in premultiplied alpha space so thin UI lines
// and small text remain legible without nearest-neighbor dropouts or dark
// transparent fringes. Sources already within bounds keep their dimensions.
func Resize(src image.Image, maxW, maxH int) *image.NRGBA {
	bounds := src.Bounds()
	srcW, srcH := bounds.Dx(), bounds.Dy()
	dstW, dstH := FitBounds(srcW, srcH, maxW, maxH)
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	if srcW <= 0 || srcH <= 0 {
		return dst
	}
	if dstW == srcW && dstH == srcH {
		for y := 0; y < dstH; y++ {
			for x := 0; x < dstW; x++ {
				dst.Set(x, y, color.NRGBAModel.Convert(src.At(bounds.Min.X+x, bounds.Min.Y+y)))
			}
		}
		return dst
	}

	type accum struct{ r, g, b, a float64 }
	// Precompute horizontal source spans for each destination column.
	type span struct {
		start, end int
		x0, x1     float64
	}
	xSpans := make([]span, dstW)
	scaleX := float64(srcW) / float64(dstW)
	for dx := 0; dx < dstW; dx++ {
		x0 := float64(dx) * scaleX
		x1 := float64(dx+1) * scaleX
		start := max(0, int(math.Floor(x0)))
		end := min(srcW, int(math.Ceil(x1)))
		if end <= start {
			end = min(srcW, start+1)
		}
		xSpans[dx] = span{start: start, end: end, x0: x0, x1: x1}
	}

	// Stream horizontally reduced rows on demand so peak memory stays O(dstW).
	cachedY := -1
	var cachedRow []accum
	rowCache := make(map[int][]accum)
	reduceRow := func(sy int) []accum {
		if sy == cachedY && cachedRow != nil {
			return cachedRow
		}
		if row, ok := rowCache[sy]; ok {
			return row
		}
		row := make([]accum, dstW)
		py := bounds.Min.Y + sy
		for dx, sp := range xSpans {
			var r, g, b, a, sumW float64
			for sx := sp.start; sx < sp.end; sx++ {
				w := min(sp.x1, float64(sx+1)) - max(sp.x0, float64(sx))
				if w <= 0 {
					continue
				}
				pr, pg, pb, pa := src.At(bounds.Min.X+sx, py).RGBA()
				r += float64(pr) * w
				g += float64(pg) * w
				b += float64(pb) * w
				a += float64(pa) * w
				sumW += w
			}
			if sumW > 0 {
				inv := 1.0 / sumW
				row[dx] = accum{r: r * inv, g: g * inv, b: b * inv, a: a * inv}
			}
		}
		cachedY, cachedRow = sy, row
		rowCache[sy] = row
		return row
	}

	scaleY := float64(srcH) / float64(dstH)
	for dy := 0; dy < dstH; dy++ {
		y0 := float64(dy) * scaleY
		y1 := float64(dy+1) * scaleY
		startY := max(0, int(math.Floor(y0)))
		endY := min(srcH, int(math.Ceil(y1)))
		if endY <= startY {
			endY = min(srcH, startY+1)
		}
		// Evict rows before startY so cache stays bounded to one vertical kernel.
		for k := range rowCache {
			if k < startY {
				delete(rowCache, k)
			}
		}
		rowOff := dy * dst.Stride
		for dx := 0; dx < dstW; dx++ {
			var r, g, b, a, sumW float64
			for sy := startY; sy < endY; sy++ {
				w := min(y1, float64(sy+1)) - max(y0, float64(sy))
				if w <= 0 {
					continue
				}
				px := reduceRow(sy)[dx]
				r += px.r * w
				g += px.g * w
				b += px.b * w
				a += px.a * w
				sumW += w
			}
			if sumW <= 0 {
				continue
			}
			inv := 1.0 / sumW
			r *= inv
			g *= inv
			b *= inv
			a *= inv
			off := rowOff + dx*4
			alpha := clampUint8(a / 257.0)
			if alpha == 0 || a <= 0 {
				dst.Pix[off+0] = 0
				dst.Pix[off+1] = 0
				dst.Pix[off+2] = 0
				dst.Pix[off+3] = 0
				continue
			}
			// Convert premultiplied 16-bit RGBA back to 8-bit straight NRGBA.
			dst.Pix[off+0] = clampUint8(r * 255.0 / a)
			dst.Pix[off+1] = clampUint8(g * 255.0 / a)
			dst.Pix[off+2] = clampUint8(b * 255.0 / a)
			dst.Pix[off+3] = alpha
		}
	}
	return dst
}

func clampUint8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

// flattenOpaque composites transparent pixels onto white before JPEG encoding.
func flattenOpaque(src *image.NRGBA) *image.RGBA {
	bounds := src.Bounds()
	out := image.NewRGBA(bounds)
	w, h := bounds.Dx(), bounds.Dy()
	for y := 0; y < h; y++ {
		srcRow := y * src.Stride
		dstRow := y * out.Stride
		for x := 0; x < w; x++ {
			so := srcRow + x*4
			do := dstRow + x*4
			a := int(src.Pix[so+3])
			inv := 255 - a
			out.Pix[do+0] = uint8((int(src.Pix[so+0])*a + 255*inv + 127) / 255)
			out.Pix[do+1] = uint8((int(src.Pix[so+1])*a + 255*inv + 127) / 255)
			out.Pix[do+2] = uint8((int(src.Pix[so+2])*a + 255*inv + 127) / 255)
			out.Pix[do+3] = 255
		}
	}
	return out
}

// EncodeThumbnail creates a crisp, bounded thumbnail for chat/screen display.
// PNG/GIF sources stay lossless PNG when compact (preserving sharp text and 1px
// UI lines) and fall back to high-quality JPEG when photographic/large.
func EncodeThumbnail(data []byte, mime string, width, height, maxW, maxH int) ([]byte, string, error) {
	if width > 0 && height > 0 && width <= maxW && height <= maxH && len(data) <= maxPNGThumbnailBytes && (mime == "image/png" || mime == "image/jpeg") {
		return data, mime, nil
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", err
	}
	preview := Resize(decoded, maxW, maxH)
	if mime == "image/png" || mime == "image/gif" {
		var pngBuf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(&pngBuf, preview); err == nil && pngBuf.Len() <= maxPNGThumbnailBytes {
			return pngBuf.Bytes(), "image/png", nil
		}
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, flattenOpaque(preview), &jpeg.Options{Quality: jpegThumbnailQuality}); err != nil {
		return nil, "", err
	}
	return jpgBuf.Bytes(), "image/jpeg", nil
}

package desktop

import (
	"math"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Windows uses top-left DIP coordinates. The first pill stays near the pet's
// feet when a bottom-edge pet needs its column to grow upwards.
type WindowsTaskLayout struct {
	X       int  `json:"-"`
	Y       int  `json:"-"`
	Width   int  `json:"width"`
	Height  int  `json:"height"`
	Reverse bool `json:"reverse"`
}

func windowsTaskPlacement(pet, area application.Rect, count int, expanded bool) WindowsTaskLayout {
	if area.Width <= 16 || area.Height <= 16 {
		area = application.Rect{Width: 800, Height: 600}
	}
	left, top, right, bottom := area.X+8, area.Y+8, area.X+area.Width-8, area.Y+area.Height-8
	clamp := func(v, lo, hi int) int { return max(lo, min(v, max(lo, hi))) }
	start := pet.Y + pet.Height - 44*pet.Height/240 + 8
	width := min(248, right-left)
	if !expanded {
		width, height := min(62, right-left), min(28, bottom-top)
		return WindowsTaskLayout{X: clamp(pet.X+pet.Width/2-width/2, left, right-width), Y: clamp(start, top, bottom-height), Width: width, Height: height}
	}

	height := min(360, bottom-top, 36+max(0, count-1)*42)
	x := clamp(pet.X+pet.Width/2-width/2, left, right-width)
	below := max(0, bottom-start)
	rightSpace, leftSpace := right-pet.X-pet.Width-8, pet.X-8-left
	// Use the same side as the column grows or contracts.
	if below < 120 && max(leftSpace, rightSpace) >= min(width, 160) {
		width = min(width, max(leftSpace, rightSpace))
		x = pet.X + pet.Width + 8
		if leftSpace > rightSpace {
			x = pet.X - 8 - width
		}
		y := clamp(start+36-height, top, bottom-height)
		return WindowsTaskLayout{X: x, Y: y, Width: width, Height: height, Reverse: true}
	}
	if below >= 36 {
		height = min(height, below)
		return WindowsTaskLayout{X: x, Y: clamp(start, top, bottom-height), Width: width, Height: height}
	}
	// On a very narrow work area the two anchored placements may not fit.
	return WindowsTaskLayout{X: x, Y: bottom - height, Width: width, Height: height, Reverse: true}
}

// A transparent WebView would still own the entire rectangular HWND. Shape
// the native hit region from the same rounded pills the renderer lays out.
// Do this on layout/DPI changes only, without pointer hooks or polling.
func (d *windowsDriver) updateTaskDockRegion(layout WindowsTaskLayout, count int, expanded bool) {
	hwnd := uintptr(d.taskWindow.NativeWindow())
	var client struct{ Left, Top, Right, Bottom int32 }
	if ok, _, _ := winUser.NewProc("GetClientRect").Call(hwnd, uintptr(unsafe.Pointer(&client))); ok == 0 || client.Right <= 0 || client.Bottom <= 0 {
		return
	}
	width, height := int(client.Right), int(client.Bottom)
	key := windowsTaskRegionKey{width, height, layout, count, expanded}
	// Moving an unchanged window within a monitor need not rebuild its shape.
	key.layout.X, key.layout.Y = 0, 0
	if d.taskRegion == key {
		return
	}
	region, _, _ := winGDI.NewProc("CreateRectRgn").Call(0, 0, 0, 0)
	if region == 0 {
		return
	}
	defer func() {
		if region != 0 {
			winGDI.NewProc("DeleteObject").Call(region)
		}
	}()
	for _, pill := range windowsTaskPillRegions(layout, count, expanded, width, height) {
		ellipseW, ellipseH := pill.ellipseW, pill.ellipseH
		part, _, _ := winGDI.NewProc("CreateRoundRectRgn").Call(uintptr(pill.left), uintptr(pill.top), uintptr(pill.right), uintptr(pill.bottom), uintptr(ellipseW), uintptr(ellipseH))
		if part == 0 {
			return
		}
		status, _, _ := winGDI.NewProc("CombineRgn").Call(region, region, part, 2) // RGN_OR
		winGDI.NewProc("DeleteObject").Call(part)
		if status == 0 {
			return
		}
	}
	if ok, _, _ := winUser.NewProc("SetWindowRgn").Call(hwnd, region, 1); ok != 0 {
		region = 0 // The system owns it after SetWindowRgn succeeds.
		d.taskRegion = key
	}
}

type windowsTaskRegionKey struct {
	width, height int
	layout        WindowsTaskLayout
	count         int
	expanded      bool
}

type windowsTaskPillRegion struct {
	left, top, right, bottom, ellipseW, ellipseH int
}

func windowsTaskPillRegions(layout WindowsTaskLayout, count int, expanded bool, width, height int) []windowsTaskPillRegion {
	if count == 0 {
		return nil
	}
	if !expanded {
		return []windowsTaskPillRegion{{0, 0, width, height, min(width, height), height}}
	}
	pillHeight := min(36, layout.Height)
	span := layout.Height - pillHeight
	scaleX, scaleY := float64(width)/float64(layout.Width), float64(height)/float64(layout.Height)
	pixel := func(dip, scale float64) int { return int(math.Round(dip * scale)) }
	regions := make([]windowsTaskPillRegion, 0, count)
	for i := 0; i < count; i++ {
		y := float64(span) * float64(i) / float64(max(1, count-1))
		if layout.Reverse {
			y = float64(span) - y
		}
		regions = append(regions, windowsTaskPillRegion{
			0, pixel(y, scaleY), width, pixel(y+float64(pillHeight), scaleY),
			pixel(float64(min(layout.Width, pillHeight)), scaleX), pixel(float64(pillHeight), scaleY),
		})
	}
	return regions
}

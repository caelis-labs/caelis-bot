package desktop

import (
	"math"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Windows uses top-left DIP coordinates. Keep the Mac dock's bounded fan,
// feet anchor and side-stack behavior without importing AppKit geometry.
type WindowsTaskLayout struct {
	X        int  `json:"-"`
	Y        int  `json:"-"`
	Width    int  `json:"width"`
	Height   int  `json:"height"`
	Vertical bool `json:"vertical"`
	Reverse  bool `json:"reverse"`
}

func windowsTaskPlacement(pet, area application.Rect, count int, expanded bool) WindowsTaskLayout {
	if area.Width <= 16 || area.Height <= 16 {
		area = application.Rect{Width: 800, Height: 600}
	}
	left, top, right, bottom := area.X+8, area.Y+8, area.X+area.Width-8, area.Y+area.Height-8
	clamp := func(v, lo, hi int) int { return max(lo, min(v, max(lo, hi))) }
	feet := pet.Y + pet.Height - 44*pet.Height/240
	anchor := clamp(feet, top, bottom)
	if !expanded {
		return WindowsTaskLayout{X: clamp(pet.X+pet.Width/2-31, left, right-62), Y: clamp(feet+8, top, bottom-28), Width: min(62, right-left), Height: min(28, bottom-top)}
	}
	maxWidth := min(right-left, max(248, min(760, (right-left)*65/100)))
	maxHeight := min(bottom-top, max(36, min(360, (bottom-top)*70/100)))
	width, height := min(maxWidth, 248+max(0, count-1)*100), min(36, bottom-top)
	below := max(0, bottom-anchor-8)
	centered := pet.X+pet.Width/2-width/2 >= left && pet.X+pet.Width/2+width/2 <= right
	rightSpace, leftSpace := right-pet.X-pet.Width-8, pet.X-8-left
	// Reserve everything above the pet for its bubble. A single card needs the
	// same side placement as a stack when there is no room beneath the feet.
	sideTop := clamp(pet.Y, top, bottom-1)
	up, down := max(0, anchor-sideTop), max(0, bottom-anchor)
	if (!centered || below < height) && max(leftSpace, rightSpace) > 0 {
		reverse := up >= down
		space := down
		if reverse {
			space = up
		}
		height = max(1, min(maxHeight, 36+max(0, count-1)*22, space))
		width = min(248, max(leftSpace, rightSpace))
		x, y := pet.X+pet.Width+8, anchor
		if leftSpace > rightSpace {
			x = pet.X - 8 - width
		}
		if reverse {
			y -= height
		}
		return WindowsTaskLayout{X: clamp(x, left, right-width), Y: clamp(y, sideTop, bottom-height), Width: width, Height: height, Vertical: true, Reverse: reverse}
	}
	y := feet + 8
	// Very narrow displays can have no side space. Shrink within the area at
	// or below the pet instead of flipping into the bubble's reading space.
	height = min(height, bottom-sideTop)
	return WindowsTaskLayout{X: clamp(pet.X+pet.Width/2-width/2, left, right-width), Y: clamp(y, top, bottom-height), Width: width, Height: height}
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
	pillWidth, pillHeight := min(248, layout.Width), min(36, layout.Height)
	span := layout.Width - pillWidth
	if layout.Vertical {
		span = layout.Height - pillHeight
	}
	scaleX, scaleY := float64(width)/float64(layout.Width), float64(height)/float64(layout.Height)
	pixel := func(dip, scale float64) int { return int(math.Round(dip * scale)) }
	regions := make([]windowsTaskPillRegion, 0, count)
	for i := 0; i < count; i++ {
		var x, y float64
		offset := float64(span) * float64(i) / float64(max(1, count-1))
		switch {
		case !layout.Vertical:
			x = offset
		case layout.Reverse:
			y = float64(span) - offset
		default:
			y = offset
		}
		regions = append(regions, windowsTaskPillRegion{
			pixel(x, scaleX), pixel(y, scaleY), pixel(x+float64(pillWidth), scaleX), pixel(y+float64(pillHeight), scaleY),
			pixel(float64(min(pillWidth, pillHeight)), scaleX), pixel(float64(pillHeight), scaleY),
		})
	}
	return regions
}

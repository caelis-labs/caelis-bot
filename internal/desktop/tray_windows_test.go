package desktop

import (
	"crypto/rand"
	"os"
	"runtime"
	"syscall"
	"testing"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

// Exercise a private message-only menu owner. The thread can process shutdown
// while TrackPopupMenuEx still owns a nested pump. No user input is required.
func TestWindowsTrayOwnerDestroyedWhileMenuCloses(t *testing.T) {
	if os.Getenv("CAELIS_BOT_TEST_TRAY") != "1" {
		t.Skip("requires a Windows desktop and the patched host")
	}
	const endTracking = w32.WM_APP + 91
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	class := w32.WNDCLASSEX{Instance: w32.GetModuleHandle(""), ClassName: windows.StringToUTF16Ptr("BotTrayTest-" + rand.Text())}
	class.Size = uint32(unsafe.Sizeof(class))
	var popup *application.Win32Menu
	var closed bool
	class.WndProc = syscall.NewCallback(func(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
		switch msg {
		case 0x0211: // WM_ENTERMENULOOP
			w32.PostMessage(hwnd, endTracking, 0, 0)
		case endTracking:
			winUser.NewProc("EndMenu").Call()
			return 0
		case 0x0212: // WM_EXITMENULOOP
			popup.Destroy()
			closed = w32.DestroyWindow(hwnd)
			return 0
		}
		return w32.DefWindowProc(hwnd, msg, wp, lp)
	})
	if result, _, e := winUser.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class))); result == 0 {
		t.Fatal(e)
	}
	defer winUser.NewProc("UnregisterClassW").Call(uintptr(unsafe.Pointer(class.ClassName)), class.Instance)
	hwnd := w32.CreateWindowEx(0, class.ClassName, nil, 0, 0, 0, 0, 0, w32.HWND_MESSAGE, 0, class.Instance, nil)
	if hwnd == 0 {
		t.Fatal("create menu owner")
	}
	defer func() {
		if !closed {
			w32.DestroyWindow(hwnd)
		}
	}()
	menu := &application.Menu{}
	menu.Add("Quit fixture")
	popup = application.NewPopupMenu(hwnd, menu)
	popup.ShowAt(0, 0)
	if !closed {
		t.Fatal("menu owner did not close")
	}
}

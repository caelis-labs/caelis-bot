package desktop

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

// Retain Wails' mutex name, including during upgrades. An old owner that
// cannot acknowledge this protocol is never treated as permission to start.
const instanceMessage = 0x8000 + 0x275
const instanceAck = 0x4342

var launchActions = []string{"", "--chat", "--settings", "--updates", "--capture", "--paste-image"}

func launchActionIndex(args []string) uintptr {
	for _, arg := range args {
		for i, action := range launchActions {
			if i != 0 && arg == action {
				return uintptr(i)
			}
		}
	}
	return 0
}

func acquireInstance(id, root string, args []string, requests chan<- string) (release func(), stage string, err error) {
	prefix := "wails-app-" + id
	// Do not forward a ZIP activation to an installed Bot or another Data
	// directory. Keep the legacy exclusion boundary for upgrades.
	if real, e := filepath.EvalSymlinks(root); e == nil {
		root = real
	}
	digest := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(root))))
	receiver := fmt.Sprintf("%s-%x", prefix, digest[:12])
	mutex, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(prefix+"-sim"))
	if err != nil {
		if mutex != 0 {
			windows.CloseHandle(mutex)
		}
		if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return nil, "instance_lock", err
		}
		return nil, "instance_notify", notifyInstance(receiver, launchActionIndex(args))
	}
	// Wails runs the message pump on this thread. Create the receiver before
	// opening shared state. Queue only fixed actions until native_ready.
	runtime.LockOSThread()
	closeLock := func() { windows.CloseHandle(mutex); runtime.UnlockOSThread() }
	class := w32.WNDCLASSEX{Instance: w32.GetModuleHandle(""), ClassName: windows.StringToUTF16Ptr(receiver + "-receiver")}
	class.Size = uint32(unsafe.Sizeof(class))
	class.WndProc = syscall.NewCallback(func(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
		if msg == instanceMessage {
			if wp < uintptr(len(launchActions)) && lp == 0 {
				select {
				case requests <- launchActions[wp]:
					return instanceAck
				default:
				}
			}
			return 0
		}
		return w32.DefWindowProc(hwnd, msg, wp, lp)
	})
	if r, _, e := winUser.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class))); r == 0 {
		closeLock()
		return nil, "instance_register", e
	}
	hwnd, _, e := winUser.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class.ClassName)), uintptr(unsafe.Pointer(class.ClassName)), 0, 0, 0, 0, 0, w32.HWND_MESSAGE, 0, class.Instance, 0)
	unregister := func() {
		winUser.NewProc("UnregisterClassW").Call(uintptr(unsafe.Pointer(class.ClassName)), class.Instance)
		closeLock()
	}
	if hwnd == 0 {
		unregister()
		return nil, "instance_window", e
	}
	return func() { w32.DestroyWindow(hwnd); unregister() }, "instance_owner", nil
}

func notifyInstance(prefix string, action uintptr) error {
	class := windows.StringToUTF16Ptr(prefix + "-receiver")
	hwnd, _, err := winUser.NewProc("FindWindowExW").Call(w32.HWND_MESSAGE, 0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(class)))
	if hwnd == 0 {
		if err != syscall.Errno(0) {
			return errors.Join(errNoInstanceWindow, err)
		}
		return errNoInstanceWindow
	}
	var response uintptr
	const blockAbortHungAndErrorOnExit = 0x1 | 0x2 | 0x20
	ok, _, err := winUser.NewProc("SendMessageTimeoutW").Call(hwnd, instanceMessage, action, 0, blockAbortHungAndErrorOnExit, 3000, uintptr(unsafe.Pointer(&response)))
	if ok == 0 && err != syscall.Errno(0) {
		return errors.Join(errNoInstanceAck, err)
	}
	if ok == 0 || response != instanceAck {
		return errNoInstanceAck
	}
	return nil
}

package desktop

import (
	"net/url"
	"os/exec"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func windowsOpenHTMLFile(path string) error {
	// Ask for the current HTTPS executable without interpreting a registry
	// command template or invoking the user's .html file association.
	const (
		assocfIsProtocol   = 0x1000
		assocstrExecutable = 2
	)
	query := windows.NewLazySystemDLL("shlwapi.dll").NewProc("AssocQueryStringW")
	protocol, _ := windows.UTF16PtrFromString("https")
	verb, _ := windows.UTF16PtrFromString("open")
	var buf [32768]uint16
	size := uint32(len(buf))
	hr, _, _ := query.Call(assocfIsProtocol, assocstrExecutable, uintptr(unsafe.Pointer(protocol)),
		uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if hr != 0 {
		return errLocalChatFile
	}
	app := windows.UTF16ToString(buf[:])
	if !filepath.IsAbs(app) || len(filepath.VolumeName(path)) != 2 {
		return errLocalChatFile
	}
	target := url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(path)}
	cmd := exec.Command(app, target.String())
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

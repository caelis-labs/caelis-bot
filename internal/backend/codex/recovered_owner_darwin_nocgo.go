//go:build darwin && !cgo

package codex

import (
	"sync"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// The two libbsm accessors take audit_token_t by value, while getsockopt
// and proc_signal_with_audittoken take pointers. Darwin socklen_t is uint32.
type peerAuditFunctions struct {
	getsockopt func(fd, level, opt int32, token *peerAuditToken, size *uint32) int32
	pid        func(peerAuditToken) int32
	version    func(peerAuditToken) int32
	signal     func(*peerAuditToken, int32) int32
}

// Keep the system libraries open for as long as their functions are used.
// Without all four symbols, private ownership cannot be accepted.
var peerAudit = sync.OnceValue(func() *peerAuditFunctions {
	const flags = purego.RTLD_NOW | purego.RTLD_LOCAL
	system, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", flags)
	if err != nil {
		return nil
	}
	bsm, err := purego.Dlopen("/usr/lib/libbsm.0.dylib", flags)
	if err != nil {
		_ = purego.Dlclose(system)
		return nil
	}
	bind := func(library uintptr, name string, fn any) bool {
		symbol, err := purego.Dlsym(library, name)
		if err != nil {
			return false
		}
		purego.RegisterFunc(fn, symbol)
		return true
	}
	var api peerAuditFunctions
	if !bind(system, "getsockopt", &api.getsockopt) ||
		!bind(bsm, "audit_token_to_pid", &api.pid) ||
		!bind(bsm, "audit_token_to_pidversion", &api.version) ||
		!bind(system, "proc_signal_with_audittoken", &api.signal) {
		_ = purego.Dlclose(bsm)
		_ = purego.Dlclose(system)
		return nil
	}
	return &api
})

func readPeerAuditToken(fd uintptr, token *peerAuditToken) bool {
	api := peerAudit()
	if api == nil {
		return false
	}
	const tokenSize = uint32(unsafe.Sizeof(peerAuditToken{}))
	size := tokenSize
	return api.getsockopt(int32(fd), unix.SOL_LOCAL, unix.LOCAL_PEERTOKEN, token, &size) == 0 && size == tokenSize
}

func (token peerAuditToken) process() (pid, version int32) {
	api := peerAudit()
	if api == nil {
		return 0, 0
	}
	return api.pid(token), api.version(token)
}

func (token *peerAuditToken) signal(sig syscall.Signal) syscall.Errno {
	api := peerAudit()
	if api == nil {
		return syscall.ENOSYS
	}
	return syscall.Errno(api.signal(token, int32(sig)))
}

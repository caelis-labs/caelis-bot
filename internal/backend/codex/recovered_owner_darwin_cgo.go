//go:build darwin && cgo

package codex

/*
#cgo LDFLAGS: -lbsm
#include <stdint.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <mach/message.h>
#include <bsm/libbsm.h>
#include <libproc.h>

_Static_assert(sizeof(audit_token_t) == 8 * sizeof(uint32_t), "unexpected audit token size");
*/
import "C"

import (
	"syscall"
	"unsafe"
)

func readPeerAuditToken(fd uintptr, token *peerAuditToken) bool {
	size := C.socklen_t(C.sizeof_audit_token_t)
	return C.getsockopt(C.int(fd), C.SOL_LOCAL, C.LOCAL_PEERTOKEN, unsafe.Pointer(token), &size) == 0 &&
		size == C.sizeof_audit_token_t
}

func (token peerAuditToken) process() (pid, version int32) {
	native := *(*C.audit_token_t)(unsafe.Pointer(&token))
	return int32(C.audit_token_to_pid(native)), int32(C.audit_token_to_pidversion(native))
}

func (token *peerAuditToken) signal(sig syscall.Signal) syscall.Errno {
	return syscall.Errno(C.proc_signal_with_audittoken((*C.audit_token_t)(unsafe.Pointer(token)), C.int(sig)))
}

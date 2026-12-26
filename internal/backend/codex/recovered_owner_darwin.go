package codex

import (
	"errors"
	"net"
	"syscall"
	"time"
)

// mach/message.h defines audit_token_t as a struct containing eight
// uint32s. Its contents are opaque. Only libbsm interprets the fields.
type peerAuditToken struct{ Value [8]uint32 }

func (token peerAuditToken) verifiedPID() int {
	pid, version := token.process()
	if pid <= 1 || version <= 0 {
		return 0
	}
	return int(pid)
}

func readSocketPeerIdentity(conn net.Conn) socketPeerIdentity {
	u, ok := conn.(*net.UnixConn)
	if !ok {
		return socketPeerIdentity{}
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return socketPeerIdentity{}
	}
	var token peerAuditToken
	var read bool
	controlErr := raw.Control(func(fd uintptr) {
		read = readPeerAuditToken(fd, &token)
	})
	if controlErr != nil || !read {
		return socketPeerIdentity{}
	}
	pid := token.verifiedPID()
	if pid == 0 {
		return socketPeerIdentity{}
	}
	return socketPeerIdentity{PID: pid, AuditToken: token.Value, HasToken: true}
}

func (o *ownedTools) releaseRecoveredHandles() {}

func recoveredToolCleanupUnconfirmed() error {
	return errors.New("原私有 owner 的后台工具清理仍需核对")
}
func replaceRetainedOwnerOnReattach() bool { return true }

// Descendant PIDs discovered after a crash have no stable signal target on
// macOS. Only the exact socket peer's audit token can stop the root safely.
func terminateRecoveredNativeOwner(o *recoveredNativeOwner) error {
	return stopRecoveredProcess(o.identity, o.token, o.hasToken)
}

func stopRecoveredProcess(id ownerProcessIdentity, token [8]uint32, hasToken bool) error {
	if !hasToken {
		return errors.New("原 owner 缺少可绑定身份的退出目标；需在应用外确认并清理原进程")
	}
	target := peerAuditToken{Value: token}
	if !id.valid() || target.verifiedPID() != id.PID || privateOwnerLifecycle(id) != ownerAlive {
		return errors.New("原 owner 身份或状态已改变，未发送退出信号；需在应用外核对")
	}
	signal := func(sig syscall.Signal) error {
		if result := target.signal(sig); result != 0 {
			return errors.Join(errors.New("原 owner 的身份绑定退出信号未被接受；需在应用外核对"), result)
		}
		return nil
	}
	if err := signal(syscall.SIGTERM); err != nil {
		return err
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if privateOwnerLifecycle(id) != ownerAlive {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := signal(syscall.SIGKILL); err != nil {
		return err
	}
	return nil // Session.Close confirms exit before settlement.
}

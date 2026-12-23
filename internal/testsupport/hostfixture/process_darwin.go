//go:build darwin

package hostfixture

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

type processIdentity struct {
	pid, parent int
	birth       string
}

func darwinBirth(value unix.Timeval) string {
	if value.Sec <= 0 || value.Usec < 0 || value.Usec >= 1_000_000 {
		return ""
	}
	return fmt.Sprintf("%d:%d", value.Sec, value.Usec)
}

func darwinIdentity(p unix.KinfoProc) processIdentity {
	return processIdentity{
		pid:    int(p.Proc.P_pid),
		parent: int(p.Eproc.Ppid),
		birth:  darwinBirth(p.Proc.P_starttime),
	}
}

func darwinLiveProcess(id processIdentity) (bool, error) {
	p, err := unix.SysctlKinfoProc("kern.proc.pid", id.pid)
	if errors.Is(err, syscall.ESRCH) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return darwinBirth(p.Proc.P_starttime) == id.birth && p.Proc.P_stat != 5, nil
}

func (s *Store) capture(ctx context.Context) ([]processIdentity, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	processes, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Getuid())
	if err != nil {
		return nil, fmt.Errorf("inspect private Store processes: %w", err)
	}
	all := make(map[int]processIdentity, len(processes))
	live := make(map[int]processIdentity)
	self := os.Getpid()
	for _, p := range processes {
		id := darwinIdentity(p)
		if id.pid <= 1 || id.pid == self || id.birth == "" || p.Proc.P_stat == 5 {
			continue
		}
		all[id.pid] = id
		if s.foreground != nil && !s.foreground.Exited() && s.foreground.PID == id.pid {
			live[id.pid] = id
			continue
		}
		if old, seen := s.observed[id.pid]; seen && old.birth == id.birth {
			live[id.pid] = id
			continue
		}
		if execPath, args, ok := darwinProcArgs(id.pid); ok && darwinProcessMatchesStore(execPath, args, s.Root, s.Path) {
			live[id.pid] = id
		}
	}
	for changed := true; changed; {
		changed = false
		for pid, id := range all {
			if _, already := live[pid]; already {
				continue
			}
			if _, parent := live[id.parent]; parent {
				live[pid] = id
				changed = true
			}
		}
	}

	result := make([]processIdentity, 0, len(live))
	for _, id := range live {
		s.observed[id.pid] = id
		result = append(result, id)
	}
	return result, nil
}

func darwinProcArgs(pid int) (execPath string, args []string, ok bool) {
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(raw) < 4 {
		return "", nil, false
	}
	argc := int(binary.LittleEndian.Uint32(raw[:4]))
	if argc < 0 {
		return "", nil, false
	}
	rest := raw[4:]
	end := bytes.IndexByte(rest, 0)
	if end < 0 {
		return "", nil, false
	}
	execPath = string(rest[:end])
	rest = rest[end:]
	// Skip NUL padding between exec_path and argv[0].
	for len(rest) > 0 && rest[0] == 0 {
		rest = rest[1:]
	}
	for i := 0; i < argc && len(rest) > 0; i++ {
		n := bytes.IndexByte(rest, 0)
		if n < 0 {
			break
		}
		args = append(args, string(rest[:n]))
		rest = rest[n+1:]
	}
	return execPath, args, true
}

func darwinProcessMatchesStore(execPath string, args []string, root, store string) bool {
	if root != "" {
		prefix := root + string(os.PathSeparator)
		if strings.HasPrefix(execPath, prefix) || (len(args) > 0 && strings.HasPrefix(args[0], prefix)) {
			return true
		}
	}
	if store == "" || !slices.Contains(args, "serve") {
		return false
	}
	for i, arg := range args {
		if arg == "--store-dir="+store || (arg == "--store-dir" && i+1 < len(args) && args[i+1] == store) {
			return true
		}
	}
	return false
}

func (id processIdentity) kill(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	live, err := darwinLiveProcess(id)
	if err != nil {
		return err
	}
	if !live {
		return os.ErrProcessDone
	}
	if err := syscall.Kill(id.pid, syscall.SIGKILL); errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	} else {
		return err
	}
}

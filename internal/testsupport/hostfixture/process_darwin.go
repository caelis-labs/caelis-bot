//go:build darwin

package hostfixture

import (
	"context"
	"errors"
	"fmt"
	"os"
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
	for _, p := range processes {
		id := darwinIdentity(p)
		if id.pid > 1 && id.birth != "" && p.Proc.P_stat != 5 {
			all[id.pid] = id
		}
	}

	live := make(map[int]processIdentity)
	if s.foreground != nil {
		if id, ok := all[s.foreground.PID]; ok {
			live[id.pid] = id
		}
	}
	for pid, old := range s.observed {
		if id, ok := all[pid]; ok && id.birth == old.birth {
			live[pid] = id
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

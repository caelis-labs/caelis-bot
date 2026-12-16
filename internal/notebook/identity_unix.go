//go:build !windows

package notebook

import (
	"fmt"
	"os"
	"syscall"
)

func singleFileID(_ *os.Root, _ string, info os.FileInfo) string {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok || s.Nlink != 1 {
		return ""
	}
	return fmt.Sprintf("%x-%x", s.Dev, s.Ino)
}

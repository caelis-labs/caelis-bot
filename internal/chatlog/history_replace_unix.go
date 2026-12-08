//go:build !windows

package chatlog

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func replaceHistoryFile(dir *os.Root, from, to string) error { return dir.Rename(from, to) }

func deleteHistoryFile(dir *os.Root, name string) error { return dir.Remove(name) }

func historyFileIdentity(file *os.File) (string, error) {
	var stat syscall.Stat_t
	if err := syscall.Fstat(int(file.Fd()), &stat); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x-%x", stat.Dev, stat.Ino), nil
}

func syncHistoryDirectory(dir *os.Root) error {
	file, err := dir.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}

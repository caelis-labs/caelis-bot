package notebook

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func singleFileID(dir *os.Root, name string, info os.FileInfo) string {
	f, err := dir.Open(name)
	if err != nil {
		return ""
	}
	defer f.Close()
	if current, err := f.Stat(); err != nil || !os.SameFile(current, info) {
		return ""
	}
	var stat windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &stat) != nil || stat.NumberOfLinks != 1 || stat.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return ""
	}
	return fmt.Sprintf("%x-%x-%x", stat.VolumeSerialNumber, stat.FileIndexHigh, stat.FileIndexLow)
}

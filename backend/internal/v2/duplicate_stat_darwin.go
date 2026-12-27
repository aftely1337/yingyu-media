//go:build darwin

package v2

import (
	"fmt"
	"os"
	"syscall"
)

func duplicateFileID(info os.FileInfo) string {
	stat := info.Sys().(*syscall.Stat_t)
	return fmt.Sprint(stat.Dev, stat.Ino, stat.Ctimespec)
}

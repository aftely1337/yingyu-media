//go:build !darwin && !linux

package v2

import (
	"fmt"
	"os"
)

func duplicateFileID(info os.FileInfo) string { return fmt.Sprint(info.Mode(), info.ModTime()) }

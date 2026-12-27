//go:build linux || darwin

package api

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func processUsage(out *processStats) (time.Duration, bool) {
	var usage syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &usage) != nil {
		return 0, false
	}
	out.PeakRSS = int64(usage.Maxrss)
	if runtime.GOOS == "linux" {
		out.PeakRSS *= 1024
		data, _ := os.ReadFile("/proc/self/statm")
		if fields := strings.Fields(string(data)); len(fields) > 1 {
			pages, _ := strconv.ParseInt(fields[1], 10, 64)
			out.RSS = pages * int64(os.Getpagesize())
		}
	}
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano()), true
}

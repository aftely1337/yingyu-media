//go:build !linux && !darwin

package api

import "time"

func processUsage(*processStats) (time.Duration, bool) { return 0, false }

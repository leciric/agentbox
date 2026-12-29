//go:build !linux

package meter

import "time"

// bootTime is upTime where there is no CLOCK_BOOTTIME. The daemon, which is
// what measures, runs on Linux.
func bootTime() time.Duration { return upTime() }

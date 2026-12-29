package meter

import (
	"time"

	"golang.org/x/sys/unix"
)

// bootTime is how long the machine has been up, its sleep included: Go's own
// monotonic clock stops in one, and the wall clock may be set.
func bootTime() time.Duration {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err != nil {
		return upTime()
	}
	return time.Duration(ts.Nano())
}

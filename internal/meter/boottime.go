package meter

import "time"

var started = time.Now()

// upTime is how long this process has run, by Go's monotonic clock.
func upTime() time.Duration { return time.Since(started) }

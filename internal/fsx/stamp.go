package fsx

import "golang.org/x/sys/unix"

// StampTime is the time the kernel stamps a change of a file with now, in Unix nanoseconds: its coarse real-time
// clock, from which file times are taken, so that a change made after it is stamped at it or later while the clock is
// not set back. A look that begins at it records it (copies.looked_ns): a change of the copy not later than it is no
// user's (specs.md §9, §15.4). 0 when the clock cannot be read: no look's time.
func StampTime() int64 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_REALTIME_COARSE, &ts); err != nil {
		return 0
	}
	return ts.Nano()
}

package jobs

import "time"

// longestWait is the longest a job put back in the queue waits before it is due again.
const longestWait = time.Hour

// waitAfter says how long a job put back in the queue after io-error or no-room waits before it is due again
// (specs.md §14.1, conformance/vectors/job_wait.json; the maintainer, 2026-12-10): the settle of its file, times 2 to
// the power of its attempts less one, this failure counted, and an hour at most. No settle is no wait. Before, such a
// job had no time of its own, and ran again at every pass. The hour is divided, never the settle multiplied past it:
// nothing overflows, whatever the attempts, as a shift past the width gives zero.
func waitAfter(settle time.Duration, attempts int64) time.Duration {
	doublings := max(attempts-1, 0)
	if settle > longestWait>>doublings {
		return longestWait
	}
	return settle << doublings
}

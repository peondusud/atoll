package jobs

import (
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/vectors"
)

type waitVector struct {
	Note     string `json:"note"`
	SettleNS int64  `json:"settle_ns"`
	Attempts int64  `json:"attempts"`
	WaitNS   int64  `json:"wait_ns"`
}

func TestJobWaitVectors(t *testing.T) {
	for i, v := range vectors.Load[waitVector](t, "job_wait.json") {
		if got := waitAfter(time.Duration(v.SettleNS), v.Attempts); got.Nanoseconds() != v.WaitNS {
			t.Errorf("vector %d (%s): %d ns, want %d", i, v.Note, got.Nanoseconds(), v.WaitNS)
		}
	}
}

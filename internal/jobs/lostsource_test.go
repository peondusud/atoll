package jobs

import (
	"slices"
	"testing"
)

// lostSourceBench gives a film t1 and t2 hold in sync, below its level, with its third copy queued in the day for the
// window, to be read from t1.
func lostSourceBench(t *testing.T, held ...string) *bench {
	t.Helper()
	b := scheduledBench(t)
	for _, id := range held {
		b.write(id, "Films/a.mkv", "the film")
	}
	b.scan(true)
	b.duePasses(2)
	if got := b.text("SELECT src_disk || ' ' || dst_disk || ' ' || state FROM jobs WHERE dst_disk = 't3'"); got != "t1 t3 queued" {
		t.Fatalf("the job is %q", got)
	}
	return b
}

const threeHours = 3 * 3600_000_000_000

// inTheWindow runs passes inside the window of lostSourceBench, which opens three hours later.
func inTheWindow(b *bench, later int64) *Outcome {
	b.t.Helper()
	b.now += later
	var out *Outcome
	for range 3 {
		b.now += settleNS + 60_000_000_000
		out = b.pass()
	}
	return out
}

// A copy queued from a disk that is then failed, taken out of the pool or away is read from another copy of its file
// (specs.md §14.2, §18; flaw 139 of conformance/models/README.md). Before, its job waited for that disk, for good when it
// was failed or gone: the plan keeps the pending copy, which counts, and chooses no source again, so that the file kept
// one copy while a healthy one stood beside the disk that waited for it.
func TestACopyQueuedFromADiskLostIsReadFromAnother(t *testing.T) {
	for _, how := range []string{"failed", "retired", "away"} {
		t.Run(how, func(t *testing.T) {
			b := lostSourceBench(t, "t1", "t2")
			if how == "away" {
				b.gone[b.dirs["t1"]] = true
			} else {
				b.neverReadAgain(how, "t1")
			}
			inTheWindow(b, threeHours)
			if got := b.readMedia("t3", "Films/a.mkv"); got != "the film" {
				t.Errorf("t3 holds %q: %s, the jobs %s", got, b.filesLine(), b.jobsLine())
			}
			if n := b.count("SELECT count(*) FROM jobs WHERE dst_disk = 't3'"); n != 0 {
				t.Errorf("%d jobs left: %s", n, b.jobsLine())
			}
		})
	}
}

// With every copy of the file on a disk failed or taken out, no copy of it can ever be made: what was queued goes, and
// the pass has nothing left to do (specs.md §13.4). On a disk only away, it waits for that disk.
func TestACopyOfAFileOnlyALostDiskHoldsIsNoLongerQueued(t *testing.T) {
	for _, how := range []string{"failed", "retired", "away"} {
		t.Run(how, func(t *testing.T) {
			b := lostSourceBench(t, "t1")
			if how == "away" {
				b.gone[b.dirs["t1"]] = true
			} else {
				b.neverReadAgain(how, "t1")
			}
			out := inTheWindow(b, threeHours)
			jobs, pending := b.count("SELECT count(*) FROM jobs"), b.count("SELECT count(*) FROM copies WHERE state = 'pending'")
			if how == "away" {
				if jobs != 2 || pending != 2 {
					t.Errorf("%d jobs and %d copies pending, want both waiting: %s", jobs, pending, b.filesLine())
				}
				b.gone = map[string]bool{}
				inTheWindow(b, 0)
				if got := b.readMedia("t3", "Films/a.mkv"); got != "the film" {
					t.Errorf("t3 holds %q once its source is back: %s", got, b.filesLine())
				}
				return
			}
			if jobs+pending != 0 || slices.ContainsFunc(out.Operations, func(o Operation) bool { return o.Kind == KindReplicate }) {
				t.Errorf("%d jobs and %d copies pending, the pass does %+v: %s", jobs, pending, out.Operations, b.filesLine())
			}
		})
	}
}

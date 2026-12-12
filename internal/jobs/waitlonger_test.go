package jobs

import (
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/trash"
)

// waitPool is a file that a pass is to copy to t2, in a pool whose settle is a minute: the file was first seen a
// minute ago, so that the daemon queues its copy, and the bench's clock stands at the time it gives back.
func waitPool(t *testing.T) (b *bench, start int64) {
	t.Helper()
	b = newBenchWith(t, "[defaults]\nsettle = \"1m\"\n", "t1", "t2")
	b.write("t1", "a", "content")
	b.scan(false)
	b.now += time.Minute.Nanoseconds()
	return b, b.now
}

// jobAt gives a job's attempts and the seconds from a time to the one it is due at, "-" when it has no time of its own.
func (b *bench) jobAt(start int64) string {
	b.t.Helper()
	return b.rows("SELECT attempts || ' ' || COALESCE((not_before_ns - " + strconv.FormatInt(start, 10) + ") / 1000000000, '-') AS x FROM jobs")
}

// A job put back after a failure waits longer each time before it is due again: settle times 2 to the power of its
// attempts less one (specs.md §14.1; the maintainer, 2026-12-10). A pass before that time does not try it, and the one
// at that time does. Before, it had no time of its own, and every pass tried it.
func TestACopyPutBackWaitsLongerEachTime(t *testing.T) {
	b, start := waitPool(t)
	failOn("t2", "write", syscall.ENOSPC)(b)
	second := time.Second.Nanoseconds()
	for i, step := range []struct {
		at      int64
		outcome string
		job     string
	}{
		{0, OutcomeNoRoom, "1 60"},
		{0, "", "1 60"},
		{59, "", "1 60"},
		{60, OutcomeNoRoom, "2 180"},
		{179, "", "2 180"},
		{180, OutcomeNoRoom, "3 420"},
		{419, "", "3 420"},
	} {
		b.now = start + step.at*second
		out := b.pass()
		if got := outcomeOf(out, KindReplicate, "a"); got != step.outcome {
			t.Fatalf("step %d, at %d s: the copy ended %q, want %q", i, step.at, got, step.outcome)
		}
		if got := b.jobAt(start); got != step.job {
			t.Fatalf("step %d, at %d s: the job is %q, want %q", i, step.at, got, step.job)
		}
		if step.outcome == "" && (out.Waiting != 1 || !out.NextDue.Valid || b.jobAt(out.NextDue.Int64) != step.job[:2]+"0") {
			t.Errorf("step %d, at %d s: %d copies wait until %v", i, step.at, out.Waiting, out.NextDue)
		}
	}
	// Room again: the job still waits out its time, and is made at it.
	delete(b.fail, b.dirs["t2"])
	if got := outcomeOf(b.pass(), KindReplicate, "a"); got != "" || b.exists("t2", "media/a") {
		t.Fatalf("before its time, with room again: %q", got)
	}
	b.now = start + 420*second
	if got := outcomeOf(b.pass(), KindReplicate, "a"); got != OutcomeReplicated {
		t.Errorf("at its time: %q", got)
	}
	if got := b.count("SELECT count(*) FROM jobs"); got != 0 {
		t.Errorf("%d jobs left", got)
	}
}

// atoll replicate --now passes over the time a job put back waits, as it does over settle (specs.md §12.3, §14.3).
func TestReplicateNowPassesOverTheWaitOfAJobPutBack(t *testing.T) {
	b, start := waitPool(t)
	failOn("t2", "write", syscall.ENOSPC)(b)
	if got := outcomeOf(b.pass(), KindReplicate, "a"); got != OutcomeNoRoom {
		t.Fatalf("the copy ended %q", got)
	}
	if got := b.jobAt(start); got != "1 60" {
		t.Fatalf("the job is %q", got)
	}
	delete(b.fail, b.dirs["t2"])
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, OutcomeReplicated)
}

// Each way a job is put back after io-error gives it that time: a source that cannot be opened, before anything is
// journaled; a source that fails while it is read, the part kept; and a copy the reprise undid at once. A source that
// changed still waits settle and no more, whatever its attempts (specs.md §14.1).
func TestEachFailureOfACopyGivesItsJobATime(t *testing.T) {
	second := time.Second.Nanoseconds()
	for _, tc := range []struct {
		name    string
		arm     func(b *bench)
		outcome string
		first   string
		second  string
	}{
		{"a source that cannot be opened", func(b *bench) {
			b.fail[b.dirs["t1"]] = func(call, name string) error {
				if call == "openfile" && name == "a" {
					return syscall.EACCES
				}
				return nil
			}
		}, trash.OutcomeIOError, "1 60", "2 180"},
		{"a source that fails while it is read", failOn("t1", "read", syscall.EACCES), trash.OutcomeIOError, "1 60", "2 180"},
		{"a part that reads back wrong", failOn("t2", "dropcache", syscall.EINVAL), trash.OutcomeIOError, "1 60", "2 180"},
		{"a source that changed", func(b *bench) {
			n := 0
			b.at["copied"] = func() {
				n++
				b.write("t1", "a", "changed"+strconv.Itoa(n))
			}
		}, trash.OutcomeChanged, "1 60", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, start := waitPool(t)
			tc.arm(b)
			if got := outcomeOf(b.pass(), KindReplicate, "a"); got != tc.outcome {
				t.Fatalf("the copy ended %q, want %q", got, tc.outcome)
			}
			if got := b.jobAt(start); got != tc.first {
				t.Fatalf("the job is %q, want %q", got, tc.first)
			}
			if tc.second == "" {
				return
			}
			b.now = start + 60*second
			if got := outcomeOf(b.pass(), KindReplicate, "a"); got != tc.outcome {
				t.Fatalf("the second try ended %q, want %q", got, tc.outcome)
			}
			if got := b.jobAt(start); got != tc.second {
				t.Errorf("the job is %q after its second try, want %q", got, tc.second)
			}
		})
	}
}

// A source that changes under a copy leaves its job to wait settle, and no more, whatever its attempts: here its
// second, after a first that found no room (specs.md §14.1).
func TestAChangedSourceWaitsSettleWhateverItsAttempts(t *testing.T) {
	b, start := waitPool(t)
	failOn("t2", "write", syscall.ENOSPC)(b)
	if got := outcomeOf(b.pass(), KindReplicate, "a"); got != OutcomeNoRoom {
		t.Fatalf("the first try ended %q", got)
	}
	delete(b.fail, b.dirs["t2"])
	b.at["copied"] = func() { b.write("t1", "a", "changed!") }
	b.now = start + time.Minute.Nanoseconds()
	if got := outcomeOf(b.pass(), KindReplicate, "a"); got != trash.OutcomeChanged {
		t.Fatalf("the second try ended %q", got)
	}
	if got := b.jobAt(start); got != "2 120" {
		t.Errorf("the job is %q, want its second attempt due a minute after it", got)
	}
}

// With no settle, a job put back has no time of its own, as before: the next pass tries it.
func TestACopyPutBackWithNoSettleWaitsForNothing(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n", "t1", "t2")
	b.write("t1", "a", "content")
	b.scan(false)
	failOn("t2", "write", syscall.ENOSPC)(b)
	for range 2 {
		if got := outcomeOf(b.pass(), KindReplicate, "a"); got != OutcomeNoRoom {
			t.Fatalf("the copy ended %q", got)
		}
	}
	if got := b.jobAt(b.now); got != "2 -" {
		t.Errorf("the job is %q", got)
	}
}

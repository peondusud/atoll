//go:build flaws

package jobs

import (
	"strings"
	"testing"
	"time"
)

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// twiceWritten gives a pool of t1 and t2 in a mode, each disk with a, verified, whose copy on t1 the user then writes
// twice, each time another size, which a pass decides with nothing read: the first write once due, on battery, so that
// t2's copy goes stale and to the trash, its row staying as a pending copy with a refresh job that the battery holds;
// the second before that refresh has run. Then passes on line power. A bench on the real clock (real) runs in UTC, as
// the replication window reads the time.
func twiceWritten(t *testing.T, more string, real bool) *bench {
	t.Helper()
	b := newBenchWith(t, more, "t1", "t2")
	settle := int64(settleNS)
	if strings.Contains(more, `settle = "0s"`) {
		settle = 0
	}
	if real {
		b.base = strings.Replace(b.base, "pool_id = \"p\"\n", "pool_id = \"p\"\ntimezone = \"UTC\"\n", 1)
		b.reconfigure(more)
	}
	due := func() {
		if real {
			b.realClock()
		}
		b.now = max(b.now, b.ctimeOf("t1", "a")+settle)
	}
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(true)
	b.changeAgain("t1", "a", "version 2")
	due()
	b.passPowered(always(true))
	if got := b.text("SELECT state FROM copies WHERE disk_id = 't2'"); got != "pending" || b.exists("t2", "media/a") {
		t.Fatalf("t2's copy %q, not in the trash pending its refresh", got)
	}
	b.changeAgain("t1", "a", "version three")
	due()
	for range 3 {
		b.passPowered(always(false))
		b.now += int64(time.Minute)
	}
	return b
}

// heldOnT2 says what holds t2's copy of a: its row and the jobs of the file.
func (b *bench) heldOnT2() string {
	b.t.Helper()
	return b.text("SELECT COALESCE((SELECT state FROM copies WHERE disk_id = 't2'), 'no row') || ', jobs: ' || " +
		"COALESCE((SELECT group_concat(kind || ' to ' || dst_disk || ' ' || COALESCE(payload, ''), '; ') FROM jobs), 'none')")
}

// Flaw 64 of conformance/models/README.md, the model Modes's trace (FlawModesRefreshWritten) in the code: a file in
// manual mode, at its level, both copies verified. The user writes into one copy: the pass makes the other stale and
// sends it to the trash, its row staying as a pending copy with a refresh job (catalog.refreshStale), which specs.md
// §12.3 and §15.4 say runs whatever the mode. The user writes again before that refresh has run, the battery holding
// it here as a source that changed under it would: the modification takes every queued job of the file, with its
// pending copies (catalog.applyModified), and the plan, the file held for atoll replicate (solver.create: f.Hold),
// never makes that copy again. The file stays a copy short, its level lost, until atoll replicate.
func TestFlaw64ARefreshTakenByASecondWriteIsNeverMadeInManualMode(t *testing.T) {
	b := twiceWritten(t, "[defaults]\nmode = \"manual\"\n", false)
	if b.exists("t2", "media/a") && b.read("t2", "a") == "version three" {
		return
	}
	t.Errorf("t2's copy, to be refreshed whatever the mode, is never made again: on t2, a %v, its row %s",
		b.exists("t2", "media/a"), b.heldOnT2())
}

// Flaw 64 in scheduled mode (FlawModesRefreshWindow): the same, the replication window closed. The refresh taken by
// the second write, the plan makes the copy again as any other, which waits for the window, though a stale copy's
// refresh waits for none (specs.md §12.3: "Refreshing stale copies ignores the mode and runs as soon as possible").
func TestFlaw64BRefreshTakenByASecondWriteWaitsForTheWindowInScheduledMode(t *testing.T) {
	b := twiceWritten(t, "[defaults]\nsettle = \"0s\"\nmode = \"scheduled\"\n"+windowClosed, true)
	if b.exists("t2", "media/a") && b.read("t2", "a") == "version three" {
		return
	}
	t.Errorf("t2's copy, to be refreshed whatever the window, waits for it: on t2, a %v, its row %s",
		b.exists("t2", "media/a"), b.heldOnT2())
}

// Flaw 64 with a disk away (FlawModesRefreshAway): a file in manual mode, both copies verified; the user writes into
// t1's copy, and t2's goes to the trash, its row a pending copy with its refresh job, which the battery holds. t2 is
// then lost before that refresh has run: the plan cancels a pending copy on a disk away, its job with it, and the file
// held, it makes the copy no more once t2 is back.
func TestFlaw64CRefreshCanceledWhileItsDiskIsAwayIsNeverMadeInManualMode(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nmode = \"manual\"\n", "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(true)
	b.changeAgain("t1", "a", "version 2")
	b.now = b.ctimeOf("t1", "a") + settleNS
	b.passPowered(always(true))
	if got := b.text("SELECT state FROM copies WHERE disk_id = 't2'"); got != "pending" || b.exists("t2", "media/a") {
		t.Fatalf("t2's copy %q, not in the trash pending its refresh", got)
	}
	b.gone[b.dirs["t2"]] = true
	b.passPowered(always(false))
	delete(b.gone, b.dirs["t2"])
	for range 3 {
		b.now += int64(time.Minute)
		b.passPowered(always(false))
	}
	if b.exists("t2", "media/a") && b.read("t2", "a") == "version 2" {
		return
	}
	t.Errorf("t2's copy, to be refreshed whatever the mode, is never made again once t2 is back: on t2, a %v, its row %s",
		b.exists("t2", "media/a"), b.heldOnT2())
}

// Flaw 64 with atoll replicate queuing (FlawModesQueuedWritten): a file in manual mode, one copy; atoll replicate,
// without --now, queues its copy to t2, which the daemon is to run when it is due (specs.md §14.3). The user writes into
// the file before the daemon has run it: the modification takes the job and its pending copy, and the plan, the file
// held, makes no copy: the file waits for atoll replicate again, though it was asked for.
func TestFlaw64DCopyQueuedByReplicateIsTakenByAWriteInManualMode(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nmode = \"manual\"\n", "t1", "t2")
	b.write("t1", "a", "x")
	b.scan(true)
	if items, _ := b.replicate("a", ReplicateOptions{}); len(items) != 1 || items[0].Outcome != OutcomeQueued {
		t.Fatalf("atoll replicate queued %+v", items)
	}
	b.changeAgain("t1", "a", "version 2")
	b.now = b.ctimeOf("t1", "a") + settleNS
	for range 3 {
		b.passPowered(always(false))
		b.now += int64(time.Minute)
	}
	if b.exists("t2", "media/a") && b.read("t2", "a") == "version 2" {
		return
	}
	t.Errorf("the copy atoll replicate queued is never made: on t2, a %v, its row %s", b.exists("t2", "media/a"), b.heldOnT2())
}

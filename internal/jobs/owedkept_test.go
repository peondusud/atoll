package jobs

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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

// owed-kept, the maintainer's remedy of 2026-12-08 for flaw 64 of conformance/models/README.md (FlawModesRefreshWritten
// in the model Modes): a file in manual mode, at its level, both copies verified. The user writes into one copy: the
// pass makes the other stale and sends it to the trash, its row staying as a pending copy with a refresh job
// (catalog.refreshStale), which specs.md §12.3 and §15.4 say runs whatever the mode. The user writes again before that
// refresh has run, the battery holding it here as a source that changed under it would: the modification keeps the
// refresh, its source the copy that changed (catalog.applyModified), which makes t2's copy again, at the last version,
// though the file is held for atoll replicate. It failed so before the remedy: the modification took the job with its
// pending copy, and the plan, the file held, never made that copy again.
func TestARefreshTakenByASecondWriteIsMadeInManualMode(t *testing.T) {
	b := twiceWritten(t, "[defaults]\nmode = \"manual\"\n", false)
	if !b.exists("t2", "media/a") || b.read("t2", "a") != "version three" {
		t.Errorf("t2's copy, to be refreshed whatever the mode, is not made again: on t2, a %v, its row %s",
			b.exists("t2", "media/a"), b.heldOnT2())
	}
}

// owed-kept in scheduled mode (FlawModesRefreshWindow): the same, the replication window closed. The refresh kept by
// the second write runs at once, as a stale copy's refresh waits for no window (specs.md §12.3: "Refreshing stale copies
// ignores the mode and runs as soon as possible"). It failed so before the remedy: the refresh taken, the plan made the
// copy again as any other, which waited for the window.
func TestARefreshTakenByASecondWriteRunsWhateverTheWindowInScheduledMode(t *testing.T) {
	b := twiceWritten(t, "[defaults]\nsettle = \"0s\"\nmode = \"scheduled\"\n"+windowClosed, true)
	if !b.exists("t2", "media/a") || b.read("t2", "a") != "version three" {
		t.Errorf("t2's copy, to be refreshed whatever the window, waits for it: on t2, a %v, its row %s",
			b.exists("t2", "media/a"), b.heldOnT2())
	}
}

// owed-kept with a disk away (FlawModesRefreshAway): a file in manual mode, both copies verified; the user writes into
// t1's copy, and t2's goes to the trash, its row a pending copy with its refresh job, which the battery holds. t2 is
// then lost before that refresh has run: the plan keeps the refresh, owed to t2 (solver.Copy.Owed), which waits for it
// and runs once t2 is back. It failed so before the remedy: the plan canceled a pending copy on a disk away, its job
// with it, and the file held, made the copy no more once t2 was back.
func TestARefreshWhoseDiskIsAwayWaitsForItInManualMode(t *testing.T) {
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
	if !b.exists("t2", "media/a") || b.read("t2", "a") != "version 2" {
		t.Errorf("t2's copy, to be refreshed whatever the mode, is not made again once t2 is back: on t2, a %v, its row %s",
			b.exists("t2", "media/a"), b.heldOnT2())
	}
}

// owed-kept with atoll replicate queuing (FlawModesQueuedWritten): a file in manual mode, one copy; atoll replicate,
// without --now, queues its copy to t2, which the daemon is to run when it is due (specs.md §14.3). The user writes into
// the file before the daemon has run it: the modification keeps the job and its pending copy, its source the copy that
// changed, and the daemon makes the copy at the last version. It failed so before the remedy: the modification took the
// job and its pending copy, and the plan, the file held, made no copy, the file waiting for atoll replicate again.
func TestACopyQueuedByReplicateIsMadeAfterAWriteInManualMode(t *testing.T) {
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
	if !b.exists("t2", "media/a") || b.read("t2", "a") != "version 2" {
		t.Errorf("the copy atoll replicate queued is not made: on t2, a %v, its row %s", b.exists("t2", "media/a"), b.heldOnT2())
	}
}

// owed-kept with a disk away, atoll replicate queuing: a file in manual mode, one copy; atoll replicate, without --now,
// queues its copy to t2, which is then lost before the daemon has run it. The pass keeps the pending copy, owed to t2,
// and so does atoll replicate run again meanwhile, whose own plan releases the file: the copy is owed to its disk for
// the file's mode, not only while the daemon holds it (Modes.tla, away). The daemon makes it once t2 is back.
func TestACopyQueuedByReplicateWaitsForItsDiskAwayInManualMode(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nmode = \"manual\"\n", "t1", "t2")
	b.write("t1", "a", "x")
	b.scan(true)
	if items, _ := b.replicate("a", ReplicateOptions{}); len(items) != 1 || items[0].Outcome != OutcomeQueued {
		t.Fatalf("atoll replicate queued %+v", items)
	}
	b.gone[b.dirs["t2"]] = true
	b.passPowered(always(false))
	items, err := b.replicate("a", ReplicateOptions{})
	if got := b.heldOnT2(); got != "pending, jobs: replicate to t2 " {
		t.Fatalf("t2 away, atoll replicate gave %+v, %v: t2's copy %s", items, err, got)
	}
	delete(b.gone, b.dirs["t2"])
	for range 3 {
		b.now += int64(time.Minute)
		b.passPowered(always(false))
	}
	if !b.exists("t2", "media/a") || b.read("t2", "a") != "x" {
		t.Errorf("the copy atoll replicate queued is not made once t2 is back: on t2, a %v, its row %s", b.exists("t2", "media/a"), b.heldOnT2())
	}
}

// owed-kept keeps a pending copy's job across a modification, never the part an earlier try of it made, nor that part's
// chunk hashes: they are of the version before, and a resume trusts them, reading the source only from the first chunk
// missing or wrong (specs.md §14). A file in manual mode, of three chunks, whose copy to t2 stopped once its part held
// them all; the user writes a new version, of another size, which a pass decides with nothing read, so that no hash of
// the file tells the versions apart. The job, kept, makes t2's copy of the new version from nothing: resumed, it made it
// of the version before, or of both.
func TestAJobKeptByAModificationMakesItsCopyAgainFromNothing(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nmode = \"manual\"\n", "t1", "t2")
	before := bytes.Repeat([]byte("0123456789abcdef"), (2*4<<20)/16)
	if err := os.WriteFile(filepath.Join(b.dirs["t1"], "media", "a"), before, 0o644); err != nil {
		t.Fatal(err)
	}
	b.scan(true)
	b.replicateStopping("a", "copied")
	after := bytes.Repeat([]byte("fedcba9876543210"), (3*4<<20)/16)
	b.changeAgain("t1", "a", string(after))
	b.now = b.ctimeOf("t1", "a") + settleNS
	for range 3 {
		b.passPowered(always(false))
		b.now += int64(time.Minute)
	}
	data, err := os.ReadFile(filepath.Join(b.dirs["t2"], "media", "a"))
	if err != nil || !bytes.Equal(data, after) {
		t.Errorf("t2's copy is not the version after: %d bytes, %v; its row %s", len(data), err, b.heldOnT2())
	}
	if got := b.text("SELECT state FROM copies WHERE disk_id = 't2'"); got != "ok" {
		t.Errorf("t2's copy %q", got)
	}
}

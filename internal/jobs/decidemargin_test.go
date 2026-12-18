package jobs

import "testing"

// disksOf gives the disks of the copies of the file at a path, in order.
func (b *bench) disksOf(path string) string {
	b.t.Helper()
	return b.text("SELECT coalesce(group_concat(disk_id, ', '), '') FROM (SELECT c.disk_id FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST(? AS BLOB) ORDER BY c.disk_id)", path)
}

// tookTwoNames makes a pool where a.mkv's copies took two names, b.mkv on t1, free, and c.mkv on t2, which h's copy on
// t1 holds, and lets the passes decide it.
func tookTwoNames(t *testing.T) *bench {
	t.Helper()
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "D/a.mkv", "a")
	b.write("t2", "D/a.mkv", "a")
	b.write("t1", "D/c.mkv", "h")
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t1", "D/a.mkv", "D/b.mkv")
	b.rename("t2", "D/a.mkv", "D/c.mkv")
	b.passes(2)
	return b
}

// A file whose copies took two names, one free and one another file holds, takes the free one; the copy at the name
// another file holds stays a copy of it, waiting as path-taken, never a file of its own there, nor one of the file
// that holds that name: every target of a file is looked at, past one nothing holds (decidePage; specs.md §15.12).
func TestAFileWhoseCopiesTookTwoNamesLeavesTheOneAnotherFileHolds(t *testing.T) {
	b := tookTwoNames(t)
	if got, want := b.filesOf(), "D/b.mkv, D/c.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if onB, onC := b.disksOf("D/b.mkv"), b.disksOf("D/c.mkv"); onB != "t1, t2" || onC != "t1" {
		t.Errorf("D/b.mkv has copies on %q and D/c.mkv on %q", onB, onC)
	}
}

// A copy waiting at a name another file holds that a user brings to its file's name catches up with it: its row no
// longer says where it waited, and the copy that sat there all along is cleared, with nothing to clear from
// (applyDecisions; specs.md §15.12).
func TestACopyWaitingAtATakenNameCatchesUpWithItsFile(t *testing.T) {
	b := tookTwoNames(t)
	b.rename("t2", "D/c.mkv", "D/b.mkv")
	b.passes(2)
	if got, want := b.filesOf(), "D/b.mkv, D/c.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if onB, onC := b.disksOf("D/b.mkv"), b.disksOf("D/c.mkv"); onB != "t1, t2" || onC != "t1" {
		t.Errorf("D/b.mkv has copies on %q and D/c.mkv on %q", onB, onC)
	}
	if n := b.count("SELECT count(*) FROM copies WHERE old_lpath IS NOT NULL OR gone_ns IS NOT NULL"); n != 0 {
		t.Errorf("%d copies still wait", n)
	}
}

// A copy waiting at a name another file holds that a user deletes there goes from its file with a warning, never as a
// deletion the guard counts: its row says it sits at another name than its file's, which nothing deleted, and the file
// keeps its other copy (dropEvents; specs.md §15.6, §15.12).
func TestACopyWaitingAtATakenNameDeletedThereCountsNoDeletion(t *testing.T) {
	b := tookTwoNames(t)
	b.remove("t2", "D/c.mkv")
	b.passes(2)
	if got, want := b.filesOf(), "D/b.mkv, D/c.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if on := b.disksOf("D/b.mkv"); on != "t1" || !b.exists("t1", "media/D/b.mkv") {
		t.Errorf("D/b.mkv has copies on %q", on)
	}
	gone, kept := b.count("SELECT count(*) FROM events WHERE kind = 'copy-gone'"), b.count("SELECT count(*) FROM events WHERE kind = 'copy-kept'")
	if gone != 0 || kept != 1 {
		t.Errorf("%d copy-gone and %d copy-kept", gone, kept)
	}
}

// A file whose copies took two names, one a file of the same page holds and does not leave yet, the other one another
// file holds, waits as path-taken for both, and takes the first once its holder left: every target is looked at, past
// one of the page (decidePage; specs.md §15.12). g's copy leaves b.mkv a pass after a's copies took their names.
func TestAFileWhoseCopiesTookTwoNamesWaitsForBothHolders(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "D/a.mkv", "a")
	b.write("t2", "D/a.mkv", "a")
	b.write("t2", "D/b.mkv", "g")
	b.write("t1", "D/c.mkv", "h")
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t1", "D/a.mkv", "D/b.mkv")
	b.rename("t2", "D/a.mkv", "D/c.mkv")
	b.passes(1)
	b.rename("t2", "D/b.mkv", "D/z.mkv")
	b.passes(1)
	if got, want := b.filesOf(), "D/a.mkv, D/b.mkv, D/c.mkv"; got != want {
		t.Errorf("while g leaves, the catalog holds %s, not %s", got, want)
	}
	b.passes(1)
	if got, want := b.filesOf(), "D/b.mkv, D/c.mkv, D/z.mkv"; got != want {
		t.Errorf("once g left, the catalog holds %s, not %s", got, want)
	}
	if onB, onC := b.disksOf("D/b.mkv"), b.disksOf("D/c.mkv"); onB != "t1, t2" || onC != "t1" {
		t.Errorf("D/b.mkv has copies on %q and D/c.mkv on %q", onB, onC)
	}
}

// A copy a user makes at a file's old name on another disk, after its move was found and before the move is decided,
// is a file of its own there, never a copy that follows: the time the file left is the clock of the copy that moved,
// which runs since the look that found it, not the time of each pass (goneSince; specs.md §15.12).
func TestACopyMadeAtTheOldNameSinceAMoveStaysThere(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2", "t3")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t1", "a", "a2")
	b.pass()
	b.now += 20_000_000_000
	b.write("t3", "a", "x")
	for range 2 {
		b.pass()
		b.now += 20_000_000_000
	}
	if got, want := b.filesOf(), "a, a2"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if a, a2 := b.disksOf("a"), b.disksOf("a2"); a != "t3" || a2 != "t1, t2" || !b.exists("t3", "media/a") {
		t.Errorf("a has copies on %q and a2 on %q", a, a2)
	}
}

// A file whose copy a user moved to a name another file holds, its copy before it in the file's order staying, wants
// that name: every copy found moved gives its target, past one that did not move (targetsOf; specs.md §15.12). a.mkv's
// copy on t1 stays, its copy on t2 is moved to b.mkv, which g's copy on t3 holds, with no copy on t2: b.mkv gives way,
// a.mkv's copy on t1 goes to the trash, and the copy moved joins b.mkv, in conflict (specs.md §15.12, Rivals; flaw 99,
// the maintainer's remedy of 2026-12-16). Before that remedy, a.mkv waited, path-taken, for good.
func TestAFileWhoseLaterCopyTookANameAnotherFileHoldsJoinsIt(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2", "t3")
	b.write("t1", "D/a.mkv", "a")
	b.write("t2", "D/a.mkv", "a")
	b.write("t3", "D/b.mkv", "g")
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t2", "D/a.mkv", "D/b.mkv")
	b.passes(3)
	if got, want := b.filesOf(), "D/b.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if onB, state := b.disksOf("D/b.mkv"), b.text("SELECT state FROM files"); onB != "t2, t3" || state != "conflict" {
		t.Errorf("D/b.mkv has copies on %q, %s", onB, state)
	}
	if b.read("t2", "D/b.mkv") != "a" || b.read("t3", "D/b.mkv") != "g" || b.exists("t1", "media/D/a.mkv") {
		t.Error("each version is not where it should be")
	}
}

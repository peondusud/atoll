package jobs

import (
	"testing"
	"time"
)

// Observation 3 of 2026-12-05, fixed on 2026-12-06 with the maintainer's remedy, stays-by-file (specs.md §15.12).
// Shows/D holds e1.mkv and x.mkv on t1 and t2; a user renames t2's folder to Shows/E, then removes Shows/E/x.mkv there
// and writes a new x.mkv at Shows/D, its old place. t2's x, replaced, holds the folder as a copy found at its path
// does, so that each file follows by its own decision: e1.mkv to Shows/E on t1 too, and the user's new x stays at
// Shows/D, copied to t1 over the old one. Before, a copy replaced held nothing back (cannotLeave): the folder's job
// took t1's whole Shows/D to Shows/E, x.mkv with it, and the next passes read that copy, put there by Atoll's own job,
// as the file's move, and took the user's new x.mkv to Shows/E on t2 too.
func TestAFileMadeAnewAtTheOldNameOfAFolderRenamedStaysThere(t *testing.T) {
	b := newBench(t, "t1", "t2")
	// The change times are the machine's: the clock goes past them, so that a change settles.
	b.now = time.Now().UnixNano()
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/e1.mkv", "the episode")
		b.write(id, "Shows/D/x.mkv", "x")
	}
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t2", "Shows/D", "Shows/E")
	b.remove("t2", "Shows/E/x.mkv")
	b.write("t2", "Shows/D/x.mkv", "x, made anew")
	for range 6 {
		b.pass()
		b.now += 600_000_000_000
	}
	if got, want := b.filesOf(), "Shows/D/x.mkv, Shows/E/e1.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/D/x.mkv") || b.read(id, "Shows/D/x.mkv") != "x, made anew" {
			t.Errorf("%s does not hold the user's new x at Shows/D/x.mkv: %s", id, b.tree(id, "media", 0))
		}
	}
}

// A copy replaced on a disk the folder was not renamed on holds nothing there: the folder's job takes it along, its
// new content with it, as the rule above concerns only the disk the user renamed the folder on (cannotLeave). Shows/D
// holds e1.mkv and x.mkv on t1 and t2; a user renames t1's folder to Shows/E and saves x.mkv anew at Shows/D on t2.
func TestACopySavedAnewBelowAFolderRenamedOnAnotherDiskFollowsIt(t *testing.T) {
	b := newBench(t, "t1", "t2")
	// The change times are the machine's: the clock goes past them, so that a change settles.
	b.now = time.Now().UnixNano()
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/e1.mkv", "the episode")
		b.write(id, "Shows/D/x.mkv", "x")
	}
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t1", "Shows/D", "Shows/E")
	b.remove("t2", "Shows/D/x.mkv")
	b.write("t2", "Shows/D/x.mkv", "x, saved anew")
	for range 6 {
		b.pass()
		b.now += 600_000_000_000
	}
	if got, want := b.filesOf(), "Shows/E/e1.mkv, Shows/E/x.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/E/x.mkv") || b.read(id, "Shows/E/x.mkv") != "x, saved anew" {
			t.Errorf("%s does not hold the user's new x at Shows/E/x.mkv: %s", id, b.tree(id, "media", 0))
		}
	}
}

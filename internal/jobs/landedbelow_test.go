package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// While a folder renamed on a disk waits for one of that disk's own copies below its old name, a copy of that disk
// that moves below the old name waits with it rather than land there at once: otherwise the next look would read a
// file at home below the old name, so no folder renamed at all, and what only other disks hold below that name would
// stay in the folder made new there (specs.md §15.12; the maintainer's remedy for the third flaw candidate of
// 2026-12-04, TODO.md).
//
// On t1, Shows/D goes to Shows/E, its s.mkv is deleted, a deletion t1's guard holds, and Other/x.mkv moves to a new
// Shows/D/x.mkv. The folder waits for the guard's answer on s, and x waits with it; once the guard is answered, s goes,
// the folder is worked out, f, which t2 alone holds below Shows/D, follows it to Shows/E, and x lands below Shows/D.
func TestACopyMovedBelowAFolderHeldForTheGuardWaitsWithIt(t *testing.T) {
	b := newBenchWith(t, "files = 0\n[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t1", "Shows/D/s.mkv", "the special")
	b.write("t1", "Other/x.mkv", "x")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/s.mkv", "the special")
	b.write("t2", "Shows/D/f.mkv", "the film")
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t1", "Shows/D", "Shows/E")
	b.remove("t1", "Shows/E/s.mkv")
	b.mkdir("t1", "Shows/D")
	b.rename("t1", "Other/x.mkv", "Shows/D/x.mkv")
	b.passes(2)
	if _, err := catalog.ConfirmGuard(t.Context(), b.db, "t1", b.now, nil); err != nil {
		t.Fatal(err)
	}
	b.passes(4)
	landedFolderFollows(t, b)
}

// The same with no guard: x, moved on t1 a pass before the folder's rename, has its clock run first, and waits while
// the folder waits for e1's own clock on t1 (specs.md §15.12).
func TestACopyMovedBelowAFolderThatWaitsForAClockWaitsWithIt(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t1", "Other/x.mkv", "x")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/f.mkv", "the film")
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t1", "Other/x.mkv", "Other/x2.mkv")
	b.passes(1)
	b.rename("t1", "Shows/D", "Shows/E")
	b.mkdir("t1", "Shows/D")
	b.rename("t1", "Other/x2.mkv", "Shows/D/x.mkv")
	b.passes(6)
	landedFolderFollows(t, b)
}

// landedFolderFollows checks that t2's file below Shows/D followed the folder to Shows/E, and that x stayed below the
// new Shows/D on t1, where its user put it.
func landedFolderFollows(t *testing.T, b *bench) {
	t.Helper()
	if !b.exists("t2", "media/Shows/E/f.mkv") || b.exists("t2", "media/Shows/D/f.mkv") {
		t.Error("t2's f.mkv did not follow the folder to Shows/E")
	}
	if !b.exists("t1", "media/Shows/D/x.mkv") || b.exists("t1", "media/Shows/E/x.mkv") {
		t.Error("t1's x.mkv left the folder its user moved it to")
	}
	files := b.filesOf()
	for _, want := range []string{"Shows/D/x.mkv", "Shows/E/e1.mkv", "Shows/E/f.mkv"} {
		if b.count("SELECT count(*) FROM files WHERE lpath = CAST(? AS BLOB)", want) != 1 {
			t.Errorf("the catalog holds %s, without %s", files, want)
		}
	}
	if b.count("SELECT count(*) FROM files WHERE lpath = CAST('Shows/D/f.mkv' AS BLOB)") != 0 {
		t.Errorf("the catalog holds %s: f.mkv stayed at the folder's old name", files)
	}
}

package jobs

import (
	"fmt"
	"slices"
	"testing"
)

// filesOf gives the catalog's files, in byte order.
func (b *bench) filesOf() string {
	b.t.Helper()
	return b.text("SELECT coalesce(group_concat(CAST(lpath AS TEXT), ', '), '') FROM (SELECT lpath FROM files ORDER BY lpath)")
}

// corruptAll marks a file corrupt, its copies found so: a file that holds its name, giving way to no copy another file
// moved there (specs.md §15.12, Rivals).
func (b *bench) corruptAll(path string) {
	b.t.Helper()
	id := b.fileID(path)
	b.exec("UPDATE copies SET state = 'corrupt' WHERE file_id = ?", id)
	b.exec("UPDATE files SET state = 'corrupt' WHERE id = ?", id)
}

// A copy moved to a name below the old name of a folder renamed on its disk, while that folder waits for a clock of a
// copy below it on another disk, waits with it, as it would otherwise take that name before the folder's copies leave
// it; it goes once the folder no longer waits (readHeld, holdLanding; specs.md §15.12). On t1, Shows/D goes to Shows/E,
// and Other/x.mkv to a new Shows/D/x.mkv; then t2's own file below Shows/D is renamed there, its clock running at the
// pass that finds t1's moves due, and empty folders are renamed on t1, before and after Shows/D, which hold nothing back.
func TestACopyMovedBelowTheOldNameOfAFolderThatWaitsWaitsWithIt(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/f2.mkv", "the other episode")
	b.write("t1", "Other/x.mkv", "x")
	b.write("t1", "Films/a.mkv", "a")
	b.mkdir("t1", "Films/A")
	b.mkdir("t1", "Zed/A")
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t1", "Shows/D", "Shows/E")
	b.mkdir("t1", "Shows/D")
	b.rename("t1", "Other/x.mkv", "Shows/D/x.mkv")
	b.passes(1)
	b.rename("t2", "Shows/D/f2.mkv", "Shows/D/f3.mkv")
	b.rename("t1", "Films/A", "Films/B")
	b.rename("t1", "Zed/A", "Zed/B")
	b.passes(1)
	if got, want := b.filesOf(), "Films/a.mkv, Other/x.mkv, Shows/D/f2.mkv, Shows/E/e1.mkv"; got != want {
		t.Errorf("while the folder waits, the catalog holds %s, not %s", got, want)
	}
	// A copy that moves elsewhere on t1, found as the pass takes x in, holds nothing back.
	b.rename("t1", "Films/a.mkv", "Films/b.mkv")
	b.passes(1)
	if got, want := b.filesOf(), "Films/a.mkv, Shows/D/f3.mkv, Shows/D/x.mkv, Shows/E/e1.mkv"; got != want {
		t.Errorf("once it no longer waits, the catalog holds %s, not %s", got, want)
	}
	// The same pass decides the folder's rename: x, which it took in below the old name, never sat in the folder
	// renamed, and holds it back for nothing (cannotLeave).
	if got := b.text("SELECT coalesce(group_concat(CAST(lpath AS TEXT), ', '), '') FROM (SELECT lpath FROM entries WHERE disk_id = 't1' AND lpath >= CAST('Shows' AS BLOB) AND lpath < CAST('Shows0' AS BLOB) ORDER BY lpath)"); got != "Shows, Shows/E" {
		t.Errorf("t1's entries are %s: the folder's rename waits", got)
	}
}

// A folder renamed on its disk goes past a copy that moved out of it to a name another file holds, which no pass can
// take from there and so holds it back for nothing: t2's folder follows (cannotLeave; specs.md §15.12). The file holding
// that name is corrupt, its one copy found so, so that it cannot give way (flaw 99; one in conflict gives way since
// flaw 157).
func TestAFolderRenamedGoesPastACopyStuckOutOfIt(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t1", "Shows/D/s.mkv", "the first s")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Other/s.mkv", "another s, longer")
	b.scan(true)
	b.corruptAll("Other/s.mkv")
	b.now += 60_000_000_000
	b.rename("t1", "Shows/D", "Shows/E")
	b.mkdir("t1", "Other")
	b.rename("t1", "Shows/E/s.mkv", "Other/s.mkv")
	b.passes(2)
	if got, want := b.filesOf(), "Other/s.mkv, Shows/D/s.mkv, Shows/E/e1.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if b.exists("t2", "media/Shows/D") || !b.exists("t2", "media/Shows/E/e1.mkv") {
		t.Error("t2's folder did not follow")
	}
}

// An empty folder renamed on its disk, into which a copy then moved from elsewhere, says nothing of what another disk
// holds below its old name: t2's file stays where it is (isRealRename; specs.md §15.10, §15.12).
func TestAnEmptyFolderRenamedThatACopyMovedIntoMovesNothingElsewhere(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.mkdir("t1", "Shows/D")
	b.write("t1", "Other/x.mkv", "x")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t1", "Shows/D", "Shows/E")
	b.rename("t1", "Other/x.mkv", "Shows/E/x.mkv")
	b.passes(3)
	if got, want := b.filesOf(), "Shows/D/e1.mkv, Shows/E/x.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if !b.exists("t2", "media/Shows/D/e1.mkv") || b.exists("t2", "media/Shows/E") {
		t.Error("t2's file left Shows/D")
	}
}

// A folder renamed on its disk gives each file below it that only other disks hold its new path, past the first page
// of the catalog's files (follow; specs.md §15.12): 1,001 files of t2 alone below Shows/D, with a page of 1,000.
func TestAFolderRenamedCarriesEveryPageOfItsFiles(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	for i := range 1001 {
		b.write("t2", fmt.Sprintf("Shows/D/f%04d.mkv", i), "a file")
	}
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t1", "Shows/D", "Shows/E")
	b.passes(2)
	below := "SELECT count(*) FROM files WHERE lpath >= CAST(? AS BLOB) AND lpath < CAST(? AS BLOB)"
	if d, e := b.count(below, "Shows/D/", "Shows/D0"), b.count(below, "Shows/E/", "Shows/E0"); d != 0 || e != 1002 {
		t.Errorf("the catalog holds %d files below Shows/D and %d below Shows/E", d, e)
	}
}

// A folder renamed on its disk gives its new path to a file below it that only other disks hold past one whose copy
// moved there, which was decided already on what that copy did (followers; specs.md §15.12).
func TestAFolderRenamedCarriesAFilePastOneThatMoved(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/b.mkv", "b")
	b.write("t2", "Shows/D/c.mkv", "c")
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t1", "Shows/D", "Shows/E")
	b.rename("t2", "Shows/D/b.mkv", "Shows/D/a.mkv")
	b.passes(2)
	if got, want := b.filesOf(), "Shows/D/a.mkv, Shows/E/c.mkv, Shows/E/e1.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
}

// A folder renamed on its disk waits for a copy of another disk that moved below it, whose clock still runs, past a
// file below it after that one, which would follow at once: the folder's operation would carry the moved copy, and its
// file would read as two (followers; specs.md §15.12). t2's b.mkv is renamed to a.mkv a pass after t1's folder.
func TestAFolderRenamedWaitsForAMoveBelowItPastAFileThatWouldFollow(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/b.mkv", "b")
	b.write("t2", "Shows/D/c.mkv", "c")
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t1", "Shows/D", "Shows/E")
	b.passes(1)
	b.rename("t2", "Shows/D/b.mkv", "Shows/D/a.mkv")
	b.passes(1)
	if got, want := b.filesOf(), "Shows/D/b.mkv, Shows/D/c.mkv, Shows/E/e1.mkv"; got != want {
		t.Errorf("while b's clock runs, the catalog holds %s, not %s", got, want)
	}
	b.passes(1)
	if got, want := b.filesOf(), "Shows/D/a.mkv, Shows/E/c.mkv, Shows/E/e1.mkv"; got != want {
		t.Errorf("once it is due, the catalog holds %s, not %s", got, want)
	}
}

// A dry run carries a folder renamed on its disk past a copy below it found back on another disk, whose deletion the
// guard held, as its row still says: what the guard holds is gone, and that copy is there. Only a copy of a disk not
// looked at, which says nothing, holds the folder for the guard (followers; specs.md §15.6, §15.12).
func TestADryRunCarriesAFolderPastACopyFoundBackThatTheGuardHeld(t *testing.T) {
	b := newBenchWith(t, "files = 0\n[defaults]\nreplicas = 0\n", "t1", "t2", "t3")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	for _, id := range []string{"t2", "t3"} {
		b.write(id, "Shows/D/g.mkv", "g")
		b.write(id, "Other/h.mkv", "h")
	}
	b.scan(true)
	b.now += 60_000_000_000
	b.remove("t2", "Shows/D/g.mkv")
	b.remove("t2", "Other/h.mkv")
	b.passes(2)
	b.write("t2", "Shows/D/g.mkv", "g")
	b.rename("t1", "Shows/D", "Shows/E")
	dry, err := Run(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	if !dry.Held {
		t.Fatal("the guard of t2 no longer holds h")
	}
	for _, id := range []string{"t2", "t3"} {
		if !slices.ContainsFunc(dry.Operations, func(o Operation) bool {
			return o.Disk == id && o.Kind == KindFolder && o.Path == "Shows/D" && o.To == "Shows/E"
		}) {
			t.Errorf("the dry run renames no folder on %s: %+v", id, dry.Operations)
		}
	}
	if !slices.Contains(dry.Decisions, Decision{Path: "Shows/D/g.mkv", Kind: "renamed", To: "Shows/E/g.mkv"}) {
		t.Errorf("g does not follow: %+v", dry.Decisions)
	}
}

// A folder renamed on its disk goes past a copy that moved out of it to a name another file holds while its file took
// a new name from another disk: that copy waits where it was, as pending, and no pass takes it from there; t1's folder
// follows (noteStuck, cannotLeave; specs.md §15.12). On t2, Shows/D goes to Shows/E and s.mkv to Other/s.mkv, which t1's
// own file holds; on t1, s.mkv is renamed to s2.mkv.
func TestAFolderRenamedGoesPastAPendingCopyOfARenamedFile(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.write("t1", "Shows/D/s.mkv", "s")
	b.write("t2", "Shows/D/s.mkv", "s")
	b.write("t1", "Other/s.mkv", "another s, longer")
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t2", "Shows/D", "Shows/E")
	b.mkdir("t2", "Other")
	b.rename("t2", "Shows/E/s.mkv", "Other/s.mkv")
	b.rename("t1", "Shows/D/s.mkv", "Shows/D/s2.mkv")
	b.passes(4)
	if got, want := b.filesOf(), "Other/s.mkv, Shows/E/e1.mkv, Shows/E/s2.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if b.exists("t1", "media/Shows/D") || !b.exists("t1", "media/Shows/E/s2.mkv") {
		t.Error("t1's folder did not follow")
	}
}

// A folder renamed on its disk goes past a copy that moved below its old name from elsewhere, and went its own way
// there, a file of its own, while its file took another name from another disk: it never sat in the folder renamed, as
// a copy decided in from elsewhere, not one that waits where it was; t1's folder follows (noteStuck, cannotLeave;
// specs.md §15.12). On t2, Shows/D goes to Shows/E, and Other/y.mkv to a new Shows/D/y.mkv; on t1, y.mkv is renamed to
// y2.mkv.
func TestAFolderRenamedGoesPastACopyThatWentItsOwnWayBelowItsOldName(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.write("t1", "Shows/D/k.mkv", "k on t1 alone")
	b.write("t1", "Other/y.mkv", "y")
	b.write("t2", "Other/y.mkv", "y")
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t2", "Shows/D", "Shows/E")
	b.mkdir("t2", "Shows/D")
	b.rename("t2", "Other/y.mkv", "Shows/D/y.mkv")
	b.rename("t1", "Other/y.mkv", "Other/y2.mkv")
	b.passes(2)
	if got, want := b.filesOf(), "Other/y2.mkv, Shows/D/y.mkv, Shows/E/e1.mkv, Shows/E/k.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if b.exists("t1", "media/Shows/D/k.mkv") || !b.exists("t1", "media/Shows/E/k.mkv") {
		t.Error("t1's folder did not follow")
	}
}

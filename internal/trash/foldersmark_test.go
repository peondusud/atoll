package trash

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// movesJournaled gives the journal's moves to the trash, in its order, each with its state.
func (b *bench) movesJournaled() string {
	b.t.Helper()
	return b.text("SELECT coalesce(group_concat(disk_id || ' ' || CAST(path AS TEXT) || ' ' || state, ', '), '') FROM (SELECT disk_id, path, state FROM ops WHERE kind = 'trash' ORDER BY id)")
}

// foldersRemoved gives the journal's removals of folders, in its order, each with its state.
func (b *bench) foldersRemoved() string {
	b.t.Helper()
	return b.text("SELECT coalesce(group_concat(disk_id || ' ' || CAST(path AS TEXT) || ' ' || state, ', '), '') FROM (SELECT disk_id, path, state FROM ops WHERE kind = 'rmdir' ORDER BY id)")
}

// tidiedThrough gives the last operation whose folders a run recorded as looked at.
func (b *bench) tidiedThrough() int64 {
	b.t.Helper()
	through, err := catalog.FoldersTidiedThrough(b.t.Context(), b.db)
	if err != nil {
		b.t.Fatal(err)
	}
	return through
}

// sentBeside sends a disk's copy of a file to the trash as another process does beside a run, Atoll's own view for
// one (specs.md §21.2): journaled, moved and done, with no look at the folder it left.
func (b *bench) sentBeside(disk, logical string) {
	b.t.Helper()
	other, err := Open(b.t.Context(), b.db, b.config, b, true)
	if err != nil {
		b.t.Fatal(err)
	}
	defer other.Close()
	f, err := catalog.FileAt(b.t.Context(), b.db, logical)
	if err != nil || f == nil {
		b.t.Fatalf("the file %s: %v", logical, err)
	}
	for i := range f.Copies {
		if f.Copies[i].Disk != disk {
			continue
		}
		outcome, _, err := other.send(b.t.Context(), f, &f.Copies[i], catalog.ReasonSurplus)
		if err != nil || outcome != OutcomeTrashed {
			b.t.Fatalf("the copy of %s on %s: %q, %v", logical, disk, outcome, err)
		}
		return
	}
	b.t.Fatalf("no copy of %s on %s", logical, disk)
}

// failSyncsOnceMoved makes every sync of t3 fail once the copy of a name is moved to its trash, and until healed.
func (b *bench) failSyncsOnceMoved(name string) {
	moved := false
	b.fail[b.dirs["t3"]] = func(call, n string) error {
		moved = moved || (call == "rename" && n == name)
		if moved && call == "sync" {
			return syscall.EIO
		}
		return nil
	}
}

// A folder Atoll made goes once a reprise finished the move that emptied it. The run that left that move planned, its
// disk lost at the sync after it, records the folders as looked at below that operation only, so that the run whose
// reprise finishes it reads it from the journal and looks at its folder (specs.md §17.5; the maintainer's remedy of
// 2026-12-10, flaw 74 of conformance/models/README.md: before, the run recorded the last operation there was, the
// planned one, and the folder stayed for good, empty).
func TestAFolderGoesOnceAReprisFinishedTheMoveThatEmptiedIt(t *testing.T) {
	b := newBench(t)
	b.addFiles("d/z")
	b.own("t3", "d")
	// The copy of a goes to the trash of t3; then that of d/z is moved there, and every sync of t3 fails from then on.
	b.failSyncsOnceMoved("z")
	_, summary := b.prune()
	if got := b.movesJournaled(); !summary.DiskLost || got != "t3 a done, t3 d/z planned" || b.there("t3", "d/z") {
		t.Fatalf("lost: %v, the journal: %q, the copy at its path: %v; want a move made and left planned on a disk lost after it",
			summary.DiskLost, got, b.there("t3", "d/z"))
	}
	if got := b.tidiedThrough(); got != 1 {
		t.Errorf("the folders are recorded as looked at through the operation %d, want 1, the last below the one left planned", got)
	}
	// The disk is back: the reprise finishes the move, and the same run looks at the folder it left.
	delete(b.fail, b.dirs["t3"])
	b.prune()
	if got := b.movesJournaled(); got != "t3 a done, t3 d/z done" {
		t.Fatalf("after the reprise, the journal: %q", got)
	}
	if got := b.foldersRemoved(); b.there("t3", "d") || got != "t3 d done" {
		t.Errorf("the folder Atoll made is there: %v, the removals journaled: %q; want it gone once the reprise finished the move that emptied it",
			b.there("t3", "d"), got)
	}
	if got := b.tidiedThrough(); got < 2 {
		t.Errorf("the folders are recorded as looked at through the operation %d, want the move's at least", got)
	}
}

// An operation left planned on a disk that stays away holds the record where it is: every run reads the journal from
// below it, the folders of the operations done since looked at again, and nothing is removed twice (specs.md §17.5).
func TestAMoveLeftPlannedHoldsTheRecordOfTheFoldersLookedAt(t *testing.T) {
	b := newBench(t)
	b.addFiles("d/z", "e/y")
	b.own("t3", "d")
	b.own("t2", "e")
	b.failSyncsOnceMoved("z")
	b.prune()
	if got := b.movesJournaled(); got != "t3 a done, t3 d/z planned" {
		t.Fatalf("the journal: %q", got)
	}
	// t3 stays away: the copy of e/y on t2 goes to its trash meanwhile, by another process, then a run looks.
	b.sentBeside("t2", "e/y")
	b.prune()
	if got := b.foldersRemoved(); b.there("t2", "e") || got != "t2 e done" {
		t.Fatalf("the folder on t2 there: %v, the removals journaled: %q; want it gone", b.there("t2", "e"), got)
	}
	if got := b.tidiedThrough(); got != 1 {
		t.Errorf("the folders are recorded as looked at through the operation %d, want 1 while the move of d/z is planned", got)
	}
	// The journal is read from there again: the folder on t2, gone, is not removed again.
	b.prune()
	if got := b.foldersRemoved(); got != "t2 e done" {
		t.Errorf("the removals journaled: %q, want the one of e on t2 alone", got)
	}
	if got := b.movesJournaled(); got != "t3 a done, t3 d/z planned, t2 e/y done" {
		t.Errorf("the journal: %q", got)
	}
	// The disk is back: its folder goes, and the record passes every operation.
	delete(b.fail, b.dirs["t3"])
	b.prune()
	if got := b.foldersRemoved(); b.there("t3", "d") || got != "t2 e done, t3 d done" {
		t.Errorf("the folder on t3 there: %v, the removals journaled: %q", b.there("t3", "d"), got)
	}
	if got := b.tidiedThrough(); got < 3 {
		t.Errorf("the folders are recorded as looked at through the operation %d, want the three moves at least", got)
	}
}

// A folder emptied by an operation that another process finished while a run was under way, as Atoll's own view sends
// a copy to the trash beside a pass (specs.md §21.2), is looked at: the run reads the journal again at its look, up to
// the operation it then records, and records none it did not read (specs.md §17.5: before, it recorded the last
// operation there was at its look, and read the journal only when it began, so that such a folder stayed for good).
func TestAFolderEmptiedBesideARunIsLookedAt(t *testing.T) {
	b := newBench(t)
	b.addFiles("d/z")
	b.own("t3", "d")
	run := b.opened()
	b.sentBeside("t3", "d/z")
	if got := b.movesJournaled(); got != "t3 d/z done" || !b.there("t3", "d") {
		t.Fatalf("the journal: %q, the folder there: %v; want the move done and the folder left", got, b.there("t3", "d"))
	}
	if err := run.Finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.prune()
	if got := b.foldersRemoved(); b.there("t3", "d") || got != "t3 d done" {
		t.Errorf("the folder Atoll made is there: %v, the removals journaled: %q, the folders recorded as looked at through the operation %d",
			b.there("t3", "d"), got, b.tidiedThrough())
	}
}

// userFileGone removes a file a user put on a disk, which the catalog never held.
func (b *bench) userFileGone(id, path string) {
	b.t.Helper()
	if err := os.Remove(filepath.Join(b.dirs[id], "media", filepath.FromSlash(path))); err != nil {
		b.t.Fatal(err)
	}
}

// A folder a user emptied stays, at the next run too (specs.md §17.5): a run reads the journal from the record of the
// folders looked at, at its opening and at its look alike, never the operations an earlier run looked at.
func TestAFolderAUserEmptiedStaysAtTheNextRun(t *testing.T) {
	b := newBench(t)
	b.addFiles("d/z")
	b.own("t3", "d")
	// A user's file the catalog does not hold yet keeps the folder when Atoll's copy leaves it.
	b.write("t3", "d/u", "u")
	b.prune()
	if got := b.movesJournaled(); got != "t3 a done, t3 d/z done" || !b.there("t3", "d") {
		t.Fatalf("the journal: %q, the folder there: %v; want the copy gone and the folder kept for the user's file", got, b.there("t3", "d"))
	}
	if got := b.tidiedThrough(); got < 2 {
		t.Fatalf("the folders are recorded as looked at through the operation %d, want the two moves at least", got)
	}
	b.userFileGone("t3", "d/u")
	b.prune()
	if !b.there("t3", "d") {
		t.Error("the folder a user emptied after a run looked at it is gone at the next run")
	}
}

// A run looks once at the folder an operation left: a later look of the same run reads the journal from where the look
// before read it, so that a folder a user emptied meanwhile stays (specs.md §17.5).
func TestALaterLookOfARunReadsTheJournalFromTheLookBefore(t *testing.T) {
	b := newBench(t)
	b.addFiles("d/z")
	b.own("t3", "d")
	b.write("t3", "d/u", "u")
	run := b.opened()
	b.sentBeside("t3", "d/z")
	if err := run.RemoveEmptied(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !b.there("t3", "d") {
		t.Fatal("the folder that holds a user's file is gone")
	}
	b.userFileGone("t3", "d/u")
	if err := run.Finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !b.there("t3", "d") {
		t.Error("the folder a user emptied after the run looked at it is gone at its next look")
	}
}

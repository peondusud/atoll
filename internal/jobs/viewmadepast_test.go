package jobs

import (
	"errors"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// Flaw 44's cases at the old name (conformance/models/README.md), fixed with the maintainer's remedy of 2026-12-05,
// "made-past" (catalog.ViewChainOf, catalog.MadePast, folderUndone, viewMadeAt, view.Resolve; specs.md §21.2): a folder's rename back
// through the view made on t1 alone, t2 missing it, then a folder, a file or a link the view makes at the rename
// back's old name. Shows/D on t1 and t2 with two files; the view renames Shows/D to Shows/E on both disks, then back,
// made on t1 alone (renameBackOnT1); then the view makes something at Shows/E, on t1. What the view made there is its
// own, made for the user after the rename, no undoing of it: the rename back stands, t2 follows it to Shows/D, and
// what the view made stays at Shows/E. Before, a folder made there read as a user's undoing of the rename back, and
// the passes took the files back to Shows/E on both disks; a file made there broke the rename back's chain, and t2,
// given nothing, kept its folder at Shows/E beside the file, two operations of the view never taken in. Nothing was
// lost.
func TestWhatTheViewMakesAtTheOldNameOfARenameBackADiskMissedIsNoUndoing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		later func(t *testing.T, b *bench)
		extra []string // what the catalog holds beside the two files at Shows/D
	}{
		{"a folder made", func(t *testing.T, b *bench) {
			t.Helper()
			if _, err := b.viewOf().Mkdir(t.Context(), "Shows/E", 0o755, viewer); err != nil {
				t.Fatal(err)
			}
		}, nil},
		{"a folder made, and a file in it", func(t *testing.T, b *bench) {
			t.Helper()
			if _, err := b.viewOf().Mkdir(t.Context(), "Shows/E", 0o755, viewer); err != nil {
				t.Fatal(err)
			}
			b.viewWrite(t, "Shows/E/new.mkv", "a new episode")
		}, []string{"Shows/E/new.mkv"}},
		{"a file made", func(t *testing.T, b *bench) {
			t.Helper()
			b.viewWrite(t, "Shows/E", "a file")
		}, []string{"Shows/E"}},
		// A link is an entry, no file: the catalog's files are the folder's two alone.
		{"a symbolic link made", func(t *testing.T, b *bench) {
			t.Helper()
			if _, err := b.viewOf().Symlink(t.Context(), "Shows/E", "e1.mkv", viewer); err != nil {
				t.Fatal(err)
			}
		}, nil},
		// What the view made there, removed again through it, is no undoing either (MadePast, a choice made without the
		// maintainer on 2026-12-05, which he confirmed that day): before, its chain broke there, and the four operations
		// were never taken in.
		{"a folder made and removed", func(t *testing.T, b *bench) {
			t.Helper()
			if _, err := b.viewOf().Mkdir(t.Context(), "Shows/E", 0o755, viewer); err != nil {
				t.Fatal(err)
			}
			if err := b.viewOf().Rmdir(t.Context(), "Shows/E", viewer); err != nil {
				t.Fatal(err)
			}
		}, nil},
		{"a file made and deleted", func(t *testing.T, b *bench) {
			t.Helper()
			b.viewWrite(t, "Shows/E", "a file")
			if err := b.viewOf().Unlink(t.Context(), "Shows/E", viewer); err != nil {
				t.Fatal(err)
			}
		}, nil},
		// What the view renames there puts it there too, and its rename elsewhere takes it away again, by that name (the
		// maintainer's extension of 2026-12-05): before, a folder the view renamed there read as a user's undoing, and
		// the folder's files went into it on both disks, the rename back lost; a file renamed there was presented by
		// the folder at its new name once a pass took it in (view.Resolve), and the rename back was never taken in.
		{"another folder renamed there", func(t *testing.T, b *bench) {
			t.Helper()
			if err := b.viewOf().Rename(t.Context(), "Shows/X", "Shows/E", false, viewer); err != nil {
				t.Fatal(err)
			}
		}, []string{"Shows/E/x.mkv"}},
		{"a file renamed there", func(t *testing.T, b *bench) {
			t.Helper()
			if err := b.viewOf().Rename(t.Context(), "Shows/X/x.mkv", "Shows/E", false, viewer); err != nil {
				t.Fatal(err)
			}
		}, []string{"Shows/E"}},
		{"a folder made and renamed away", func(t *testing.T, b *bench) {
			t.Helper()
			if _, err := b.viewOf().Mkdir(t.Context(), "Shows/E", 0o755, viewer); err != nil {
				t.Fatal(err)
			}
			if err := b.viewOf().Rename(t.Context(), "Shows/E", "Shows/G", false, viewer); err != nil {
				t.Fatal(err)
			}
		}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/D/e1.mkv", "the episode")
				b.write(id, "Shows/D/e2.mkv", "the second episode")
			}
			// Another folder, on t1 alone, for the view to rename.
			if strings.Contains(tc.name, "renamed there") {
				b.write("t1", "Shows/X/x.mkv", "another episode")
			}
			b.scan(true)
			b.now += 60_000_000_000
			b.renameBackOnT1(false)
			tc.later(t, b)
			b.passes(8)
			want := []string{"Shows/D/e1.mkv", "Shows/D/e2.mkv"}
			all := slices.Sorted(slices.Values(append(slices.Clone(want), tc.extra...)))
			if got, want := b.filesOf(), joinPaths(all); got != want {
				t.Errorf("the catalog holds %s, not %s", got, want)
			}
			for _, id := range []string{"t1", "t2"} {
				for _, path := range want {
					if !b.exists(id, "media/"+path) {
						t.Errorf("%s does not hold %s", id, path)
					}
				}
				for _, path := range []string{"Shows/E/e1.mkv", "Shows/E/e2.mkv"} {
					if b.exists(id, "media/"+path) {
						t.Errorf("%s holds %s too", id, path)
					}
				}
			}
			gone := strings.Contains(tc.name, "removed") || strings.Contains(tc.name, "deleted") || strings.Contains(tc.name, "away")
			if made := !gone; made != b.exists("t1", "media/Shows/E") {
				t.Errorf("t1 holds something at Shows/E: %v, not %v", !made, made)
			}
			if b.exists("t2", "media/Shows/E") && len(tc.extra) == 0 {
				t.Error("t2 holds something at Shows/E")
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("operations of the view not taken in: %+v", open)
			}
		})
	}
}

// viewWrite makes a file through the view and writes it.
func (b *bench) viewWrite(t *testing.T, path, content string) {
	t.Helper()
	f, _, err := b.viewOf().Create(t.Context(), path, 0o644, viewer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte(content), 0); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// The view makes nothing at a name its own folder made there holds on a disk it cannot read: TLC's traces of
// 2026-12-05 in ViewNamesMadePast, where the model's view made a second folder at the old name of a folder's rename,
// on the other holder, or renamed a folder onto it, while the disk of the first was lost, the code cannot follow
// (writer.free; a disk that cannot be read is never empty, invariant 4): a mistake of the model,
// conformance/models/README.md. Shows/D/x.mkv on t1 and t2; the view renames Shows/D to Shows/E on both, then makes a
// folder at Shows/D; a look there fails on that disk; making it again fails, and so does renaming Shows/E back onto
// it, and nothing is made on the other disk.
func TestTheViewMakesNothingAtANameItsOwnFolderHoldsOnADiskItCannotRead(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	if _, err := b.viewOf().Mkdir(t.Context(), "Shows/D", 0o755, viewer); err != nil {
		t.Fatal(err)
	}
	first, second := "t1", "t2"
	if !b.exists(first, "media/Shows/D") {
		first, second = second, first
	}
	b.walkFail[b.dirs[first]] = func(call, name string) error {
		if call == "stat" && name == "D" {
			return syscall.EIO
		}
		return nil
	}
	if _, err := b.viewOf().Mkdir(t.Context(), "Shows/D", 0o755, viewer); !errors.Is(err, syscall.EIO) {
		t.Errorf("making Shows/D again while the disk of the view's own folder there cannot be read: %v, not EIO", err)
	}
	if err := b.viewOf().Rename(t.Context(), "Shows/E", "Shows/D", false, viewer); !errors.Is(err, syscall.EIO) {
		t.Errorf("renaming Shows/E onto Shows/D while the disk of the view's own folder there cannot be read: %v, not EIO", err)
	}
	b.walkFail[b.dirs[first]] = nil
	if b.exists(second, "media/Shows/D") {
		t.Errorf("%s holds a folder at Shows/D", second)
	}
}

// Observation 10 of conformance/models/README.md, with the view's placement putting its second folder on the disk of
// its first: Shows/D/x.mkv on t1 and t2; the view renames Shows/D to Shows/E on both, then makes a folder at Shows/D,
// on one disk; the view's removal of that folder fails there, the disk lost, and stays planned; the view's check
// resolves it undone, the folder still at Shows/D on that disk (writer.resolve, "rmdir-reached"; before, done, as every
// folder's removal). The view presents nothing at Shows/D: made again through it, the folder goes to the other disk,
// where its name is free, as TLC's trace in FlawViewRmdirLostMadePast has it (flaw 106, "elsewhere"; before, the view
// refused, its look finding its own folder there, as stat answered that nothing was there). Its passes take the
// rename in only once the catalog holds Shows/E/x.mkv. The trace with the second folder placed on the other disk at
// once is TestAFolderTheViewMadeWhoseRemovalADiskLostLeftPlannedStaysTheViewsOwn.
func TestAFolderTheViewMadeAtTheOldNameWhoseRemovalADiskLostLeftPlannedHoldsTheRenameUntilTheCatalogFollows(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	if _, err := b.viewOf().Mkdir(t.Context(), "Shows/D", 0o755, viewer); err != nil {
		t.Fatal(err)
	}
	first := "t1"
	if !b.exists(first, "media/Shows/D") {
		first = "t2"
	}
	b.fail[b.dirs[first]] = func(call, name string) error {
		if call == "rmdir" && name == "D" {
			return syscall.EIO
		}
		return nil
	}
	if err := b.viewOf().Rmdir(t.Context(), "Shows/D", viewer); err == nil {
		t.Fatal("the removal of Shows/D went through on a disk lost")
	}
	b.fail[b.dirs[first]] = nil
	if open := b.openViewOps(); len(open) != 3 || open[2].State != "planned" {
		t.Fatalf("the removal is not left planned: %+v", open)
	}
	// The view presents nothing at Shows/D: made again, the folder goes to the other disk, its own folder left on the
	// first.
	second := "t2"
	if first == "t2" {
		second = "t1"
	}
	if _, err := b.viewOf().Mkdir(t.Context(), "Shows/D", 0o755, viewer); err != nil {
		t.Fatalf("Shows/D not made again: %v", err)
	}
	if !b.exists(second, "media/Shows/D") {
		t.Errorf("Shows/D made again elsewhere than on %s", second)
	}
	if err := b.viewOf().Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !b.exists(first, "media/Shows/D") {
		t.Fatalf("%s no longer holds the view's folder at Shows/D", first)
	}
	for pass := range 4 {
		b.passes(1)
		taken := !slices.ContainsFunc(b.openViewOps(), func(v catalog.ViewOp) bool { return v.ID == 1 })
		if taken && b.filesOf() != "Shows/E/x.mkv" {
			t.Errorf("after pass %d, the rename is taken in while the catalog holds %s", pass+1, b.filesOf())
		}
	}
	if got := b.filesOf(); got != "Shows/E/x.mkv" {
		t.Errorf("the catalog holds %s, not Shows/E/x.mkv", got)
	}
}

// TLC's trace of 2026-12-05 in ViewNamesMadePastLive (conformance/models/README.md, flaw 46): Shows/D/x.mkv on t1 and
// t2; the view renames Shows/D to Shows/E on both, then back, then makes a folder at Shows/E, on t2, the disk that
// did not make the rename. The first rename's new name holds a folder on t2, read as the renamed folder still standing
// there; the rename back's old name holds the view's own folder ("made-past"), no undoing of it; and the first waits
// for the files the catalog holds below its old name, which its rename back pairs only once it is moot: the three
// operations were never taken in.
func TestAFolderTheViewMakesAtTheNewNameOfARenameItRenamedBackOnAnotherDiskHoldsNothing(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	if err := b.viewOf().Rename(t.Context(), "Shows/E", "Shows/D", false, viewer); err != nil {
		t.Fatal(err)
	}
	// t1 the fuller: the view's new folder goes to t2.
	b.spaces = map[string][2]int64{b.dirs["t1"]: {1 << 30, 1 << 28}}
	if _, err := b.viewOf().Mkdir(t.Context(), "Shows/E", 0o755, viewer); err != nil {
		t.Fatal(err)
	}
	if b.exists("t1", "media/Shows/E") || !b.exists("t2", "media/Shows/E") {
		t.Fatal("the view's folder at Shows/E is not on t2 alone")
	}
	b.passes(4)
	if got := b.filesOf(); got != "Shows/D/x.mkv" {
		t.Errorf("the catalog holds %s, not Shows/D/x.mkv", got)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/D/x.mkv") {
			t.Errorf("%s does not hold Shows/D/x.mkv", id)
		}
	}
}

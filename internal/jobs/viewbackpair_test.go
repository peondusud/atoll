package jobs

import (
	"testing"
)

// Flaw 38 of conformance/models/README.md, observation 6 found on 2026-12-04 by ViewNames.tla's ViewNamesKept and
// confirmed in the code the same day, fixed with the maintainer's remedy of that night, "back-pair": a folder's rename
// back through the view, refused by a disk a user took its name on. Shows/D on t1 with a file, and on t2 with another,
// t2's own. The view renames Shows/D to Shows/E on both disks, then back: t1 renames it back, and atoll mount stops
// before t2's turn, where a user made Shows/D again meanwhile, with a file; t1 is lost. t2's walk finds its folder moved
// from Shows/D to Shows/E and decides that move while the rename back is planned on t1, giving t1 the rename's job.
// Before, neither rename was ever taken in: the first waited for the files the catalog holds below its old name, which
// are the rename back's (flaw 23's wait), and the rename back waited behind it, at the same names. Now the first is taken
// in with its rename back, as a user's undoing; t2's empty Shows/E stays, the view presenting it, as observation 8's.
func TestAFolderRenameBackThroughTheViewRefusedByADiskAUserTookItsNameOnIsTakenIn(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.realClock()
	b.write("t1", "Shows/D/x.mkv", "the episode")
	b.write("t2", "Other/k.mkv", "k")
	b.write("t2", "Shows/D/f.mkv", "t2's own")
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.write("t2", "Shows/D/g.mkv", "made again")
	b.fail[b.dirs["t2"]] = func(string, string) error {
		if b.exists("t1", "media/Shows/D") {
			panic(errStopped) //nolint:forbidigo // what stands for kill -9
		}
		return nil
	}
	b.stopped(func() { _ = w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer) })
	b.fail[b.dirs["t2"]] = nil
	if !b.exists("t1", "media/Shows/D/x.mkv") || !b.exists("t2", "media/Shows/E/f.mkv") || len(b.openViewOps()) != 2 {
		t.Fatalf("the rename back is not made on t1 alone and left planned: %+v", b.openViewOps())
	}
	b.gone[b.dirs["t1"]] = true
	b.passes(3)
	b.gone[b.dirs["t1"]] = false
	if err := b.viewOf().Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.passes(8)
	if !b.exists("t1", "media/Shows/D/x.mkv") || b.exists("t1", "media/Shows/E") {
		t.Errorf("t1's folder is not at Shows/D, where the rename back put it: %s", b.filesOf())
	}
	if got, want := b.filesOf(), "Other/k.mkv, Shows/D/f.mkv, Shows/D/g.mkv, Shows/D/x.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	for _, path := range []string{"Shows/D/f.mkv", "Shows/D/g.mkv", "Shows/D/x.mkv"} {
		if n, err := b.viewOf().Tree().Lookup(t.Context(), path); err != nil || n == nil {
			t.Errorf("the view presents nothing at %s (%v)", path, err)
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// back-pair reads past an operation of the view before the pair: flaw 38's case, with a folder made through the view on
// t1 before the rename, which agrees once t1 is walked again. The first pass once t1 is back takes in that folder and
// the pair together.
func TestAFolderMadeBeforeARenameAndItsRefusedRenameBackLeavesThemPaired(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.realClock()
	b.write("t1", "Shows/D/x.mkv", "the episode")
	b.write("t2", "Other/k.mkv", "k")
	b.write("t2", "Shows/D/f.mkv", "t2's own")
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if _, err := w.Mkdir(t.Context(), "Films", 0o755, viewer); err != nil {
		t.Fatal(err)
	}
	if open := b.openViewOps(); len(open) != 1 || open[0].Disk != "t1" {
		t.Fatalf("the folder is not made on t1: %+v", open)
	}
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.write("t2", "Shows/D/g.mkv", "made again")
	b.fail[b.dirs["t2"]] = func(string, string) error {
		if b.exists("t1", "media/Shows/D") {
			panic(errStopped) //nolint:forbidigo // what stands for kill -9
		}
		return nil
	}
	b.stopped(func() { _ = w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer) })
	b.fail[b.dirs["t2"]] = nil
	b.gone[b.dirs["t1"]] = true
	b.passes(3)
	if open := b.openViewOps(); len(open) != 3 {
		t.Fatalf("operations taken in while t1 is away: %+v", open)
	}
	b.gone[b.dirs["t1"]] = false
	if err := b.viewOf().Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.passes(1)
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("the first pass once t1 is back left these not taken in: %+v", open)
	}
}

// Flaw 42 of conformance/models/README.md, found in the code on 2026-12-04 while flaw 38's code form was analyzed, and
// confirmed by ViewNames.tla's EventuallySettled that day, fixed for these two cases with the maintainer's remedy of
// that night, "back-pair": a folder renamed through the view and back, then made again directly at its new name on a
// disk that made both renames. Shows/D on t1 and t2, a file each; the view renames Shows/D to Shows/E and back, on both
// disks; then a user makes Shows/E again directly on t2, empty, or with a file after a pass. Before, neither rename was
// ever taken in: the first waited for the files the catalog holds below its old name, which are the rename back's
// (flaw 23's wait), and the rename back for the first; meanwhile the view, which lays them over the catalog, presented
// nothing at Shows/E. Now the two are taken in together, and the view presents the user's folder and file. A file made
// there before the first pass is still moved by it to Shows/D: its case stays open, behind the build tag flaws.
func TestAFolderRenamedThroughTheViewAndBackThenMadeAgainIsTakenIn(t *testing.T) {
	for _, tc := range []struct {
		name string
		file bool // a file of the user's in Shows/E, made there after a pass
	}{
		{"an empty folder", false},
		{"a file after a pass", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
			b.write("t1", "Shows/D/x.mkv", "the episode")
			b.write("t2", "Shows/D/f.mkv", "t2's own")
			b.scan(true)
			b.now += 60_000_000_000
			w := b.viewOf()
			if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
				t.Fatal(err)
			}
			if err := w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer); err != nil {
				t.Fatal(err)
			}
			b.mkdir("t2", "Shows/E")
			b.passes(1)
			if tc.file {
				b.write("t2", "Shows/E/u.mkv", "the user's")
			}
			b.passes(6)
			want := []string{"Shows/D/f.mkv", "Shows/D/x.mkv"}
			if tc.file {
				want = append(want, "Shows/E/u.mkv")
				if !b.exists("t2", "media/Shows/E/u.mkv") {
					t.Errorf("the user's file is not where they made it: %s", b.tree("t2", "media", 1))
				}
			}
			if got := b.filesOf(); got != joinPaths(want) {
				t.Errorf("the catalog holds %s, not %s", got, joinPaths(want))
			}
			for _, path := range append(want, "Shows/E") {
				if n, err := b.viewOf().Tree().Lookup(t.Context(), path); err != nil || n == nil {
					t.Errorf("the view presents nothing at %s (%v)", path, err)
				}
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("operations of the view not taken in: %+v", open)
			}
		})
	}
}

// back-pair reads past an operation of the view at other names: a folder made elsewhere through the view between a
// folder's rename and its rename back leaves the two paired, taken in together once a user made the new name again,
// by the pass that takes that folder in.
func TestAnOperationOfTheViewElsewhereLeavesARenameAndItsRenameBackPaired(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/x.mkv", "the episode")
	b.write("t2", "Shows/D/f.mkv", "t2's own")
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Mkdir(t.Context(), "Films", 0o755, viewer); err != nil {
		t.Fatal(err)
	}
	if err := w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.mkdir("t2", "Shows/E")
	for pass := 1; pass <= 6 && len(b.openViewOps()) != 0; pass++ {
		b.passes(1)
		if open := b.openViewOps(); len(open) != 0 && len(open) != 3 {
			t.Fatalf("pass %d took in the folder made elsewhere alone: %+v", pass, open)
		}
	}
	if got, want := b.filesOf(), "Shows/D/f.mkv, Shows/D/x.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	for _, path := range []string{"Films", "Shows/D/f.mkv", "Shows/D/x.mkv", "Shows/E"} {
		if n, err := b.viewOf().Tree().Lookup(t.Context(), path); err != nil || n == nil {
			t.Errorf("the view presents nothing at %s (%v)", path, err)
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// Two folders renamed through the view and back, each made again directly at its new name: the pass that takes the
// first pair in takes the second in too, as each pair stands alone.
func TestTwoRenamesAndTheirRenamesBackAreTakenInByOnePass(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	for _, folder := range []string{"Films/G", "Shows/D"} {
		b.write("t1", folder+"/x.mkv", "the episode")
		b.write("t2", folder+"/f.mkv", "t2's own")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	for _, names := range [][2]string{{"Shows/D", "Shows/E"}, {"Films/G", "Films/H"}} {
		if err := w.Rename(t.Context(), names[0], names[1], false, viewer); err != nil {
			t.Fatal(err)
		}
		if err := w.Rename(t.Context(), names[1], names[0], false, viewer); err != nil {
			t.Fatal(err)
		}
		b.mkdir("t2", names[1])
	}
	for pass := 1; pass <= 6 && len(b.openViewOps()) != 0; pass++ {
		b.passes(1)
		if open := b.openViewOps(); len(open) != 0 && len(open) != 4 {
			t.Fatalf("pass %d took in one pair alone: %+v", pass, open)
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
	for _, path := range []string{"Films/G/f.mkv", "Films/G/x.mkv", "Films/H", "Shows/D/f.mkv", "Shows/D/x.mkv", "Shows/E"} {
		if n, err := b.viewOf().Tree().Lookup(t.Context(), path); err != nil || n == nil {
			t.Errorf("the view presents nothing at %s (%v)", path, err)
		}
	}
}

// Flaw 42's variant of conformance/models/README.md, fixed with the maintainer's remedy of 2026-12-05, inside-past
// (renameBack, atOrAbove; specs.md §21.2): an operation of the view strictly inside a folder between its
// rename and its rename back. Shows/D on t1 and t2, a file each; the view renames Shows/D to Shows/E, makes
// Shows/E/n.mkv, and renames Shows/E back to Shows/D, on both disks; then a user makes Shows/E again directly on t2.
// The rename back is the next operation of the view at or above either name past the file made inside, and the two
// renames are taken in together; the view presents every file at Shows/D and the user's Shows/E. Before, back-pair
// looked for it as the next at, below or above either name, the file made inside came first, and neither rename was
// ever taken in.
func TestAnOperationInsideBetweenARenameAndItsRenameBackLeavesThemPaired(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/x.mkv", "the episode")
	b.write("t2", "Shows/D/f.mkv", "t2's own")
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	f, _, err := w.Create(t.Context(), "Shows/E/n.mkv", 0o644, viewer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("a new episode"), 0); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.mkdir("t2", "Shows/E")
	b.passes(7)
	for _, path := range []string{"Shows/D/f.mkv", "Shows/D/n.mkv", "Shows/D/x.mkv", "Shows/E"} {
		if n, err := b.viewOf().Tree().Lookup(t.Context(), path); err != nil || n == nil {
			t.Errorf("the view presents nothing at %s (%v)", path, err)
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// Flaw 42 of conformance/models/README.md, its file made before a pass, fixed with the maintainer's remedy of
// 2026-12-05, holder-keys (missedBy, madeOn, writer.renameFolder; specs.md §21.2): a folder renamed through the view
// and back, then made again directly at its new name on a disk that made both, with a file before a pass. Shows/D on t1
// and t2, a file each; the view renames Shows/D to Shows/E and back, on both disks, journaling each holder's folder by
// its inode before it renames it there; then a user makes Shows/E again directly on t2, with a file, before any pass.
// t2 holds at Shows/D the folder the rename back's journal names for it: it made the rename back, and its Shows/E is
// the user's, which stays where they made it, both renames taken in. Before, the pass read t2's Shows/E as the folder
// the rename back left behind, and moved the user's file to Shows/D, as the view's rename back would carry it.
func TestAFolderRenamedThroughTheViewAndBackThenMadeAgainWithAFileBeforeAPassIsTakenIn(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/x.mkv", "the episode")
	b.write("t2", "Shows/D/f.mkv", "t2's own")
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	if err := w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.mkdir("t2", "Shows/E")
	b.write("t2", "Shows/E/u.mkv", "the user's")
	b.passes(7)
	want := []string{"Shows/D/f.mkv", "Shows/D/x.mkv", "Shows/E/u.mkv"}
	if !b.exists("t2", "media/Shows/E/u.mkv") {
		t.Errorf("the user's file is not where they made it: %s", b.tree("t2", "media", 1))
	}
	if got := b.filesOf(); got != joinPaths(want) {
		t.Errorf("the catalog holds %s, not %s", got, joinPaths(want))
	}
	for _, path := range append(want, "Shows/E") {
		if n, err := b.viewOf().Tree().Lookup(t.Context(), path); err != nil || n == nil {
			t.Errorf("the view presents nothing at %s (%v)", path, err)
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// The same past what else was done (viewFolderMoves, madeOn): a file made through the view before the renames, past
// which each folder's rename is read for the holders that made it; or t1's folder renamed directly to Shows/X after
// them, a user's rename that t2 follows, t1 holding nothing at Shows/D any more and t2 read past it. Either way the
// user's folder and file on t2 stay where they made them, and both renames are taken in.
func TestAFolderRenamedThroughTheViewAndBackThenMadeAgainIsTakenInPastWhatElseWasDone(t *testing.T) {
	for _, tc := range []struct {
		name string
		want []string
	}{
		{"a file made through the view before", []string{"Shows/D/f.mkv", "Shows/D/x.mkv", "Shows/E/u.mkv", "n.mkv"}},
		{"t1's folder renamed after", []string{"Shows/E/u.mkv", "Shows/X/f.mkv", "Shows/X/x.mkv"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
			b.write("t1", "Shows/D/x.mkv", "the episode")
			b.write("t2", "Shows/D/f.mkv", "t2's own")
			b.scan(true)
			b.now += 60_000_000_000
			w := b.viewOf()
			if tc.want[len(tc.want)-1] == "n.mkv" {
				f, _, err := w.Create(t.Context(), "n.mkv", 0o644, viewer)
				if err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
				t.Fatal(err)
			}
			if err := w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer); err != nil {
				t.Fatal(err)
			}
			b.mkdir("t2", "Shows/E")
			b.write("t2", "Shows/E/u.mkv", "the user's")
			if tc.want[0] != "Shows/D/f.mkv" {
				b.rename("t1", "Shows/D", "Shows/X")
			}
			b.passes(7)
			if !b.exists("t2", "media/Shows/E/u.mkv") {
				t.Errorf("the user's file is not where they made it: %s", b.tree("t2", "media", 1))
			}
			if got := b.filesOf(); got != joinPaths(tc.want) {
				t.Errorf("the catalog holds %s, not %s", got, joinPaths(tc.want))
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("operations of the view not taken in: %+v", open)
			}
		})
	}
}

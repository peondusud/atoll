package jobs

import (
	"context"
	"slices"
	"syscall"
	"testing"
)

// Flaw 44 of conformance/models/README.md, fixed with the maintainer's remedy of 2026-12-05, "wait then follow"
// (catalog.ViewChainOf, viewFolderMoves, missedOn, backRenamesOn; specs.md §21.2): a folder's rename back through the
// view made on t1 alone, t2 missing it, then a later rename of the view that carries the folder on, at its new name or
// of a folder above it. Shows/D on t1 and t2 with two files; the view renames Shows/D to Shows/E on both disks, then
// back, made on t1 alone (renameBackOnT1); then the later rename, which t2, holding the folder at Shows/E, holds
// nothing at. The rename back stands at the chain's end, and t2 follows it there in one rename. Before, the later
// rename left the rename back to no disk: each file was split in two, t2's copy at the name the user left.
func TestALaterRenameOfTheViewCarriesOnARenameBackADiskMissed(t *testing.T) {
	for _, tc := range []struct {
		name  string
		later func(t *testing.T, b *bench)
		want  []string // the files the catalog holds, and each disk at their names
	}{
		{"a folder's rename at its new name", func(t *testing.T, b *bench) {
			t.Helper()
			if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/F", false, viewer); err != nil {
				t.Fatal(err)
			}
		}, []string{"Shows/F/e1.mkv", "Shows/F/e2.mkv"}},
		{"a rename above it", func(t *testing.T, b *bench) {
			t.Helper()
			if err := b.viewOf().Rename(t.Context(), "Shows", "TV", false, viewer); err != nil {
				t.Fatal(err)
			}
		}, []string{"TV/D/e1.mkv", "TV/D/e2.mkv"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/D/e1.mkv", "the episode")
				b.write(id, "Shows/D/e2.mkv", "the second episode")
			}
			b.scan(true)
			b.now += 60_000_000_000
			b.renameBackOnT1(false)
			tc.later(t, b)
			b.passes(8)
			if got, want := b.filesOf(), joinPaths(tc.want); got != want {
				t.Errorf("the catalog holds %s, not %s", got, want)
			}
			for _, id := range []string{"t1", "t2"} {
				for _, path := range tc.want {
					if !b.exists(id, "media/"+path) {
						t.Errorf("%s does not hold %s: %s", id, path, b.tree(id, "media", 2))
					}
				}
				for _, path := range []string{"Shows/D/e1.mkv", "Shows/E/e1.mkv", "Shows/F/e1.mkv", "TV/D/e1.mkv", "TV/E/e1.mkv"} {
					if !slices.Contains(tc.want, path) && b.exists(id, "media/"+path) {
						t.Errorf("%s holds %s too", id, path)
					}
				}
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("operations of the view not taken in: %+v", open)
			}
		})
	}
}

// Flaw 45 of conformance/models/README.md, fixed with the maintainer's remedy of 2026-12-05, "wait then follow"
// (underWay, folderUndone; specs.md §21.2): a folder renamed through the view twice in a row, Shows/D to Shows/E then
// Shows/E to Shows/F, the second under way when a pass begins. That pass's take-in waits for the second, and reads the
// first's new name where the second took it: the view presents the file where a disk holds it all along, and the next
// passes take the file to Shows/F/x.mkv and both renames in. Before, that pass took the first in as undone, no disk
// holding Shows/E any more, the catalog still holding Shows/D/x.mkv, and the view presented the file nowhere until
// the next pass.
func TestAFolderRenamedTwiceThroughTheViewIsPresentedWhereADiskHoldsIt(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	// The second rename, made on t1, held at its rename on t2 until the first walk of the pass, which read it planned.
	at, release := make(chan struct{}), make(chan struct{})
	held := false
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if (call == "rename" || call == "plainrename") && name == "F" && !held {
			held = true
			close(at)
			<-release
		}
		return nil
	}
	second := make(chan error, 1)
	go func() { second <- w.Rename(context.WithoutCancel(t.Context()), "Shows/E", "Shows/F", false, viewer) }()
	select {
	case <-at:
	case err := <-second:
		t.Fatalf("the second rename ended before its rename on t2: %v", err)
	}
	walked := false
	b.walkFail[b.dirs["t1"]] = func(string, string) error {
		if !walked {
			walked = true
			close(release)
			if err := <-second; err != nil {
				t.Errorf("the second rename: %v", err)
			}
		}
		return nil
	}
	b.passes(1)
	b.walkFail[b.dirs["t1"]] = nil
	b.fail[b.dirs["t2"]] = nil
	if !walked {
		t.Fatal("no walk of t1")
	}
	presented := false
	for _, path := range []string{"Shows/D/x.mkv", "Shows/E/x.mkv", "Shows/F/x.mkv"} {
		n, err := b.viewOf().Tree().Lookup(t.Context(), path)
		if err != nil || n == nil {
			continue
		}
		presented = true
		if !b.exists(n.Disk, "media/"+path) {
			t.Errorf("the view presents %s from %s, which does not hold it: t1 %s, t2 %s; open %+v",
				path, n.Disk, b.tree("t1", "media", 1), b.tree("t2", "media", 1), b.openViewOps())
		}
	}
	if !presented {
		t.Errorf("the view presents the file nowhere: the catalog holds %s; open %+v", b.filesOf(), b.openViewOps())
	}
	b.passes(4)
	if got := b.filesOf(); got != "Shows/F/x.mkv" {
		t.Errorf("the catalog holds %s, not Shows/F/x.mkv", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/F/x.mkv") {
			t.Errorf("%s does not hold Shows/F/x.mkv: %s", id, b.tree(id, "media", 2))
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// What TLC found of flaws 44 and 45's family on 2026-12-05 once a folder's undoing followed the later renames alone
// (conformance/models/README.md, "follow-folder"), with the maintainer's remedy of that day, "wait then follow": a
// disk that missed a folder's rename of the view, then a later one that carried the folder on. Shows/D on t1 and t2;
// the view renames Shows/D to Shows/E on both, then Shows/E to Shows/F, made on t2 alone, t1 failing it, then Shows/F
// to Shows/D, which t1, holding the folder at Shows/E, holds nothing at. t1 missed the chain from Shows/E: it follows
// it to its end, Shows/D, in one rename, and every rename is taken in. Before, the take-in read the second rename as
// undone by a user, t1 holding a folder at its old name, and t1's folder stayed at Shows/E.
func TestADiskThatMissedAChainOfFolderRenamesFollowsItToItsEnd(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		if call == "rename" && name == "F" {
			return syscall.EIO
		}
		return nil
	}
	if err := w.Rename(t.Context(), "Shows/E", "Shows/F", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail[b.dirs["t1"]] = nil
	if err := w.Rename(t.Context(), "Shows/F", "Shows/D", false, viewer); err != nil {
		t.Fatal(err)
	}
	if !b.exists("t1", "media/Shows/E/x.mkv") || !b.exists("t2", "media/Shows/D/x.mkv") {
		t.Fatalf("t1 does not hold the folder at Shows/E and t2 at Shows/D: t1 %s, t2 %s", b.tree("t1", "media", 2), b.tree("t2", "media", 2))
	}
	if err := w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.passes(8)
	if got := b.filesOf(); got != "Shows/D/x.mkv" {
		t.Errorf("the catalog holds %s, not Shows/D/x.mkv", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/D/x.mkv") || b.exists(id, "media/Shows/E") || b.exists(id, "media/Shows/F") {
			t.Errorf("%s does not hold the folder at Shows/D alone: %s", id, b.tree(id, "media", 2))
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// Two chains of flaw 44's in one pass, past a folder's rename of the view at other names journaled before them
// (viewFolderMoves; specs.md §21.2): Films/D and Shows/D on t1 and t2, each renamed through the view to E on both
// disks, then back, made on t1 alone, then on to F; before them, Other/D renamed through the view to Other/B, which a
// user then renames directly to Other/C on t1, or not. The rename back of each stands at its chain's end, and t2
// follows both there within two passes: the other folder's rename, its new name empty on t1 or a move the walk found
// there, is read past, at none of their names.
func TestTwoChainsOfTheViewAreFollowedPastARenameAtOtherNames(t *testing.T) {
	for _, moved := range []bool{false, true} {
		t.Run(map[bool]string{false: "renamed", true: "moved on by a user"}[moved], func(t *testing.T) {
			folders := []string{"Films", "Shows"}
			b := newBench(t, "t1", "t2")
			for _, top := range append([]string{"Other"}, folders...) {
				for _, id := range []string{"t1", "t2"} {
					b.write(id, top+"/D/e1.mkv", "the episode")
				}
			}
			b.scan(true)
			b.now += 60_000_000_000
			w := b.viewOf()
			if err := w.Rename(t.Context(), "Other/D", "Other/B", false, viewer); err != nil {
				t.Fatal(err)
			}
			if moved {
				b.rename("t1", "Other/B", "Other/C")
			}
			for _, top := range folders {
				if err := w.Rename(t.Context(), top+"/D", top+"/E", false, viewer); err != nil {
					t.Fatal(err)
				}
			}
			b.fail[b.dirs["t2"]] = func(call, name string) error {
				if call == "rename" && name == "D" {
					return syscall.EIO
				}
				return nil
			}
			for _, top := range folders {
				if err := w.Rename(t.Context(), top+"/E", top+"/D", false, viewer); err != nil {
					t.Fatal(err)
				}
			}
			b.fail[b.dirs["t2"]] = nil
			if err := b.viewOf().Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			for _, top := range folders {
				if err := b.viewOf().Rename(t.Context(), top+"/D", top+"/F", false, viewer); err != nil {
					t.Fatal(err)
				}
			}
			b.passes(2)
			for _, top := range folders {
				if got := b.count("SELECT count(*) FROM files WHERE lpath = CAST(? AS BLOB)", top+"/F/e1.mkv"); got != 1 {
					t.Errorf("the catalog holds %s", b.filesOf())
				}
				for _, id := range []string{"t1", "t2"} {
					if !b.exists(id, "media/"+top+"/F/e1.mkv") || b.exists(id, "media/"+top+"/D") || b.exists(id, "media/"+top+"/E") {
						t.Errorf("%s does not hold %s/D at %s/F alone: %s", id, top, top, b.tree(id, "media", 2))
					}
				}
			}
			for _, v := range b.openViewOps() {
				if !isAtOrBelow(v.Path, "Other") {
					t.Errorf("an operation of the view at their names not taken in: %+v", v)
				}
			}
		})
	}
}

// What TLC found on 2026-12-15 in FlawViewFolderBackThenOnLive, run by hand, once a walk that cannot tell left a
// copy's clock as it was, and which the code does not do: a mistake of the model, a folder's clock the walk cleared
// (conformance/models/README.md). Shows/D on t1 and t2. The view renames Shows/D to Shows/E on both disks, and a pass
// walks t1 alone, which finds the file moved there and starts its clock; the view renames Shows/E to Shows/F, made on
// t2 alone, t1 failing it, as a pass walks t1 while that rename is under way, which leaves the copy's clock as it was.
// The next pass decides the folder's rename on t1 with its copy, and t1 follows the chain to its end, Shows/F, in one
// rename: nothing is left at Shows/E, and both renames are taken in (specs.md §15.12, §21.2, "wait then follow").
func TestAFolderRenamedOnWhileACopysClockRunsIsFollowedToItsEndInOneRename(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.passOn("t1")
	b.now += 31_000_000_000
	walked := false
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		if call == "rename" && name == "F" {
			// a pass walks t1 while the rename is under way, then t1 fails it
			if !walked {
				walked = true
				b.passOn("t1")
				b.now += 31_000_000_000
			}
			return syscall.EIO
		}
		return nil
	}
	if err := w.Rename(t.Context(), "Shows/E", "Shows/F", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail[b.dirs["t1"]] = nil
	if !walked || !b.exists("t1", "media/Shows/E/x.mkv") || !b.exists("t2", "media/Shows/F/x.mkv") {
		t.Fatalf("no walk under way, or t1 not at Shows/E and t2 not at Shows/F: t1 %s, t2 %s", b.tree("t1", "media", 2), b.tree("t2", "media", 2))
	}
	if err := w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.passes(8)
	if got := b.filesOf(); got != "Shows/F/x.mkv" {
		t.Errorf("the catalog holds %s, not Shows/F/x.mkv", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/F/x.mkv") || b.exists(id, "media/Shows/D") || b.exists(id, "media/Shows/E") {
			t.Errorf("%s does not hold the folder at Shows/F alone: %s", id, b.tree(id, "media", 2))
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

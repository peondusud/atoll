//go:build flaws

package jobs

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/ops"
)

// A flaw candidate found on 2026-12-04 while looking for a case that tells missedOn's touchedLater from the code, not by
// TLC, open: a folder's rename back through the view made on t1 alone, t2 missing it, then a later operation of the
// view at or above one of the folder's names. Shows/D on t1 and t2 with two files; the view renames Shows/D to
// Shows/E on both disks, then back, made on t1 alone (renameBackOnT1); then the later operation. Since the remedy of
// 2026-12-04 for a later operation inside a folder (DONE.md), one at or above its names still lets the rename back go,
// and the passes then do as before it: a folder's rename at the new name, or of a folder above it, splits each file
// in two, one copy each, t2's at the name the user left; a folder made at the old name takes the files back there,
// against the rename back; a file made there leaves a file and a folder at one name, and two operations of the view
// never taken in. Nothing is lost. It fails until the maintainer's remedy is in.
func TestFlawALaterOperationOfTheViewAtTheNamesOfARenameBackADiskMissed(t *testing.T) {
	for _, tc := range []struct {
		name  string
		later func(t *testing.T, b *bench)
		want  []string // the files the catalog holds, and each disk at their names
		extra []string // other paths the catalog holds
	}{
		{"a folder's rename at its new name", func(t *testing.T, b *bench) {
			t.Helper()
			if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/F", false, viewer); err != nil {
				t.Fatal(err)
			}
		}, []string{"Shows/F/e1.mkv", "Shows/F/e2.mkv"}, nil},
		{"a rename above it", func(t *testing.T, b *bench) {
			t.Helper()
			if err := b.viewOf().Rename(t.Context(), "Shows", "TV", false, viewer); err != nil {
				t.Fatal(err)
			}
		}, []string{"TV/D/e1.mkv", "TV/D/e2.mkv"}, nil},
		{"a folder made at its old name", func(t *testing.T, b *bench) {
			t.Helper()
			if _, err := b.viewOf().Mkdir(t.Context(), "Shows/E", 0o755, viewer); err != nil {
				t.Fatal(err)
			}
		}, []string{"Shows/D/e1.mkv", "Shows/D/e2.mkv"}, nil},
		{"a file made at its old name", func(t *testing.T, b *bench) {
			t.Helper()
			f, _, err := b.viewOf().Create(t.Context(), "Shows/E", 0o644, viewer)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.WriteAt([]byte("a file"), 0); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		}, []string{"Shows/D/e1.mkv", "Shows/D/e2.mkv"}, []string{"Shows/E"}},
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
			all := slices.Sorted(slices.Values(append(slices.Clone(tc.want), tc.extra...)))
			if got, want := b.filesOf(), joinPaths(all); got != want {
				t.Errorf("the catalog holds %s, not %s", got, want)
			}
			for _, id := range []string{"t1", "t2"} {
				for _, path := range tc.want {
					if !b.exists(id, "media/"+path) {
						t.Errorf("%s does not hold %s", id, path)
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

// Flaw 42 of conformance/models/README.md, found in the code on 2026-12-04 while flaw 38's code form was analyzed, and
// confirmed by ViewNames.tla's EventuallySettled that day, its take-in fixed that night with the maintainer's remedy,
// "back-pair" (TestAFolderRenamedThroughTheViewAndBackThenMadeAgainIsTakenIn); this case open: a folder renamed through
// the view and back, then made again directly at its new name on a disk that made both renames, with a file before a
// pass. Shows/D on t1 and t2, a file each; the view renames Shows/D to Shows/E and back, on both disks; then a user
// makes Shows/E again directly on t2, with a file, before any pass. The pass reads t2's Shows/E as the folder the
// rename back left behind, and moves the user's file to Shows/D, as the view's rename back would carry it: telling the
// two apart needs each holder's folder in the journal, a schema change the maintainer chose that night to analyze.
// Nothing is lost. It fails until his remedy is in.
func TestFlawAFolderRenamedThroughTheViewAndBackThenMadeAgainWithAFileBeforeAPass(t *testing.T) {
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

// Flaw 41 of conformance/models/README.md, observation 9 found on 2026-12-04 by ViewNames.tla's ViewJournalTrue and
// confirmed in the code the same day, open: a folder's rename through the view left planned of a disk lost, reversed
// through the view and made again, is resolved undone once that disk is back, though it was done on both disks.
// Shows/D on t1 and t2. The view renames Shows/D to Shows/E on both, and atoll mount stops before it calls that done;
// it starts again with t1 lost, holding no handle there, and the rename stays planned of t1. t1 back, the view renames
// Shows/E back to Shows/D, on t2 alone, and a pass takes that to t1; then Shows/D to Shows/E again, on t2 alone. The
// view's check finds t1 back and resolves the first rename by where t1 holds its folder, at Shows/D: undone. What it
// leaves is right, the folder ending at Shows/E on both disks; the journal's verdict is wrong. It fails until the
// maintainer's remedy is in.
func TestFlawAFolderRenameLeftPlannedReversedAndMadeAgainIsResolvedUndone(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w, _ := b.viewAndHandles()
	b.fail[b.dirs["t2"]] = func(call, _ string) error {
		if call == "syncentry" && b.exists("t2", "media/Shows/E") {
			panic(errStopped) //nolint:forbidigo // what stands for kill -9
		}
		return nil
	}
	b.stopped(func() { _ = w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer) })
	b.fail[b.dirs["t2"]] = nil
	w, handles := b.viewAndHandles()
	handles.Drop("t1")
	if err := w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	if open := b.openViewOps(); len(open) != 1 || open[0].Disk != "t1" || open[0].State != catalog.OpPlanned {
		t.Fatalf("the first rename is not left planned of t1: %+v", open)
	}
	if err := w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.passes(1)
	if !b.exists("t1", "media/Shows/D/x.mkv") {
		t.Fatalf("no pass took the rename back to t1: %s", b.tree("t1", "media", 1))
	}
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	h, err := ops.Open(b, &b.config.Disks[0], 0)
	if err != nil {
		t.Fatal(err)
	}
	handles.Set("t1", h)
	if err := w.Recheck(t.Context(), func(disk string) (int64, bool) { return b.now + 1, disk == "t1" }); err != nil {
		t.Fatal(err)
	}
	if got := b.viewStateOf(1); got != catalog.OpDone {
		t.Errorf("the first rename, made on both disks, is resolved %s", got)
	}
	b.passes(6)
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/E/x.mkv") || b.exists(id, "media/Shows/D") {
			t.Errorf("%s does not hold the folder at Shows/E alone: %s", id, b.tree(id, "media", 1))
		}
	}
	if got := b.filesOf(); got != "Shows/E/x.mkv" {
		t.Errorf("the catalog holds %s", got)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// A flaw candidate found on 2026-12-04 while the mutants of back-pair's lines were argued, not by TLC, open: an
// operation of the view strictly inside a folder between its rename and its rename back. Shows/D on t1 and t2, a file
// each; the view renames Shows/D to Shows/E, makes Shows/E/n.mkv, and renames Shows/E back to Shows/D, on both disks;
// then a user makes Shows/E again directly on t2. back-pair takes a rename in with its rename back only when that is
// the next operation of the view at, below or above either of its names, as the model's RenameBack does; the file made
// inside comes first, and neither rename is ever taken in, as in flaw 42 before back-pair. Nothing is lost. It fails
// until the maintainer's remedy is in.
func TestFlawAnOperationInsideBetweenARenameAndItsRenameBackLeavesThemUnpaired(t *testing.T) {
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

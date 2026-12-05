//go:build flaws

package jobs

import (
	"context"
	"slices"
	"testing"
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

// Flaw 43 of conformance/models/README.md, found in the code on 2026-12-05, following a trace TLC gave in a pool of
// ViewNames.tla with a file's operations of the view, open: a file renamed through the view and back while two passes
// run, inside a folder the view renamed, is split in two. Shows/D/x.mkv on t1 and t2; the view renames Shows/D to
// Shows/E; during a walk of the next pass, it renames Shows/E/x.mkv to Shows/E/y.mkv, and during a walk of the pass
// after, back. That pass read the view's operations when it began, the second rename's but not its rename back: one
// copy, found at Shows/E/x.mkv, is a user's move to it, as the view's renames it read lead elsewhere on its disk; the
// other the view's, its file going where those renames present it, Shows/E/y.mkv. The file ends as two, one copy each,
// and the rename back is never taken in. Nothing is lost; each file has one copy where it had two. The fourth order,
// the first rename during t1's walk and the second during t2's, ends as it should. It fails until the maintainer's
// remedy is in.
func TestFlawAFileRenamedThroughTheViewAndBackDuringTwoPassesInsideARenamedFolderIsSplit(t *testing.T) {
	for _, tc := range []struct{ name, first, back string }{
		{"during t1's walk, then t1's", "t1", "t1"},
		{"during t2's walk, then t1's", "t2", "t1"},
		{"during t2's walk, then t2's", "t2", "t2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/D/x.mkv", "the episode")
			}
			b.scan(true)
			b.now += 60_000_000_000
			if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
				t.Fatal(err)
			}
			during := func(disk, from, to string) {
				t.Helper()
				done := false
				b.walkFail[b.dirs[disk]] = func(string, string) error {
					if !done {
						done = true
						if err := b.viewOf().Rename(t.Context(), from, to, false, viewer); err != nil {
							t.Errorf("%s to %s: %v", from, to, err)
						}
					}
					return nil
				}
				b.passes(1)
				b.walkFail[b.dirs[disk]] = nil
				if !done {
					t.Fatalf("no walk of %s", disk)
				}
			}
			during(tc.first, "Shows/E/x.mkv", "Shows/E/y.mkv")
			during(tc.back, "Shows/E/y.mkv", "Shows/E/x.mkv")
			b.passes(8)
			for _, id := range []string{"t1", "t2"} {
				if !b.exists(id, "media/Shows/E/x.mkv") || b.exists(id, "media/Shows/E/y.mkv") {
					t.Errorf("%s does not hold the file at Shows/E/x.mkv alone: %s", id, b.tree(id, "media", 1))
				}
			}
			if got := b.filesOf(); got != "Shows/E/x.mkv" {
				t.Errorf("the catalog holds %s", got)
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("operations of the view not taken in: %+v", open)
			}
		})
	}
}

// A flaw found on 2026-12-05 by TLC with three folder names (FlawViewFolderChainMoot), open: a folder renamed through
// the view twice in a row, Shows/D to Shows/E then Shows/E to Shows/F, the second under way when a pass begins. That
// pass reads it planned, and the files found at its names wait; its take-in reads the first rename moot, no disk
// holding Shows/E any more (folderUndone, flaws 20 and 21's remedy), as it looks at the rename's new name alone, not
// where the later renames of the view took it, as a file's rename does (fileUndone, flaw 36). The catalog still holds
// Shows/D/x.mkv, where no disk holds it, the second rename laid over it leaving it there: the model's view presents the
// file there, where it cannot be opened (ViewReadable); the code's, which presents no copy a disk does not hold,
// presents it nowhere, until the next pass takes the file to Shows/F/x.mkv and the second rename in. A media server
// scanning in between finds the file gone. Nothing is lost. It fails until the maintainer's remedy is in.
func TestFlawAFolderRenamedTwiceThroughTheViewLeavesItsFileWhereNoDiskHoldsIt(t *testing.T) {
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
}

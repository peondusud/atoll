package jobs

import (
	"context"
	"testing"
)

// The flaw candidate of 2026-12-05 that TLC found of ViewReadable (FlawViewFileTakenInEarly.cfg,
// conformance/models/README.md), followed in the code: a folder renamed through the view, a file renamed inside it, then
// the folder renamed back, that rename under way when a pass begins. Shows/D/x.mkv on t1 and t2; the view renames Shows/D
// to Shows/E on both disks, then Shows/E/x.mkv to Shows/E/y.mkv, made on the disk the view presents it from, then Shows/E
// back to Shows/D, held at its rename on t2 until the first walk of the next pass. That pass's take-in must not take the
// folder's rename in as moot, nor the file's as agreeing at names the rename back left empty, while the catalog still
// holds Shows/D/x.mkv: the view would present the file there, the user's rename undone, from a disk that holds it at
// Shows/D/y.mkv. Whatever the view presents of the file after that pass, a disk holds it there; the next passes take the
// file to Shows/D/y.mkv on both disks and every operation in.
func TestAFileRenamedInsideAFolderRenamedAndBackIsNotTakenInEarly(t *testing.T) {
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
	if err := w.Rename(t.Context(), "Shows/E/x.mkv", "Shows/E/y.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	// The rename back, held at its rename on t2 until the first walk of the pass, which read it planned.
	at, release := make(chan struct{}), make(chan struct{})
	held := false
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if (call == "rename" || call == "plainrename") && name == "D" && !held {
			held = true
			close(at)
			<-release
		}
		return nil
	}
	back := make(chan error, 1)
	go func() { back <- w.Rename(context.WithoutCancel(t.Context()), "Shows/E", "Shows/D", false, viewer) }()
	select {
	case <-at:
	case err := <-back:
		t.Fatalf("the rename back ended before its rename on t2: %v", err)
	}
	walked := false
	b.walkFail[b.dirs["t1"]] = func(string, string) error {
		if !walked {
			walked = true
			close(release)
			if err := <-back; err != nil {
				t.Errorf("the rename back: %v", err)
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
	for _, path := range []string{"Shows/D/x.mkv", "Shows/D/y.mkv", "Shows/E/x.mkv", "Shows/E/y.mkv"} {
		n, err := b.viewOf().Tree().Lookup(t.Context(), path)
		if err != nil || n == nil || n.Kind != "file" {
			continue
		}
		if !b.exists(n.Disk, "media/"+path) {
			t.Errorf("the view presents %s from %s, which does not hold it: t1 %s, t2 %s; the catalog holds %s; open %+v",
				path, n.Disk, b.tree("t1", "media", 2), b.tree("t2", "media", 2), b.filesOf(), b.openViewOps())
		}
	}
	b.passes(4)
	if got := b.filesOf(); got != "Shows/D/y.mkv" {
		t.Errorf("the catalog holds %s, not Shows/D/y.mkv", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/D/y.mkv") || b.exists(id, "media/Shows/D/x.mkv") || b.exists(id, "media/Shows/E") {
			t.Errorf("%s does not hold the file at Shows/D/y.mkv alone: %s", id, b.tree(id, "media", 2))
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// The same candidate with every operation done before a pass begins (FlawViewFileTakenInEarly.cfg, its trace of
// 2026-12-05 once "wait then follow" was built): the view renames Shows/D to Shows/E on both disks, Shows/E/x.mkv to
// Shows/E/y.mkv on t1, then Shows/E back to Shows/D on both. The walk of t1 finds its copy moved from Shows/D/x.mkv to
// Shows/D/y.mkv, which only the next pass decides; the take-in took all three in, the file's rename agreeing at names
// the rename back left empty, and the view presented the file at Shows/D/x.mkv for a pass, the user's rename undone,
// from t2, or from t1, which holds it at Shows/D/y.mkv. After each pass the view presents it at Shows/D/y.mkv from a disk
// that holds it there, and nothing at Shows/D/x.mkv.
func TestAFileRenamedInsideAFolderRenamedAndBackBeforeAPassStaysAtItsNewName(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	for _, r := range [][2]string{{"Shows/D", "Shows/E"}, {"Shows/E/x.mkv", "Shows/E/y.mkv"}, {"Shows/E", "Shows/D"}} {
		if err := w.Rename(t.Context(), r[0], r[1], false, viewer); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 5 {
		b.passes(1)
		tree := b.viewOf().Tree()
		n, err := tree.Lookup(t.Context(), "Shows/D/y.mkv")
		switch {
		case err != nil:
			t.Fatal(err)
		case n == nil || n.Kind != "file":
			t.Errorf("pass %d: the view presents nothing at Shows/D/y.mkv: t1 %s, t2 %s; the catalog holds %s; open %+v",
				i, b.tree("t1", "media", 2), b.tree("t2", "media", 2), b.filesOf(), b.openViewOps())
		case !b.exists(n.Disk, "media/Shows/D/y.mkv"):
			t.Errorf("pass %d: the view presents Shows/D/y.mkv from %s, which does not hold it", i, n.Disk)
		}
		if n, err := tree.Lookup(t.Context(), "Shows/D/x.mkv"); err != nil || n != nil {
			t.Errorf("pass %d: the view presents %+v at Shows/D/x.mkv (%v), the user's rename undone", i, n, err)
		}
	}
	if got := b.filesOf(); got != "Shows/D/y.mkv" {
		t.Errorf("the catalog holds %s, not Shows/D/y.mkv", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/D/y.mkv") || b.exists(id, "media/Shows/D/x.mkv") || b.exists(id, "media/Shows/E") {
			t.Errorf("%s does not hold the file at Shows/D/y.mkv alone: %s", id, b.tree(id, "media", 2))
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

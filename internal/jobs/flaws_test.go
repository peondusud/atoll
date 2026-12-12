//go:build flaws

package jobs

import (
	"testing"
)

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// flaw75Settled says what holds once the passes after an operation of the view have run, whichever remedy is chosen,
// the view refusing the operation included: no operation of the view is left open, the view presents each name where
// a disk holds a file and nowhere else, as plain mergerfs would at that point, and one more pass has nothing to do.
func (b *bench) flaw75Settled(t *testing.T, names ...string) {
	t.Helper()
	for range 2 {
		b.settle()
		b.now += settleNS + 60_000_000_000
	}
	b.scan(true)
	for range 2 {
		b.settle()
		b.now += settleNS + 60_000_000_000
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
	}
	for _, name := range names {
		held := b.readMedia("t1", name) != "absent" || b.readMedia("t2", name) != "absent"
		if from := b.presented(name); held != (from != "") {
			t.Errorf("%s: t1 holds %q, t2 holds %q, and the view presents it from %q", name, b.readMedia("t1", name), b.readMedia("t2", name), from)
		}
	}
	out := b.pass()
	if len(out.Decisions) != 0 || len(out.Operations) != 0 {
		t.Errorf("one more pass still decides %+v and runs %+v", out.Decisions, out.Operations)
	}
}

// Flaw 75 of conformance/models/README.md, a deletion: with deletes.direct = "restore", a program saves a new version
// of a file directly on the disk whose copy the view presents, beside the name and renamed onto it, and before any
// pass records it the file is deleted through the view. The view sends what it finds at the name to the trash and
// journals that file's inode; the copy's row holds the inode of the version before, so the pass does not take the copy
// gone for the view's own (jobs.wentThroughView), restores it from the other disk as a copy removed directly, and the
// view's operation is never taken in: the view presents nothing at a name both disks hold.
func TestFlaw75ADeletionThroughTheViewOfACopySavedDirectlySettles(t *testing.T) {
	b := newBenchWith(t, "[deletes]\ndirect = \"restore\"\n", "t1", "t2")
	b.write("t1", "Films/a.mkv", "x")
	b.write("t2", "Films/a.mkv", "x")
	b.scan(true)
	disk := b.presented("Films/a.mkv")
	b.write(disk, "Films/a.mkv.part", "a new version")
	b.rename(disk, "Films/a.mkv.part", "Films/a.mkv")
	// A remedy may have the view refuse the deletion until a pass recorded the change: either way the pool settles.
	_ = b.viewOf().Unlink(t.Context(), "Films/a.mkv", viewer)
	b.flaw75Settled(t, "Films/a.mkv")
}

// Flaw 75, a replacement: the same save, then another file renamed through the view onto that name. The copy the
// replacement found at the new name is not taken for gone through the view either: the other disk keeps the file
// replaced at that name and the file renamed at its old one, a replica of the old version is tried at each pass and
// ends in a conflict, and the view presents the new name from one disk and nothing at the old name the other holds.
func TestFlaw75AReplacementThroughTheViewOfACopySavedDirectlySettles(t *testing.T) {
	b := newBenchWith(t, "[deletes]\ndirect = \"restore\"\n", "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Films/a.mkv", "x")
		b.write(id, "Films/b.mkv", "the other film")
	}
	b.scan(true)
	disk := b.presented("Films/a.mkv")
	b.write(disk, "Films/a.mkv.part", "a new version")
	b.rename(disk, "Films/a.mkv.part", "Films/a.mkv")
	_ = b.viewOf().Rename(t.Context(), "Films/b.mkv", "Films/a.mkv", false, viewer)
	b.flaw75Settled(t, "Films/a.mkv", "Films/b.mkv")
}

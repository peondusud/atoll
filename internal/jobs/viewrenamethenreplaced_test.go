package jobs

import "testing"

// A file renamed through the view on the disk that holds it alone, then replaced by the file of another disk renamed
// onto its new name, the copy the first rename moved going to the trash of its own disk (the maintainer's decision 8 of
// 2026-12-09). The pass takes the first rename in as undone by a user, its new name on that disk no longer holding the
// inode it moved, while the copy's absence from its row's place waits for the next walk (pass.isDue): meanwhile the
// copy's clock runs, and the view presents nothing at the old name (view.inSync). The model presented it, which TLC
// flagged (ViewMakeOnTheWay, ViewReadable, 2026-12-13, a mistake of the model: conformance/models/README.md); this pins
// what the code does.
func TestARenameThenReplacedFromAnotherDiskIsNotPresentedAtItsOldName(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t2", "Films/x.mkv", "the film x")
	b.write("t1", "Shows/y.mkv", "the show y")
	b.scan(true)
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Films/x.mkv", "Films/y.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	if got := b.presented("Films/y.mkv"); got != "t2" {
		t.Fatalf("Films/y.mkv presented from %q, want t2", got)
	}
	if err := w.Rename(t.Context(), "Shows/y.mkv", "Films/y.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	for i := range 4 {
		b.pass()
		if got := b.presented("Films/x.mkv"); got != "" {
			t.Errorf("after pass %d the view presents Films/x.mkv from %s, which holds %q there", i+1, got, b.readMedia(got, "Films/x.mkv"))
		}
		b.now += settleNS + 60_000_000_000
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
	}
	if got := b.text("SELECT group_concat(CAST(lpath AS TEXT), ' ') FROM files"); got != "Films/y.mkv" {
		t.Errorf("the catalog holds %s", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if got := b.readMedia(id, "Films/y.mkv"); got != "the show y" {
			t.Errorf("%s holds %q at Films/y.mkv", id, got)
		}
	}
	if got := b.count("SELECT count(*) FROM trash WHERE disk_id = 't2' AND CAST(lpath AS TEXT) = 'Films/y.mkv'"); got != 1 {
		t.Errorf("the film renamed is in the trash of t2 %d times, want once", got)
	}
}

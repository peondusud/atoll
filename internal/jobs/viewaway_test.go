package jobs

import "testing"

// A copy a pass would take back below a folder's old name, against the view's rename back of that folder, waits while
// the disk that rename back names was not looked at by the pass: the folder the copy's rename would make there takes
// its mode from the same folder on another disk, and waits for one not looked at (jobs.folderLike). TLC found, while
// ViewNames.tla made that folder at once, the copy taken into a folder of Atoll's own, which the view's next rename of
// the folder could not land on, and that rename never taken in (a modeling mistake, conformance/models/README.md,
// 2026-12-05). Shows/D/e1.mkv on t1 and t2; the view renames Shows/D to Shows/E, which the passes take to the catalog
// while t2 is away, t2's copy left behind at Shows/D/e1.mkv; t2 back, the view renames Shows/E back to Shows/D on both
// disks; a pass with t1 away leaves t2's copy there; t1 back, the view renames Shows/D to Shows/E again, and the
// passes take every operation in, the file at Shows/E/e1.mkv on both disks.
func TestACopyStaysBehindARenameBackOfTheViewWhoseDiskWasAway(t *testing.T) {
	b := viewFolderPool(t)
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.gone[b.dirs["t2"]] = true
	b.passes(2)
	b.gone[b.dirs["t2"]] = false
	if got := b.filesOf(); got != "Shows/E/e1.mkv" {
		t.Fatalf("the catalog holds %s, not Shows/E/e1.mkv", got)
	}
	if err := w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer); err != nil {
		t.Fatal(err)
	}
	if b.folderAt("t1") != "D" || b.folderAt("t2") != "D" {
		t.Fatalf("the rename back is not made on both disks: t1 %s, t2 %s", b.folderAt("t1"), b.folderAt("t2"))
	}
	b.gone[b.dirs["t1"]] = true
	b.passes(1)
	b.gone[b.dirs["t1"]] = false
	if b.folderAt("t2") != "D" || b.exists("t2", "media/Shows/E") {
		t.Fatalf("the pass with t1 away took t2's copy from Shows/D: %v", b.tree("t2", "media", 0))
	}
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.passes(8)
	if got := b.filesOf(); got != "Shows/E/e1.mkv" {
		t.Errorf("the catalog holds %s, not Shows/E/e1.mkv", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/E/e1.mkv") || b.exists(id, "media/Shows/D") {
			t.Errorf("%s does not hold the folder at Shows/E alone: %v", id, b.tree(id, "media", 0))
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

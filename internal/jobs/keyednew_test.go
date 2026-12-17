package jobs

import "testing"

// The view renames Shows/D to Shows/E, and a user makes a folder at Shows/E on t1 directly between its plan and its
// rename there, which then finds the name taken: done on t2 alone. A user renames Shows/E back to Shows/D on t2
// directly. Both disks hold Shows/D/x.mkv, and t1 the user's empty Shows/E: the rename is undone, taken in as it is, and
// the view presents what the disks hold, a folder at the new name that is not the one the rename keyed on that disk
// holding nothing it put there (specs.md §21.2; conformance/models/README.md, flaw 96, the maintainer's remedy of
// 2026-12-15, "keyed-new": before, the operation stayed open for good, the view presenting Shows/E/x.mkv, which no disk
// holds, nothing at Shows/D, and refusing a rename at Shows/D).
func TestAFolderAUserMadeAtTheNewNameOfAViewRenameUndoneHoldsNothingOfIt(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w, _ := b.viewAndHandles()
	made := false
	b.fail[b.dirs["t1"]] = func(call, _ string) error {
		if call == "rename" && !made {
			made = true
			b.mkdir("t1", "Shows/E")
		}
		return nil
	}
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail[b.dirs["t1"]] = nil
	if !made || !b.exists("t1", "media/Shows/D/x.mkv") || !b.exists("t2", "media/Shows/E/x.mkv") {
		t.Fatalf("the rename is not on t2 alone, beside the user's Shows/E on t1: made %v", made)
	}
	b.rename("t2", "Shows/E", "Shows/D")
	b.passes(8)
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
	if got := b.presented("Shows/D/x.mkv"); got == "" {
		t.Error("the view presents nothing at Shows/D/x.mkv, which both disks hold")
	}
	if got := b.presented("Shows/E/x.mkv"); got != "" {
		t.Errorf("the view presents Shows/E/x.mkv from %s, which no disk holds", got)
	}
	if !b.exists("t1", "media/Shows/E") {
		t.Error("the user's folder on t1 is gone")
	}
	// The view renames the folder again, from the name the disks hold it at.
	w, _ = b.viewAndHandles()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/F", false, viewer); err != nil {
		t.Errorf("a rename at Shows/D: %v", err)
	}
}

// The same, the user's folder at the new name on t1 holding a file of the user's, which the catalog places below it:
// that folder, not the one the rename keyed on t1, holds nothing the rename put there whatever the catalog places
// below it, which is the user's own (flaw 96, "keyed-new"; the catalog's look below the folder, flaw 103, "empty-new",
// serves only the folder the rename keyed).
func TestAFolderAUserMadeAtTheNewNameOfAViewRenameUndoneHoldsNothingOfItWithAFileOfTheUsers(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w, _ := b.viewAndHandles()
	made := false
	b.fail[b.dirs["t1"]] = func(call, _ string) error {
		if call == "rename" && !made {
			made = true
			b.mkdir("t1", "Shows/E")
			b.write("t1", "Shows/E/y.mkv", "the user's own episode")
		}
		return nil
	}
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail[b.dirs["t1"]] = nil
	if !made || !b.exists("t1", "media/Shows/D/x.mkv") || !b.exists("t2", "media/Shows/E/x.mkv") {
		t.Fatalf("the rename is not on t2 alone, beside the user's Shows/E on t1: made %v", made)
	}
	b.rename("t2", "Shows/E", "Shows/D")
	b.passes(8)
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
	if got := b.presented("Shows/D/x.mkv"); got == "" {
		t.Error("the view presents nothing at Shows/D/x.mkv, which both disks hold")
	}
	if got := b.presented("Shows/E/x.mkv"); got != "" {
		t.Errorf("the view presents Shows/E/x.mkv from %s, which no disk holds", got)
	}
	if got := b.presented("Shows/E/y.mkv"); got == "" {
		t.Error("the view presents nothing at Shows/E/y.mkv, the user's file on t1")
	}
}

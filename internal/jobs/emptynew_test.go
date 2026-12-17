package jobs

import (
	"sync"
	"testing"
)

// A folder's rename of the view that a user undid directly on the disk its journal names, while another holder was
// away, is taken in once that holder's copies left the folder the rename keyed there at the new name: they follow the
// user's undoing one by one into a folder the view made at the old name since, and the renamed folder stays, empty, as
// an old folder whose copies followed one by one (specs.md §15.12, §21.2; conformance/models/README.md, flaw 103, the
// maintainer's remedy of 2026-12-17, "empty-new"). Before, that empty folder held the rename standing for good, neither
// agreeing nor moot, and the view presented the file at the new name, from the disk that undid it, and nothing at the
// old one, where both disks held it.
func TestAFolderRenameAUserUndidIsTakenInOnceTheCopiesLeaveItsNewName(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/A/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w, handles := b.viewAndHandles()
	if err := w.Rename(t.Context(), "Shows/A", "Shows/B", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.pass()
	// The view makes the old name again on t2 alone, then a user renames the folder back directly on t1, once the
	// pass walked and before it takes the view's operations in.
	handles.Drop("t1")
	if _, err := w.Mkdir(t.Context(), "Shows/A", 0o755, viewer); err != nil {
		t.Fatal(err)
	}
	var undo sync.Once
	b.at["taking-in"] = func() { undo.Do(func() { b.rename("t1", "Shows/B", "Shows/A") }) }
	b.now += 31_000_000_000
	b.pass()
	b.gone[b.dirs["t2"]] = true
	b.now += 31_000_000_000
	b.pass()
	b.gone[b.dirs["t2"]] = false
	for range 6 {
		b.now += 31_000_000_000
		b.pass()
	}
	if !b.exists("t2", "media/Shows/A/x.mkv") || !b.exists("t1", "media/Shows/A/x.mkv") {
		t.Fatalf("the copies did not follow the user's undoing: t1 %v, t2 %v", b.tree("t1", "", 0), b.tree("t2", "", 0))
	}
	if !b.exists("t2", "media/Shows/B") {
		t.Errorf("the folder the copies left on t2 went: %v", b.tree("t2", "", 0))
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view never taken in: %+v", open)
	}
	if got := b.presented("Shows/A/x.mkv"); got == "" {
		t.Errorf("the view presents nothing at Shows/A/x.mkv, which both disks hold")
	}
	if got := b.presented("Shows/B/x.mkv"); got != "" {
		t.Errorf("the view presents Shows/B/x.mkv from %s, which no disk holds", got)
	}
}

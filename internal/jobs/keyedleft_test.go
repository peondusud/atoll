package jobs

import "testing"

// Flaw 54's form left by found-waits (conformance/models/README.md), closed by the maintainer's remedy of 2026-12-08,
// "keyed-left": Shows/D/x.mkv on t1 and t2. The view renames Shows/D to Shows/E on both, then makes a folder at
// Shows/D on t2 while a pass walks t2: that pass began with the make planned, and reads Shows/D on t2 as a name that
// waits, so that the folder found at Shows/E, which t2's entry at Shows/D records, gets no entry (waited-move). The view
// loses t2, removes its folder at Shows/D, done, t2 skipped, where the folder stays for a pass (writer.Rmdir), and
// renames Shows/E back to Shows/D, on t1 alone. t2's job taking its folder back from Shows/E to Shows/D found the view's
// own empty folder there, which removeLeftFolders could not take away: it took away only the folder t2's entry records
// at Shows/D, the one now at Shows/E. The walks then found t2's copy at Shows/E, the file was decided there as moved,
// and t1 followed it, against the view's rename back. The view's make keys the folder it made, its removal keys it on
// t2 from that make, and the pass takes that folder alone away first. Nothing was lost.
func TestTheViewsOwnFolderItsRemovalLeftOnADiskItHadNoHandleOnGoesFirst(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w, handles := b.viewAndHandles()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.spaces = map[string][2]int64{b.dirs["t1"]: {1 << 30, 1 << 28}}
	walked := false
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call == "mkdir" && name == "D" && !walked {
			walked = true
			b.passes(1)
		}
		return nil
	}
	if _, err := w.Mkdir(t.Context(), "Shows/D", 0o755, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail[b.dirs["t2"]] = nil
	if !walked || !b.exists("t2", "media/Shows/D") || b.exists("t1", "media/Shows/D") {
		t.Fatal("the view's folder at Shows/D is not on t2 alone, made while a pass walked t2")
	}
	made := b.inodeOf("t2", "Shows/D")
	b.now += 60_000_000_000
	handles.Drop("t2")
	if err := w.Rmdir(t.Context(), "Shows/D", viewer); err != nil {
		t.Fatal(err)
	}
	if b.inodeOf("t2", "Shows/D") != made {
		t.Fatal("the view removed its folder at Shows/D on t2, which it had no handle on")
	}
	if err := w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.passes(6)
	if got := b.filesOf(); got != "Shows/D/x.mkv" {
		t.Errorf("the catalog holds %s, not Shows/D/x.mkv", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/D/x.mkv") || b.exists(id, "media/Shows/E") {
			t.Errorf("%s does not hold Shows/D/x.mkv alone: Shows/D/x.mkv on %s, Shows/E on %s", id, b.holding("Shows/D/x.mkv"), b.holding("Shows/E"))
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// Observation 13 of conformance/models/README.md, closed by the maintainer's remedy of 2026-12-08, "keyed-left": the
// view makes a folder at Shows/E on t2 and removes it there, done. A user then makes a folder at Shows/E on t1, directly.
// The pass that walks t1 records it, and took it away as what the view's removal left there: removeLeftFolders read the
// disks whose entries hold the name when the pass runs, not those the removal reached. It takes away now only the folder
// the removal keyed on each disk it held, and the user's folder stays where they made it. Nothing was lost: the folder
// was empty.
func TestAFolderTheViewsRemovalNeverReachedStays(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/a.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	b.spaces = map[string][2]int64{b.dirs["t1"]: {1 << 30, 1 << 28}}
	if _, err := w.Mkdir(t.Context(), "Shows/E", 0o755, viewer); err != nil {
		t.Fatal(err)
	}
	if !b.exists("t2", "media/Shows/E") || b.exists("t1", "media/Shows/E") {
		t.Fatal("the view's folder at Shows/E is not on t2 alone")
	}
	if err := w.Rmdir(t.Context(), "Shows/E", viewer); err != nil {
		t.Fatal(err)
	}
	if b.exists("t2", "media/Shows/E") {
		t.Fatal("the view did not remove its folder at Shows/E on t2")
	}
	b.mkdir("t1", "Shows/E")
	b.passes(3)
	if !b.exists("t1", "media/Shows/E") {
		t.Error("the user's folder at Shows/E on t1, which the view's removal never reached, was taken away")
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
	var rows int
	if err := b.db.QueryRowContext(t.Context(), "SELECT count(*) FROM entries WHERE disk_id = 't1' AND lpath = ?", []byte("Shows/E")).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Errorf("%d entries of t1 at Shows/E, for the user's folder", rows)
	}
}

// The maintainer's remedies of 2026-12-07, "left-first", and of 2026-12-08, "keyed-left" (conformance/models/README.md,
// flaw 54): the view removes an empty folder at Shows/D that t2 alone holds, with no handle on t2, which keeps its
// folder there for a pass (writer.Rmdir: done, t2 skipped), keyed from t2's entry there, as the view made none there.
// A user renames Shows/E to Shows/D on t1 directly, and t2's job of that rename finds the view's empty folder at
// Shows/D: the pass takes that folder away, by its key, at its end or before the job, and t2's folder follows as one
// operation. It passed before keyed-left, the folder taken away by its entry then.
func TestAFolderJobTakesAwayFirstTheEmptyFolderTheViewRemovedThatHoldsItsName(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/E/x.mkv", "the episode")
	}
	b.mkdir("t2", "Shows/D")
	b.scan(true)
	b.now += 60_000_000_000
	keyE := b.inodeOf("t2", "Shows/E")
	w, handles := b.viewAndHandles()
	handles.Drop("t2")
	if err := w.Rmdir(t.Context(), "Shows/D", viewer); err != nil {
		t.Fatal(err)
	}
	if !b.exists("t2", "media/Shows/D") {
		t.Fatal("the view removed Shows/D on t2, which it had no handle on")
	}
	b.rename("t1", "Shows/E", "Shows/D")
	b.passes(4)
	if b.exists("t2", "media/Shows/E") {
		t.Errorf("Shows/E is still on %s", b.holding("Shows/E"))
	}
	if !b.exists("t2", "media/Shows/D/x.mkv") || b.inodeOf("t2", "Shows/D") != keyE {
		t.Errorf("t2's folder did not follow to Shows/D as one operation: Shows/D/x.mkv on %s", b.holding("Shows/D/x.mkv"))
	}
	if got := b.filesOf(); got != "Shows/D/x.mkv" {
		t.Errorf("the catalog holds %s, not Shows/D/x.mkv", got)
	}
}

// keyed-left (the maintainer's remedy of 2026-12-08): the view renames an empty folder from Shows/A to Shows/F on t1 and
// t2, keyed on each, then loses t2 and removes Shows/F, t2 skipped, before any pass. Keyed by the view's last make
// there, else the disk's entry, the removal knew no folder of t2 at Shows/F, as the catalog still recorded it at
// Shows/A: the folder stayed there for good, and the rename and the removal with it, never taken in. The folder the
// rename put there, as its journal keyed it on t2, is the one a pass takes away (catalog.ViewLeftKey).
func TestTheFolderAViewsRenamePutAtANameItsRemovalLeftOnADiskItHadNoHandleOnGoes(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/x.mkv", "the episode")
		b.mkdir(id, "Shows/A")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w, handles := b.viewAndHandles()
	if err := w.Rename(t.Context(), "Shows/A", "Shows/F", false, viewer); err != nil {
		t.Fatal(err)
	}
	if !b.exists("t1", "media/Shows/F") || !b.exists("t2", "media/Shows/F") {
		t.Fatal("the view did not rename Shows/A to Shows/F on both disks")
	}
	handles.Drop("t2")
	if err := w.Rmdir(t.Context(), "Shows/F", viewer); err != nil {
		t.Fatal(err)
	}
	if b.exists("t1", "media/Shows/F") || !b.exists("t2", "media/Shows/F") {
		t.Fatal("the view's removal of Shows/F did not go on t1 alone")
	}
	b.passes(6)
	for _, name := range []string{"Shows/A", "Shows/F"} {
		if b.exists("t1", "media/"+name) || b.exists("t2", "media/"+name) {
			t.Errorf("%s is still on %s", name, b.holding(name))
		}
	}
	if got := b.filesOf(); got != "Shows/x.mkv" {
		t.Errorf("the catalog holds %s, not Shows/x.mkv", got)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

package jobs

import (
	"testing"
	"time"
)

// readsOfName counts the reads of file content at a name on one disk of the bench.
func (b *bench) readsOfName(disk, name string) *int {
	reads := new(int)
	b.fail[b.dirs[disk]] = func(call, at string) error {
		if call == "read" && at == name {
			*reads++
		}
		return nil
	}
	return reads
}

// rowTouched says whether a file's row on a disk holds a change time and a link count, still verified by a read that
// began before that change time.
func (b *bench) rowTouched(disk, path string, ctime, nlink int64) bool {
	b.t.Helper()
	return b.count(`SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id
		WHERE f.lpath = ? AND c.disk_id = ? AND c.ctime_ns = ? AND c.nlink = ?
			AND c.verified_ns IS NOT NULL AND c.verify_began_ns < c.ctime_ns`,
		[]byte(path), disk, ctime, nlink) == 1
}

// A hard link made through Atoll's own view moves the change time of the copy it links, and its link count, alone:
// the pass records both without reading that copy whole (specs.md §15.4), its verification kept, which began before
// that change time, so that a mismatch a scrub finds in it later is a conflict, never rot (racy-conflict, §16). The new
// name is a file of its own, read once to be replicated. A pass after has nothing to do.
func TestALinkThroughTheViewReadsNoCopyWhole(t *testing.T) {
	b, disk, _ := linkedPool(t, "")
	reads := b.readsOfName(disk, "a.mkv")
	b.settle()
	if *reads != 0 {
		t.Errorf("the linked copy read whole: %d reads", *reads)
	}
	if !b.rowTouched(disk, "Films/a.mkv", b.ctimeOf(disk, "Films/a.mkv"), 2) {
		t.Errorf("the linked copy's row does not hold its change time and two links, verified before")
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("not taken in: %+v", open)
	}
	b.now += 60_000_000_000
	if again := b.pass(); len(again.Operations) != 0 || len(again.Decisions) != 0 {
		t.Errorf("a pass after: %+v, %+v", again.Decisions, again.Operations)
	}
}

// The same link, to the copy that comes second among its file's copies, the first unchanged: the pass looks past the
// unchanged copy and records the linked one unread all the same.
func TestALinkToTheSecondCopyReadsNoCopyWhole(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n", "t1", "t2")
	b.now = time.Now().UnixNano()
	b.write("t2", "Films/a.mkv", "a film")
	waitPast(b.birthOf("t2", "Films/a.mkv"))
	b.write("t1", "Films/a.mkv", "a film")
	b.scan(true)
	n, err := b.viewOf().Link(t.Context(), "Films/a.mkv", "Films/b.mkv", viewer)
	if err != nil {
		t.Fatal(err)
	}
	if n.Disk != "t2" {
		t.Fatalf("the link is on %s, not on t2, whose copy was made first", n.Disk)
	}
	reads := b.readsOfName("t2", "a.mkv")
	b.settle()
	if *reads != 0 {
		t.Errorf("the linked copy read whole: %d reads", *reads)
	}
	if !b.rowTouched("t2", "Films/a.mkv", b.ctimeOf("t2", "Films/a.mkv"), 2) {
		t.Errorf("the linked copy's row does not hold its change time and two links, verified before")
	}
}

// An extended attribute set through Atoll's own view moves the change time of the copy it sets it on alone: the pass
// records it without reading that copy whole, as for a link, and gives the other copy the attribute.
func TestAnAttributeThroughTheViewReadsNoCopyWhole(t *testing.T) {
	b, w, disk, other := xattrPool(t, "")
	pastTick()
	setThroughView(b, w, "Films/a.mkv", "user.DOSATTRIB", "0x20")
	reads := b.readsOfName(disk, "a.mkv")
	b.settleAll(3)
	if *reads != 0 {
		t.Errorf("the copy read whole: %d reads", *reads)
	}
	if !b.rowTouched(disk, "Films/a.mkv", b.ctimeOf(disk, "Films/a.mkv"), 1) {
		t.Errorf("the copy's row does not hold its change time, verified before")
	}
	if got := b.xattrsOf(other, "media/Films/a.mkv"); got["user.DOSATTRIB"] != "0x20" {
		t.Errorf("the other copy's attributes: %v", got)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("not taken in: %+v", open)
	}
}

// A copy the view linked, then written directly on its disk, its size kept but its modification time moved, is read:
// the journal's link explains no more than the change time and the link count.
func TestALinkThroughTheViewThenAnEditIsRead(t *testing.T) {
	b, disk, _ := linkedPool(t, "")
	b.changeAgain(disk, "Films/a.mkv", "a FILM")
	b.now = max(b.now, b.ctimeOf(disk, "Films/a.mkv")+2_000_000)
	reads := b.readsOfName(disk, "a.mkv")
	b.settle()
	if *reads == 0 {
		t.Errorf("the linked copy, edited since, was never read")
	}
}

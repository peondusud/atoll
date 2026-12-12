package writer

import (
	"slices"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/ops"
)

// Flaw 77 of conformance/models/README.md: a rename through the view onto a name a file holds sends that file to the
// trash, then renames; a program that saves the source directly in between, a file of another inode at its name, makes
// the rename fail, its disk there. The operation is resolved at once, undone, and the copy goes back from the trash at
// the next reprise of a command or of the daemon, as for an operation given up at a disk's removal: the user had an
// error, and nothing changed (the maintainer's remedy of 2026-12-12, "undone and put back"; specs.md §17.2, §21.2).
// Before, it stayed planned for as long as the view ran and the disk stayed, every walk of that disk waiting at both
// names, the save never recorded.
func TestAReplacementWhoseSourceASaveTookIsUndoneAndPutBack(t *testing.T) {
	b := newBench(t, "ext4")
	b.create("Films/new.mkv", "new")
	b.create("Films/other.mkv", "other")
	disk := b.lookup("Films/new.mkv").Disk
	if b.lookup("Films/other.mkv").Disk != disk {
		t.Fatal("the two files are on two disks")
	}
	renames := 0
	b.machine.setFail(b.mount[disk], func(call, _ string) error {
		// The first rename is the move to the trash: right before it, a program saves other.mkv directly.
		if call == "rename" {
			if renames++; renames == 1 {
				b.saveOn(disk, "Films/other.mkv", "other, saved directly")
			}
		}
		return nil
	})
	err := b.w.Rename(t.Context(), "Films/other.mkv", "Films/new.mkv", false, root)
	b.machine.setFail(b.mount[disk], nil)
	if err == nil {
		t.Fatal("the rename went through")
	}
	if got := b.viewStates("replace"); !slices.Equal(got, []string{"undone"}) {
		t.Fatalf("the replacement is %v, want undone at once", got)
	}
	if got := b.trashed(disk); len(got) != 1 {
		t.Fatalf("the trash of %s holds %v before the reprise", disk, got)
	}
	planned, err := catalog.PlannedOps(t.Context(), b.w.db)
	if err != nil || len(planned) != 1 || !planned[0].GivenUp || planned[0].Kind != catalog.OpTrash {
		t.Fatalf("what a reprise is given: %+v, %v", planned, err)
	}
	h, err := ops.Open(b.machine, b.w.disk(disk), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Recover(t.Context(), b.w.db, planned, time.Now().UnixNano(), 30*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := b.on(disk, "Films/new.mkv") + ", " + b.on(disk, "Films/other.mkv"); got != "new, other, saved directly" {
		t.Errorf("new.mkv, other.mkv: %s", got)
	}
	if got := b.trashed(disk); len(got) != 0 {
		t.Errorf("the trash of %s still holds %v", disk, got)
	}
	if b.planned() != 0 {
		t.Errorf("%d operations left planned", b.planned())
	}
}

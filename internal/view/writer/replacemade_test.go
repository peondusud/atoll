package writer

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A rename onto a name a file holds, left planned once what it replaced went to the trash, whose rename the disk made
// after all: its reprise finds the file at its new name and ends the operation done, by that look alone, its old name
// never looked at again, though a look there would fail (resolveReplace; specs.md §21.2).
func TestTheRepriseOfAReplacementMadeLooksNoFurther(t *testing.T) {
	b := newBench(t, "ext4")
	b.create("Films/new.mkv", "new")
	b.create("Films/other.mkv", "other")
	disk := b.lookup("Films/new.mkv").Disk
	if b.lookup("Films/other.mkv").Disk != disk {
		t.Fatal("the two files are on two disks")
	}
	renames := 0
	b.machine.setFail(b.mount[disk], func(call, _ string) error {
		if call == "rename" {
			// The first is the move to the trash; the second, the rename onto the name, fails.
			if renames++; renames == 2 {
				return syscall.EIO
			}
		}
		return nil
	})
	if err := b.w.Rename(t.Context(), "Films/other.mkv", "Films/new.mkv", false, root); err == nil {
		t.Fatal("the rename went through")
	}
	if b.planned() == 0 {
		t.Fatal("nothing left planned")
	}
	// The disk made the rename after all.
	films := filepath.Join(b.mount[disk], "media", "Films")
	if err := os.Rename(filepath.Join(films, "other.mkv"), filepath.Join(films, "new.mkv")); err != nil {
		t.Fatal(err)
	}
	b.machine.setFail(b.mount[disk], func(call, name string) error {
		if call == "stat" && name == "other.mkv" {
			return syscall.EIO
		}
		return nil
	})
	if err := b.w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.machine.setFail(b.mount[disk], nil)
	if got := b.on(disk, "Films/new.mkv") + ", " + b.on(disk, "Films/other.mkv"); got != "other, absent" {
		t.Errorf("new.mkv, other.mkv: %s", got)
	}
	if b.planned() != 0 {
		t.Errorf("%d operations left planned", b.planned())
	}
	open, err := catalog.OpenViewOps(t.Context(), b.w.db)
	if err != nil || len(open) == 0 || open[len(open)-1].Kind != catalog.ViewReplace || open[len(open)-1].State != catalog.OpDone {
		t.Errorf("the view's journal: %+v, %v", open, err)
	}
}

package writer

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A rename through the view onto a name a file holds sends that file to the trash, then renames; a rename that fails
// once it is there leaves the operation planned, and the view's reprise finishes it by the table of §17.2: the rename
// made then, or, when what was to move is gone, the operation done with a warning, what it replaced in the trash
// either way (specs.md §21.2).
func TestTheRepriseFinishesARenameOntoAName(t *testing.T) {
	for _, gone := range []bool{false, true} {
		name := "the rename made at the reprise"
		if gone {
			name = "what was to move gone before it"
		}
		t.Run(name, func(t *testing.T) {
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
			b.machine.setFail(b.mount[disk], nil)
			if b.planned() == 0 {
				t.Fatal("nothing left planned")
			}
			if gone {
				if err := os.Remove(filepath.Join(b.mount[disk], "media", "Films", "other.mkv")); err != nil {
					t.Fatal(err)
				}
			}
			if err := b.w.Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			want := "other"
			if gone {
				want = "absent"
			}
			if got := b.on(disk, "Films/new.mkv") + ", " + b.on(disk, "Films/other.mkv"); got != want+", absent" {
				t.Errorf("new.mkv, other.mkv: %s", got)
			}
			if got := b.trashed(disk); len(got) != 1 {
				t.Errorf("the trash of %s holds %v", disk, got)
			}
			if b.planned() != 0 {
				t.Errorf("%d operations left planned", b.planned())
			}
			open, err := catalog.OpenViewOps(t.Context(), b.w.db)
			if err != nil || len(open) == 0 || open[len(open)-1].Kind != catalog.ViewReplace || open[len(open)-1].State != catalog.OpDone {
				t.Errorf("the view's journal: %+v, %v", open, err)
			}
		})
	}
}

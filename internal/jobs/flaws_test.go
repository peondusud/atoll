//go:build flaws

package jobs

import "testing"

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 78 (conformance/models/README.md): with deletes.direct = "restore", a file saved directly on the disk whose copy
// the view presents, as a new version renamed onto its own name, then renamed through the view before any pass
// recorded the save. The copy gone from the old name holds an inode no row records, so no walk finds it moved: the pass
// reads it as removed directly and makes it again from the other disk, and the view's operation is never taken in, the
// view presenting nothing at a name both disks hold. Onto another file's name (a replacement) and onto a free name.
func TestFlaw78ARenameThroughTheViewOfASourceSavedDirectlySettles(t *testing.T) {
	for _, onto := range []bool{true, false} {
		name := "onto a free name"
		if onto {
			name = "onto another file"
		}
		t.Run(name, func(t *testing.T) {
			b := newBenchWith(t, "[deletes]\ndirect = \"restore\"\n", "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Films/b.mkv", "the other film")
				if onto {
					b.write(id, "Films/a.mkv", "x")
				}
			}
			b.scan(true)
			disk := b.presented("Films/b.mkv")
			b.write(disk, "Films/b.mkv.part", "a new version of the other film")
			b.rename(disk, "Films/b.mkv.part", "Films/b.mkv")
			if err := b.viewOf().Rename(t.Context(), "Films/b.mkv", "Films/a.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			b.viewSettled(t, "Films/a.mkv", "Films/b.mkv")
			for _, id := range []string{"t1", "t2"} {
				if got := b.readMedia(id, "Films/a.mkv"); got != "a new version of the other film" {
					t.Errorf("%s holds at a.mkv %q", id, got)
				}
			}
		})
	}
}

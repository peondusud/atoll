//go:build flaws

package jobs

import "testing"

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 81 (conformance/models/README.md): a folder's rename or removal through the view, done on every disk that
// holds it, then one of those disks failed before any pass: the failed disk's entries stay at the old names, each
// pass queues a folder's job and a rename for that disk, which end disk-unavailable, and the operation is never taken
// in (taking the disk out settles it).
func TestFlaw81AViewFolderOperationWhoseDiskIsThenTakenOutSettles(t *testing.T) {
	cases := []struct{ op, gone, how string }{
		{"rename", "t1", "failed"}, {"rename", "t2", "failed"},
		{"rmdir", "t1", "failed"}, {"rmdir", "t2", "failed"},
	}
	for _, c := range cases {
		t.Run(c.op+", "+c.gone+", "+c.how, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/D/x.mkv", "x")
				b.mkdir(id, "Shows/E")
			}
			b.scan(true)
			var err error
			switch c.op {
			case "rename":
				err = b.viewOf().Rename(t.Context(), "Shows/D", "Shows/F", false, viewer)
			case "rmdir":
				err = b.viewOf().Rmdir(t.Context(), "Shows/E", viewer)
			}
			if err != nil {
				t.Fatal(err)
			}
			b.takeOut(c.gone, c.how)
			for range 4 {
				b.settle()
				b.now += settleNS + 60_000_000_000
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
			}
			if out := b.pass(); len(out.Decisions) != 0 || len(out.Operations) != 0 {
				t.Errorf("one more pass still decides %+v and runs %+v", out.Decisions, out.Operations)
			}
		})
	}
}

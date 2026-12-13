package jobs

import "testing"

// A folder's rename or removal through the view, done on every disk that holds it, then one of those disks failed, or
// taken out of the pool, before any pass: the failed disk reads as its walk would have found it, its folder at the new
// name with the copies below it, or gone; no job is queued for it, and the operation is taken in (specs.md §21.2; the
// maintainer's remedy of 2026-12-12, "carried out, folders too", flaw 81 of conformance/models/README.md: before, the
// failed disk's entries stayed at the old names, each pass queued it a folder's job and a rename that ended
// disk-unavailable, and the operation stayed open for good). The folder renamed holds a file and a folder of its own,
// whose entries are below its old name on both disks.
func TestAViewFolderOperationWhoseDiskIsThenTakenOutSettles(t *testing.T) {
	cases := []struct{ op, gone, how string }{
		{"rename", "t1", "failed"}, {"rename", "t2", "failed"}, {"rename", "t1", "retired"},
		{"rmdir", "t1", "failed"}, {"rmdir", "t2", "failed"}, {"rmdir", "t2", "retired"},
	}
	for _, c := range cases {
		t.Run(c.op+", "+c.gone+", "+c.how, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/D/x.mkv", "x")
				b.mkdir(id, "Shows/D/S1")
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
			if got := b.filesOf(); c.op == "rename" && got != "Shows/F/x.mkv" || c.op == "rmdir" && got != "Shows/D/x.mkv" {
				t.Errorf("files: %s", got)
			}
			kept := "t2"
			if c.gone == "t2" {
				kept = "t1"
			}
			path := "Shows/D/x.mkv"
			if c.op == "rename" {
				path = "Shows/F/x.mkv"
			}
			// A disk taken out of the pool keeps its rows, which count nowhere (atoll disk remove): the remaining disk's
			// alone are checked then.
			if got := b.disksOf(path); c.how == "failed" && got != "t1, t2" {
				t.Errorf("%s on %q, want t1, t2", path, got)
			}
			if got := b.presented(path); got != kept {
				t.Errorf("%s presented from %q, want %q", path, got, kept)
			}
			on := "t1', 't2"
			if c.how == "retired" {
				on = kept
			}
			entries := b.text("SELECT coalesce(group_concat(disk_id || ' ' || CAST(lpath AS TEXT), ', '), '') FROM " +
				"(SELECT disk_id, lpath FROM entries WHERE CAST(lpath AS TEXT) LIKE 'Shows/%' AND disk_id IN ('" + on + "') ORDER BY disk_id, lpath)")
			var want string
			switch {
			case c.op == "rename" && c.how == "failed":
				want = "t1 Shows/E, t1 Shows/F, t1 Shows/F/S1, t2 Shows/E, t2 Shows/F, t2 Shows/F/S1"
			case c.op == "rename":
				want = kept + " Shows/E, " + kept + " Shows/F, " + kept + " Shows/F/S1"
			case c.how == "failed":
				want = "t1 Shows/D, t1 Shows/D/S1, t2 Shows/D, t2 Shows/D/S1"
			default:
				want = kept + " Shows/D, " + kept + " Shows/D/S1"
			}
			if entries != want {
				t.Errorf("entries: %s, want %s", entries, want)
			}
		})
	}
}

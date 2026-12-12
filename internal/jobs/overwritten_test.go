package jobs

import "testing"

// With deletes.direct = "restore" and no edit: a file renamed directly onto another on one disk alone. The
// maintainer's remedy of 2026-12-12 for flaw 76 (conformance/models/README.md), "as at propagate": a copy replaced by another file renamed onto its name is a
// replacement, a modification and never a deletion (invariant 10), and restore makes again only what was deleted; the
// old version goes to the trash and the rename is followed. Before, the file replaced was made again at a name the file
// renamed held, for good.
func TestARenameOntoAnotherFileUnderRestoreIsFollowed(t *testing.T) {
	b := newBenchWith(t, "[deletes]\ndirect = \"restore\"\n", "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Films/a.mkv", "x")
		b.write(id, "Films/b.mkv", "the other film")
	}
	b.scan(true)
	b.rename("t1", "Films/b.mkv", "Films/a.mkv")
	b.viewSettled(t, "Films/a.mkv", "Films/b.mkv")
	for _, id := range []string{"t1", "t2"} {
		if got := b.readMedia(id, "Films/a.mkv"); got != "the other film" {
			t.Errorf("%s holds %q at a, want the file renamed there", id, got)
		}
		if got := b.readMedia(id, "Films/b.mkv"); got != "absent" {
			t.Errorf("%s still holds %q at b", id, got)
		}
	}
	if n := b.count("SELECT count(*) FROM trash WHERE CAST(lpath AS TEXT) = 'Films/a.mkv' AND disk_id = 't2'"); n != 1 {
		t.Errorf("%d entries of the old version in the trash of t2, want 1", n)
	}
}

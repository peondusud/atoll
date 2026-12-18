package jobs

import (
	"fmt"
	"testing"
)

// With deletes.direct = "restore" and no edit: a file renamed directly onto another on one disk alone. The
// maintainer's remedy of 2026-12-12 for flaw 76 (conformance/models/README.md), "as at propagate": a copy replaced by another file renamed onto its name is a
// replacement, a modification and never a deletion (invariant 10), and restore makes again only what was deleted; the
// old version goes to the trash and the rename is followed. Before, the file replaced was made again at a name the file
// renamed held, for good.
func TestARenameOntoAnotherFileUnderRestoreIsFollowed(t *testing.T) {
	forPages(t, testARenameOntoAnotherFileUnderRestoreIsFollowed)
}

func testARenameOntoAnotherFileUnderRestoreIsFollowed(t *testing.T, apart bool) {
	b := newBenchWith(t, "[deletes]\ndirect = \"restore\"\n", "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Films/a.mkv", "x")
		b.write(id, "Films/b.mkv", "the other film")
	}
	b.pagedApart(apart)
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

// Flaw 76 of conformance/models/README.md: a program saves a new version of a file directly on one disk, and before any
// pass records it another file is renamed onto that name through the view, the name presented from the other disk, its
// old version. The maintainer's remedy of 2026-12-12, "conflict": the copy at the name on the disk of the edit changed
// since its row, so it is not the version the view replaced; the file is a conflict holding both versions, the view's
// where the rename landed and the edit on its own disk, the source's copy on the disk of the edit goes to its trash, its
// bytes staying at the new name, and the view's operation is taken in once the conflict is resolved, as any write of
// the view to a file in conflict (flaw 26; specs.md §15.7, §21.2). Before, with deletes.direct at "propagate" as at
// "restore", the file stayed pending and never replicated, the operation open, and the source no more presented though a
// disk held it, for good.
func TestAReplacementThroughTheViewOntoACopyEditedDirectlyIsAConflict(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		t.Run(direct, func(t *testing.T) {
			b := newBenchWith(t, fmt.Sprintf("[deletes]\ndirect = %q\n", direct), "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Films/a.mkv", "x")
				b.write(id, "Films/b.mkv", "the other film")
			}
			b.scan(true)
			from := b.presented("Films/a.mkv")
			if b.presented("Films/b.mkv") != from {
				t.Fatalf("a presented from %s, b from %s", from, b.presented("Films/b.mkv"))
			}
			edited := map[string]string{"t1": "t2", "t2": "t1"}[from]
			b.changeAgain(edited, "Films/a.mkv", "a new version of a")
			if err := b.viewOf().Rename(t.Context(), "Films/b.mkv", "Films/a.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			// The modification waits for settle after the change times on the disks, which the bench's clock passes.
			b.now = max(b.now, b.ctimeOf(from, "Films/a.mkv")+settleNS, b.ctimeOf(edited, "Films/a.mkv")+settleNS)
			for range 2 {
				b.settle()
				b.now += settleNS + 60_000_000_000
			}
			b.scan(true)
			b.settle()
			if got := b.text("SELECT state FROM files WHERE CAST(lpath AS TEXT) = 'Films/a.mkv'"); got != "conflict" {
				t.Errorf("a is %q, want a conflict", got)
			}
			if got := b.readMedia(from, "Films/a.mkv"); got != "the other film" {
				t.Errorf("%s holds %q at a, want the version the view renamed there", from, got)
			}
			if got := b.readMedia(edited, "Films/a.mkv"); got != "a new version of a" {
				t.Errorf("%s holds %q at a, want the edit made there", edited, got)
			}
			if got := b.readMedia(edited, "Films/b.mkv"); got != "absent" {
				t.Errorf("%s still holds %q at b", edited, got)
			}
			if n := b.count("SELECT count(*) FROM trash WHERE CAST(lpath AS TEXT) = 'Films/b.mkv' AND disk_id = '" + edited + "'"); n != 1 {
				t.Errorf("%d entries of b in the trash of %s, want 1", n, edited)
			}
			// The view presents the version it renamed there meanwhile, from the disk it landed on.
			if n, err := b.treeOf().Lookup(t.Context(), "Films/a.mkv"); err != nil || n == nil || n.Disk != from || n.Size != int64(len("the other film")) {
				t.Errorf("the view presents %+v (%v) at a, want the version renamed there", n, err)
			}
			if got := b.presented("Films/b.mkv"); got != "" {
				t.Errorf("the view presents b from %q", got)
			}
			b.resolve("Films/a.mkv", from)
			b.viewSettled(t, "Films/a.mkv", "Films/b.mkv")
			if got := b.readMedia(edited, "Films/a.mkv"); got != "the other film" {
				t.Errorf("%s holds %q at a once the conflict is resolved, want the version kept", edited, got)
			}
		})
	}
}

// Flaw 76 of conformance/models/README.md without the view: a file renamed directly onto another on one disk alone, as on the disk or through mergerfs
// while the other disk was away, the copy of the file replaced on the other disk edited. The maintainer's remedy of
// 2026-12-12, "the same remedy": one rule of the pass, whoever renamed. Before, the file replaced stayed pending and was
// never replicated, and the file renamed waited at its target for good.
func TestARenameOntoAFileEditedOnAnotherDiskIsAConflict(t *testing.T) {
	forPages(t, testARenameOntoAFileEditedOnAnotherDiskIsAConflict)
}

func testARenameOntoAFileEditedOnAnotherDiskIsAConflict(t *testing.T, apart bool) {
	b := newBenchWith(t, "", "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Films/a.mkv", "x")
		b.write(id, "Films/b.mkv", "the other film")
	}
	b.pagedApart(apart)
	b.scan(true)
	b.changeAgain("t2", "Films/a.mkv", "a new version of a")
	b.rename("t1", "Films/b.mkv", "Films/a.mkv")
	// The modification waits for settle after the change times on the disks, which the bench's clock passes.
	b.now = max(b.now, b.ctimeOf("t1", "Films/a.mkv")+settleNS, b.ctimeOf("t2", "Films/a.mkv")+settleNS)
	b.viewSettled(t, "Films/a.mkv", "Films/b.mkv")
	if got := b.text("SELECT state FROM files WHERE CAST(lpath AS TEXT) = 'Films/a.mkv'"); got != "conflict" {
		t.Errorf("a is %q, want a conflict", got)
	}
	if got := b.readMedia("t1", "Films/a.mkv"); got != "the other film" {
		t.Errorf("t1 holds %q at a, want the version renamed there", got)
	}
	if got := b.readMedia("t2", "Films/a.mkv"); got != "a new version of a" {
		t.Errorf("t2 holds %q at a, want the edit made there", got)
	}
	if got := b.readMedia("t2", "Films/b.mkv"); got != "absent" {
		t.Errorf("t2 still holds %q at b", got)
	}
	if n := b.count("SELECT count(*) FROM trash WHERE CAST(lpath AS TEXT) = 'Films/b.mkv' AND disk_id = 't2'"); n != 1 {
		t.Errorf("%d entries of b in the trash of t2, want 1", n)
	}
}

// Flaw 76 of conformance/models/README.md, the maintainer's remedy of 2026-12-12, "followed by the pass", without the
// view: a file renamed directly onto another on one disk, the other's copy on the other disk never verified and
// unchanged since its row. That copy holds the version the move replaced, or an older one: it goes to the trash, and
// the rename is followed. Before, the file was kept, as nothing verified said that copy held what went, the file renamed
// waiting at its target for good.
func TestARenameOntoAFileWhoseOtherCopyWasNeverVerifiedIsFollowed(t *testing.T) {
	forPages(t, testARenameOntoAFileWhoseOtherCopyWasNeverVerifiedIsFollowed)
}

func testARenameOntoAFileWhoseOtherCopyWasNeverVerifiedIsFollowed(t *testing.T, apart bool) {
	b := newBenchWith(t, "", "t1", "t2")
	b.write("t1", "Films/a.mkv", "x")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Films/b.mkv", "the other film")
	}
	b.pagedApart(apart)
	b.scan(true)
	b.write("t2", "Films/a.mkv", "x")
	b.now += settleNS + 60_000_000_000
	b.settle()
	if got := b.text("SELECT group_concat(disk_id || ':' || coalesce(verified_ns, 'none'), ' ') FROM copies JOIN files ON files.id = copies.file_id WHERE CAST(lpath AS TEXT) = 'Films/a.mkv' ORDER BY disk_id"); got != "t1:"+b.text("SELECT verified_ns FROM copies JOIN files ON files.id = copies.file_id WHERE CAST(lpath AS TEXT) = 'Films/a.mkv' AND disk_id = 't1'")+" t2:none" {
		t.Fatalf("a's copies are %q, want t2's never verified", got)
	}
	b.rename("t1", "Films/b.mkv", "Films/a.mkv")
	b.now = max(b.now, b.ctimeOf("t1", "Films/a.mkv")+settleNS)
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

// forPages runs a test of a file renamed onto another's name with the two in one page of the files a pass decides, then
// in pages of their own: what moved onto a name comes along with the file it overwrote, and that file with what moved
// there, whichever page comes first (solver.Decide's handovers; flaw 76).
func forPages(t *testing.T, test func(t *testing.T, apart bool)) {
	t.Helper()
	t.Run("one page", func(t *testing.T) { test(t, false) })
	t.Run("pages apart", func(t *testing.T) { test(t, true) })
}

// pagedApart, when apart, puts a page of files between Films/a.mkv and Films/b.mkv in the order a pass reads its files
// in, on t1 and t2, so that the two come in pages of their own (catalog.FileReader reads 1000 at a time).
func (b *bench) pagedApart(apart bool) {
	b.t.Helper()
	if !apart {
		return
	}
	for i := range 1000 {
		for _, id := range []string{"t1", "t2"} {
			b.write(id, fmt.Sprintf("Films/aa/%04d.mkv", i), "f")
		}
	}
}

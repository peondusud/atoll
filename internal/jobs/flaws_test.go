//go:build flaws

package jobs

import (
	"fmt"
	"testing"
)

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 76 (conformance/models/README.md): a program saves a new version of a file directly on one disk, and before any
// pass records it another file is renamed onto that name through the view, the name presented from the other disk, its
// old version. The maintainer's remedy of 2026-12-12, "conflict": the copy at the name on the disk of the edit changed
// since its row, so it is not the version the view replaced; the file is a conflict holding both versions, the view's
// where the rename landed and the edit on its own disk, the source's copy on the disk of the edit goes to its trash, its
// bytes staying at the new name, and the view's operation is taken in. Before, with deletes.direct at "propagate" as at
// "restore", the file stayed pending and never replicated, the operation open, and the source no more presented though a
// disk held it, for good.
func TestFlaw76AReplacementThroughTheViewOntoACopyEditedDirectlyIsAConflict(t *testing.T) {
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
			b.viewSettled(t, "Films/a.mkv", "Films/b.mkv")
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
		})
	}
}

// Flaw 76 without the view: a file renamed directly onto another on one disk alone, as on the disk or through mergerfs
// while the other disk was away, the copy of the file replaced on the other disk edited. The maintainer's remedy of
// 2026-12-12, "the same remedy": one rule of the pass, whoever renamed. Before, the file replaced stayed pending and was
// never replicated, and the file renamed waited at its target for good.
func TestFlaw76ARenameOntoAFileEditedOnAnotherDiskIsAConflict(t *testing.T) {
	b := newBenchWith(t, "", "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Films/a.mkv", "x")
		b.write(id, "Films/b.mkv", "the other film")
	}
	b.scan(true)
	b.changeAgain("t2", "Films/a.mkv", "a new version of a")
	b.rename("t1", "Films/b.mkv", "Films/a.mkv")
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

// Flaw 76 with deletes.direct = "restore" and no edit: a file renamed directly onto another on one disk alone. The
// maintainer's remedy of 2026-12-12, "as at propagate": a copy replaced by another file renamed onto its name is a
// replacement, a modification and never a deletion (invariant 10), and restore makes again only what was deleted; the
// old version goes to the trash and the rename is followed. Before, the file replaced was made again at a name the file
// renamed held, for good.
func TestFlaw76ARenameOntoAnotherFileUnderRestoreIsFollowed(t *testing.T) {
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

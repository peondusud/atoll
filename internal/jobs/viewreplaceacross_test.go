package jobs

import (
	"errors"
	"fmt"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/ops"
)

// acrossPool makes two disks under deletes.direct as given, Films/a.mkv on the disk source alone and Films/b.mkv on
// the disks of held, scanned.
func acrossPool(t *testing.T, direct, source string, held []string) *bench {
	t.Helper()
	return acrossPoolOf(t, direct, source, held, "t1", "t2")
}

// acrossPoolOf is acrossPool on the disks given.
func acrossPoolOf(t *testing.T, direct, source string, held []string, ids ...string) *bench {
	t.Helper()
	b := newBenchWith(t, fmt.Sprintf("[deletes]\ndirect = %q\n", direct), ids...)
	b.write(source, "Films/a.mkv", "the film at a")
	for _, id := range held {
		b.write(id, "Films/b.mkv", "the film at b, older")
	}
	b.scan(true)
	b.now += 60_000_000_000
	return b
}

// replacedAcross says what a replacement through the view leaves once the passes took it in, whatever disks its rename
// and its trash were on: the file renamed at the new name on its source's disk, nothing at the old name, no disk
// holding the file replaced but in its trash, where each disk that held it has it, no conflict, and the operation taken
// in.
func (b *bench) replacedAcross(source string, held []string) {
	b.t.Helper()
	if got := b.readMedia(source, "Films/b.mkv"); got != "the film at a" {
		b.t.Errorf("%s holds %q at Films/b.mkv", source, got)
	}
	for id := range b.dirs {
		if got := b.readMedia(id, "Films/b.mkv"); got != "the film at a" && got != "absent" {
			b.t.Errorf("%s holds %q at Films/b.mkv", id, got)
		}
		if b.exists(id, "media/Films/a.mkv") {
			b.t.Errorf("%s still holds Films/a.mkv", id)
		}
	}
	if got := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); got != 0 {
		b.t.Errorf("%d files in conflict", got)
	}
	if got := b.count("SELECT count(*) FROM files"); got != 1 {
		b.t.Errorf("%d files", got)
	}
	if got := b.count("SELECT count(DISTINCT disk_id) FROM trash WHERE CAST(lpath AS TEXT) = 'Films/b.mkv'"); got != len(held) {
		b.t.Errorf("the copy replaced is in the trash of %d disks, want %d", got, len(held))
	}
	if open := b.openViewOps(); len(open) != 0 {
		b.t.Errorf("the replacement is not taken in: %+v", open)
	}
	if got := b.count("SELECT count(*) FROM ops WHERE state = 'planned'"); got != 0 {
		b.t.Errorf("%d operations left planned", got)
	}
}

// acrossCases are the replacements of Films/b.mkv by Films/a.mkv whose source may be on another disk than the one the
// view presents b from: a on one disk alone, b on the other alone, where the copy presented goes to the trash of its
// own disk; and b on both, where the copy that goes is the one the rename lands on, on the source's disk, whichever
// the view presents.
var acrossCases = []struct {
	name   string
	source string
	held   []string
	trash  string
}{
	{"onto a name the source's disk holds nothing at", "t1", []string{"t2"}, "t2"},
	{"the same, the disks the other way", "t2", []string{"t1"}, "t1"},
	{"onto a name both hold, from t1", "t1", []string{"t1", "t2"}, "t1"},
	{"onto a name both hold, from t2", "t2", []string{"t1", "t2"}, "t2"},
}

// A rename through Atoll's own view onto a name it presents from another disk than its source's replaces the file
// there (specs.md §21.2; the maintainer's decision 8 of 2026-12-09, "the code follows §21.2"): the rename is made on
// the source's disk, and one copy of the file replaced goes to the trash first, the one the rename lands on, or, where
// the source's disk holds none at the new name, the one presented, on its own disk. Either is the view's, as a
// deletion's is: the passes take the file replaced for deleted through the view, whatever deletes.direct says, its
// other copies going to their trash, and the file renamed to its new name everywhere; then the operation is taken in.
// Before, the view answered EXDEV.
func TestAReplacementThroughTheViewAcrossTwoDisks(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		for _, tc := range acrossCases {
			t.Run(direct+"/"+tc.name, func(t *testing.T) {
				b := acrossPool(t, direct, tc.source, tc.held)
				if err := b.viewOf().Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, viewer); err != nil {
					t.Fatal(err)
				}
				open := b.openViewOps()
				if len(open) != 1 || open[0].Kind != catalog.ViewReplace || open[0].Disk != tc.source || open[0].TrashDisk() != tc.trash || open[0].State != catalog.OpDone {
					t.Fatalf("the view's journal: %+v", open)
				}
				if got := b.readMedia(tc.source, "Films/b.mkv"); got != "the film at a" {
					t.Fatalf("%s holds %q at Films/b.mkv", tc.source, got)
				}
				b.passes(6)
				b.replacedAcross(tc.source, tc.held)
			})
		}
	}
}

// The same, the file replaced on a third disk too, which the source's disk holds no copy of: the copy the view sent to
// the trash is the view's on the disk it went from, though the replacement's row names the rename's. So the file
// replaced is deleted through the view whatever deletes.direct says, and its copy on the third disk goes to its trash;
// read on the rename's disk, the copy gone would be one found missing, which deletes.direct at restore makes again
// from the third disk's, the file replaced back beside the one that replaced it.
func TestAReplacementAcrossTwoDisksOfAFileOnAThird(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		t.Run(direct, func(t *testing.T) {
			held := []string{"t2", "t3"}
			b := acrossPoolOf(t, direct, "t1", held, "t1", "t2", "t3")
			if err := b.viewOf().Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			open := b.openViewOps()
			if len(open) != 1 || open[0].Kind != catalog.ViewReplace || open[0].Disk != "t1" || !slices.Contains(held, open[0].TrashDisk()) || open[0].State != catalog.OpDone {
				t.Fatalf("the view's journal: %+v", open)
			}
			b.passes(6)
			b.replacedAcross("t1", held)
		})
	}
}

// The same left planned by a rename that fails once the copy is in the trash of the other disk: the passes wait at its
// names on both disks, deciding nothing of either file, until the view's reprise finishes it; then they take it in as
// one that never failed.
func TestAReplacementAcrossTwoDisksLeftPlannedWaits(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		t.Run(direct, func(t *testing.T) {
			b := acrossPool(t, direct, "t1", []string{"t2"})
			w := b.viewOf()
			renames := 0
			b.fail[b.dirs["t1"]] = func(call, _ string) error {
				if call == "rename" {
					renames++
					return syscall.EIO
				}
				return nil
			}
			if err := w.Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, viewer); !errors.Is(err, ops.ErrDiskLost) {
				t.Fatalf("the rename: %v, want one that stays planned", err)
			}
			b.fail[b.dirs["t1"]] = nil
			if renames == 0 {
				t.Fatal("nothing was renamed on t1")
			}
			if open := b.openViewOps(); len(open) != 1 || open[0].State != catalog.OpPlanned || open[0].TrashDisk() != "t2" {
				t.Fatalf("the view's journal: %+v", open)
			}
			b.passes(3)
			if got := b.readMedia("t1", "Films/a.mkv") + ", " + b.readMedia("t1", "Films/b.mkv") + ", " + b.readMedia("t2", "Films/b.mkv") + ", " + b.readMedia("t2", "Films/a.mkv"); got != "the film at a, absent, absent, absent" {
				t.Errorf("while it is planned, t1's a.mkv, t1's b.mkv, t2's b.mkv, t2's a.mkv: %s", got)
			}
			if got := b.count("SELECT count(*) FROM files"); got != 2 {
				t.Errorf("while it is planned, %d files", got)
			}
			if got := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); got != 0 {
				t.Errorf("while it is planned, %d files in conflict", got)
			}
			if open := b.openViewOps(); len(open) != 1 || open[0].State != catalog.OpPlanned {
				t.Fatalf("the view's journal after the passes: %+v", open)
			}
			if err := w.Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			b.passes(6)
			b.replacedAcross("t1", []string{"t2"})
		})
	}
}

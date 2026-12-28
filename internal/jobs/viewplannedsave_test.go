package jobs

import (
	"errors"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/ops"
)

// A replacement through the view, a.mkv onto b.mkv on the disk it presents both from, left planned by its rename
// failing once b.mkv's copy is in that disk's trash, the disk then away; meanwhile a program saves a new version of
// a.mkv directly on the other disk. The passes wait: a copy of a.mkv sits at a name of an operation planned on its
// disk, which only a reprise can tell (specs.md §15.4; jobs.modInput). Once the disk is back and the view's reprise
// has finished the rename, the passes take the replacement in with the new version: b.mkv holds it on both disks,
// a.mkv is gone, and each older version is in a trash. TLC found the model deciding the save while the replacement
// was planned, a modeling mistake (conformance/models/README.md, 2026-12-12): the view's operation was then never
// taken in.
func TestAReplacementLeftPlannedWhileItsSourceIsSavedOnTheOtherDiskSettles(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		t.Run(direct, func(t *testing.T) {
			b := newBenchWith(t, "[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Films/a.mkv", "x")
				b.write(id, "Films/b.mkv", "the other film")
			}
			b.scan(true)
			b.lookedOnItsClock()
			disk := b.presented("Films/a.mkv")
			if got := b.presented("Films/b.mkv"); got != disk {
				t.Fatalf("a.mkv presented from %s, b.mkv from %s", disk, got)
			}
			other := map[string]string{"t1": "t2", "t2": "t1"}[disk]
			w := b.viewOf()
			// The first rename on that disk sends b.mkv's copy to its trash; the second, a.mkv's onto b.mkv, fails.
			renames := 0
			b.fail[b.dirs[disk]] = func(call, _ string) error {
				if call == "rename" {
					renames++
					if renames > 1 {
						return syscall.EIO
					}
				}
				return nil
			}
			if err := w.Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, viewer); !errors.Is(err, ops.ErrDiskLost) {
				t.Fatalf("the rename: %v, want one that stays planned", err)
			}
			b.fail[b.dirs[disk]] = nil
			if open := b.openViewOps(); len(open) != 1 || open[0].State != catalog.OpPlanned {
				t.Fatalf("the view's journal: %+v", open)
			}
			b.gone[b.dirs[disk]] = true
			b.write(other, "Films/a.mkv.part", "a new version")
			b.rename(other, "Films/a.mkv.part", "Films/a.mkv")
			b.now = max(b.now, b.ctimeOf(other, "Films/a.mkv")+settleNS)
			for range 3 {
				if out := b.pass(); len(out.Decisions) != 0 {
					t.Errorf("while %s is away, a pass decides %+v", disk, out.Decisions)
				}
				b.now += settleNS + 60_000_000_000
			}
			b.gone[b.dirs[disk]] = false
			if err := w.Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			b.viewSettled(t, "Films/a.mkv", "Films/b.mkv")
			for _, id := range []string{"t1", "t2"} {
				if got := b.readMedia(id, "Films/b.mkv"); got != "a new version" {
					t.Errorf("%s holds at b.mkv %q", id, got)
				}
				if got := b.readMedia(id, "Films/a.mkv"); got != "absent" {
					t.Errorf("%s still holds a.mkv: %q", id, got)
				}
			}
			for _, version := range []string{"x", "the other film"} {
				got := b.contentAnywhere(version)
				if len(got) == 0 {
					t.Errorf("%q is nowhere", version)
				}
				for _, place := range got {
					if !strings.Contains(place, "/trash/") {
						t.Errorf("%q is at %s, out of a trash", version, place)
					}
				}
			}
		})
	}
}

// A program saves a new version of a.mkv directly on the disk the view presents it from, before any pass records it;
// then a.mkv is renamed through the view onto b.mkv, whose rename fails once b.mkv's copy is in that disk's trash, the
// disk then lost and back; the view's reprise finishes the rename of the new version. The passes take it in: a.mkv
// went where the view renamed it (flaw 78's remedy, "the source too"), b.mkv's copy there lost to that overwriting
// move, and the rename is followed on the other disk: b.mkv holds the new version on both disks, a.mkv is gone, and
// each older version is in a trash, under propagate as under restore. TLC found the model taking b.mkv's copy for
// a new version of b.mkv there, a modeling mistake (conformance/models/README.md, 2026-12-12).
func TestAReplacementOfASourceSavedDirectlyFinishedByTheViewsRepriseSettles(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		t.Run(direct, func(t *testing.T) {
			b := newBenchWith(t, "[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Films/a.mkv", "x")
				b.write(id, "Films/b.mkv", "the other film")
			}
			b.scan(true)
			b.lookedOnItsClock()
			disk := b.presented("Films/a.mkv")
			if got := b.presented("Films/b.mkv"); got != disk {
				t.Fatalf("a.mkv presented from %s, b.mkv from %s", disk, got)
			}
			b.write(disk, "Films/a.mkv.part", "a new version")
			b.rename(disk, "Films/a.mkv.part", "Films/a.mkv")
			w := b.viewOf()
			renames := 0
			b.fail[b.dirs[disk]] = func(call, _ string) error {
				if call == "rename" {
					renames++
					if renames > 1 {
						return syscall.EIO
					}
				}
				return nil
			}
			if err := w.Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, viewer); !errors.Is(err, ops.ErrDiskLost) {
				t.Fatalf("the rename: %v, want one that stays planned", err)
			}
			b.fail[b.dirs[disk]] = nil
			if err := w.Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			if open := b.openViewOps(); len(open) != 1 || open[0].State != catalog.OpDone {
				t.Fatalf("the view's journal after its reprise: %+v", open)
			}
			b.now = max(b.now, b.ctimeOf(disk, "Films/b.mkv")+settleNS)
			b.viewSettled(t, "Films/a.mkv", "Films/b.mkv")
			for _, id := range []string{"t1", "t2"} {
				if got := b.readMedia(id, "Films/b.mkv"); got != "a new version" {
					t.Errorf("%s holds at b.mkv %q", id, got)
				}
				if got := b.readMedia(id, "Films/a.mkv"); got != "absent" {
					t.Errorf("%s still holds a.mkv: %q", id, got)
				}
			}
			for _, version := range []string{"x", "the other film"} {
				got := b.contentAnywhere(version)
				if len(got) == 0 {
					t.Errorf("%q is nowhere", version)
				}
				for _, place := range got {
					if !strings.Contains(place, "/trash/") {
						t.Errorf("%q is at %s, out of a trash", version, place)
					}
				}
			}
		})
	}
}

// A program saves a new version of a.mkv directly on the disk the view does not present it from; then a.mkv is
// renamed through the view onto b.mkv, and the view's disk is lost before any pass. The pass records the save while
// that disk is away, its copy of a.mkv stale. The disk back, its stale copy is found where the view renamed it, which
// the pass follows as it follows any copy's move (solver.wanted), b.mkv's copy there lost to that overwriting move: b.mkv
// holds the new version on both disks, a.mkv is gone, and each older version is in a trash, under propagate as under
// restore. TLC found the model leaving a stale copy's move unfollowed, a modeling mistake
// (conformance/models/README.md, 2026-12-12).
func TestASourceSavedOnTheOtherDiskWhileTheViewsDiskIsLostAfterItsReplacementSettles(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		t.Run(direct, func(t *testing.T) {
			b := newBenchWith(t, "[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Films/a.mkv", "x")
				b.write(id, "Films/b.mkv", "the other film")
			}
			b.scan(true)
			b.lookedOnItsClock()
			disk := b.presented("Films/a.mkv")
			other := map[string]string{"t1": "t2", "t2": "t1"}[disk]
			b.write(other, "Films/a.mkv.part", "a new version")
			b.rename(other, "Films/a.mkv.part", "Films/a.mkv")
			if err := b.viewOf().Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			b.gone[b.dirs[disk]] = true
			b.now = max(b.now, b.ctimeOf(other, "Films/a.mkv")+settleNS)
			b.passes(3)
			if got := b.text("SELECT c.state FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = ? AND CAST(f.lpath AS TEXT) = 'Films/a.mkv'", disk); got != "stale" {
				t.Fatalf("while %s is away, its copy of a.mkv is %q", disk, got)
			}
			b.gone[b.dirs[disk]] = false
			b.viewSettled(t, "Films/a.mkv", "Films/b.mkv")
			for _, id := range []string{"t1", "t2"} {
				if got := b.readMedia(id, "Films/b.mkv"); got != "a new version" {
					t.Errorf("%s holds at b.mkv %q", id, got)
				}
				if got := b.readMedia(id, "Films/a.mkv"); got != "absent" {
					t.Errorf("%s still holds a.mkv: %q", id, got)
				}
			}
			for _, version := range []string{"x", "the other film"} {
				got := b.contentAnywhere(version)
				if len(got) == 0 {
					t.Errorf("%q is nowhere", version)
				}
				for _, place := range got {
					if !strings.Contains(place, "/trash/") {
						t.Errorf("%q is at %s, out of a trash", version, place)
					}
				}
			}
		})
	}
}

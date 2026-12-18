package jobs

import (
	"slices"
	"testing"
)

// A file replaced, through the view or directly, by a rename onto its name on a disk that stays, while its other disk is
// lost; that disk then failed, or taken out of the pool: the copy of the file replaced there, which no trash job can
// reach, is dropped from the catalog, the file with it, and the file renamed takes its name; the view's replacement is
// taken in (specs.md §15.4; the maintainer's remedy of 2026-12-12, "gone with its disk, deletions too", flaw 82 of
// conformance/models/README.md: before, the file replaced kept its row and its name for good). On a disk failed, the
// rename of the copy there waits as any job on a disk not writable, disk-unavailable (§14.1).
func TestAFileReplacedWhileItsOtherDiskIsLostThenTakenOutSettles(t *testing.T) {
	for _, by := range []string{"the view, lost first", "the view, lost after a pass", "a user on the disk"} {
		for _, how := range []string{"failed", "retired"} {
			t.Run(by+", "+how, func(t *testing.T) {
				b := newBench(t, "t1", "t2")
				for _, id := range []string{"t1", "t2"} {
					b.write(id, "Films/a.mkv", "x")
					b.write(id, "Films/b.mkv", "the other film")
				}
				b.scan(true)
				stays, other := "t1", "t2"
				switch by {
				case "the view, lost first":
					b.gone[b.dirs[other]] = true
					if err := b.viewOf().Rename(t.Context(), "Films/b.mkv", "Films/a.mkv", false, viewer); err != nil {
						t.Fatal(err)
					}
				case "the view, lost after a pass":
					stays = b.presented("Films/a.mkv")
					other = map[string]string{"t1": "t2", "t2": "t1"}[stays]
					if err := b.viewOf().Rename(t.Context(), "Films/b.mkv", "Films/a.mkv", false, viewer); err != nil {
						t.Fatal(err)
					}
					b.gone[b.dirs[other]] = true
					b.settle()
					b.now += settleNS + 60_000_000_000
				case "a user on the disk":
					b.gone[b.dirs[other]] = true
					b.rename(stays, "Films/b.mkv", "Films/a.mkv")
					b.settle()
					b.now += settleNS + 60_000_000_000
				}
				b.takeOut(other, "failed")
				if how == "retired" {
					b.takeOut(other, "retired")
				}
				for range 4 {
					b.settle()
					b.now += settleNS + 60_000_000_000
				}
				if open := b.openViewOps(); len(open) != 0 {
					t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
				}
				if got := b.readMedia(stays, "Films/a.mkv"); got != "the other film" {
					t.Errorf("%s holds at a.mkv %q", stays, got)
				}
				if got := b.readMedia(stays, "Films/b.mkv"); got != "absent" {
					t.Errorf("%s still holds b.mkv: %q", stays, got)
				}
				if got := b.text("SELECT group_concat(CAST(lpath AS TEXT), ' ') FROM files"); got != "Films/a.mkv" {
					t.Errorf("the catalog holds %s", got)
				}
				out := b.pass()
				waiting := func(o Operation) bool {
					return how == "failed" && o.Disk == other && o.Kind == "rename" && o.Outcome == "disk-unavailable"
				}
				if len(out.Decisions) != 0 || slices.ContainsFunc(out.Operations, func(o Operation) bool { return !waiting(o) }) {
					t.Errorf("one more pass still decides %+v and runs %+v", out.Decisions, out.Operations)
				}
				if got := b.text("SELECT count(*) FROM jobs WHERE kind = 'trash'"); got != "0" {
					t.Errorf("%s trash jobs left", got)
				}
			})
		}
	}
}

// A file deleted on a disk that stays, its other disk failed or taken out before the deletion is decided, or only lost
// then: the copy there is dropped from the catalog, at the decision or at the next pass, the file with it, and no trash
// job is left waiting for a disk no job reaches (flaw 82, "gone with its disk, deletions too"). The copy stays on that
// disk as it is.
func TestAFileDeletedWhileItsOtherDiskIsTakenOutGoes(t *testing.T) {
	for _, when := range []string{"before", "lost before"} {
		for _, how := range []string{"failed", "retired"} {
			t.Run(when+", "+how, func(t *testing.T) {
				b := newBench(t, "t1", "t2")
				for _, id := range []string{"t1", "t2"} {
					b.write(id, "Films/a.mkv", "x")
				}
				b.scan(true)
				if when == "lost before" {
					b.gone[b.dirs["t2"]] = true
				} else {
					b.takeOut("t2", "failed")
					if how == "retired" {
						b.takeOut("t2", "retired")
					}
				}
				b.remove("t1", "Films/a.mkv")
				b.settle()
				b.now += settleNS + 60_000_000_000
				// Decided with the disk taken out already: dropped by the decision itself, with no job queued.
				if got := b.text("SELECT count(*) FROM files") + " " + b.text("SELECT count(*) FROM jobs"); when == "before" && got != "0 0" {
					t.Errorf("after the deletion's decision, files and jobs: %s", got)
				}
				if when == "lost before" {
					b.takeOut("t2", "failed")
					if how == "retired" {
						b.takeOut("t2", "retired")
					}
				}
				for range 2 {
					b.settle()
					b.now += settleNS + 60_000_000_000
				}
				if got := b.text("SELECT count(*) FROM files"); got != "0" {
					t.Errorf("%s files left in the catalog", got)
				}
				if got := b.text("SELECT count(*) FROM jobs"); got != "0" {
					t.Errorf("%s jobs left", got)
				}
				if got := b.readMedia("t2", "Films/a.mkv"); got != "x" {
					t.Errorf("t2 holds at a.mkv %q", got)
				}
				if out := b.pass(); len(out.Decisions) != 0 || len(out.Operations) != 0 {
					t.Errorf("one more pass still decides %+v and runs %+v", out.Decisions, out.Operations)
				}
			})
		}
	}
}

// A deletion queued on two disks away, one of which is then taken out: the copy of the disk taken out goes with its
// job, whichever disk comes first, and the other's job waits for its disk.
func TestADeletionQueuedOnADiskTakenOutGoesBesideOneThatWaits(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "Films/a.mkv", "x")
	}
	b.scan(true)
	b.gone[b.dirs["t1"]] = true
	b.gone[b.dirs["t2"]] = true
	b.remove("t3", "Films/a.mkv")
	b.settle()
	b.now += settleNS + 60_000_000_000
	if got := b.text("SELECT coalesce(group_concat(dst_disk, ' '), '') FROM (SELECT dst_disk FROM jobs WHERE kind = 'trash' ORDER BY dst_disk)"); got != "t1 t2" {
		t.Fatalf("trash jobs on %q, want t1 t2", got)
	}
	b.takeOut("t2", "failed")
	b.pass()
	if got := b.text("SELECT coalesce(group_concat(dst_disk, ' '), '') FROM (SELECT dst_disk FROM jobs WHERE kind = 'trash' ORDER BY dst_disk)"); got != "t1" {
		t.Errorf("trash jobs on %q, want t1", got)
	}
	if got := b.text("SELECT coalesce(group_concat(disk_id, ' '), '') FROM (SELECT disk_id FROM copies ORDER BY disk_id)"); got != "t1" {
		t.Errorf("copies on %q, want t1", got)
	}
}

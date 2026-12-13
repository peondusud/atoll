package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/config"
)

// A file's rename through the view, done on the disk of the copy presented, which no pass took in before that disk was
// failed, or taken out of the pool: never read again, the disk shows no walk the rename, and the pass carries it out on
// the other disks from the journal, the file going to its new name there as a disk behind follows a rename, then takes
// the operation in (specs.md §21.2; the maintainer's remedy of 2026-12-11, "carried out on the other disks"). Before,
// the operation stayed open for good, the file at its old name on the other disk, and a folder's rename through the
// view at those names was refused for good.
func TestAViewRenameDoneOnADiskThenTakenOutIsCarriedOutOnTheOthers(t *testing.T) {
	for _, how := range []string{"failed", "retired"} {
		t.Run(how, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Films/a.mkv", "x")
			}
			b.scan(true)
			disk := b.presented("Films/a.mkv")
			other := map[string]string{"t1": "t2", "t2": "t1"}[disk]
			if err := b.viewOf().Rename(t.Context(), "Films/a.mkv", "Films/c.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			b.takeOut(disk, how)
			for range 3 {
				b.settle()
				b.now += settleNS + 60_000_000_000
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
			}
			if got := b.readMedia(other, "Films/c.mkv"); got != "x" {
				t.Errorf("%s holds at c.mkv %q", other, got)
			}
			if got := b.readMedia(other, "Films/a.mkv"); got != "absent" {
				t.Errorf("%s still holds a.mkv: %q", other, got)
			}
			if got := b.text("SELECT CAST(lpath AS TEXT) FROM files"); got != "Films/c.mkv" {
				t.Errorf("the catalog holds the file at %s", got)
			}
			if got := b.presented("Films/c.mkv"); got != other {
				t.Errorf("the view presents c.mkv from %q, want %s", got, other)
			}
			if got := b.presented("Films/a.mkv"); got != "" {
				t.Errorf("the view still presents a.mkv from %s", got)
			}
			out := b.pass()
			if len(out.Decisions) != 0 || len(out.Operations) != 0 {
				t.Errorf("one more pass still decides %+v and runs %+v", out.Decisions, out.Operations)
			}
		})
	}
}

// takeOut fails a disk, or takes it out of the pool, before any pass.
func (b *bench) takeOut(disk, how string) {
	b.t.Helper()
	switch how {
	case "failed":
		for i := range b.config.Disks {
			if b.config.Disks[i].ID == disk {
				b.config.Disks[i].State = config.DiskFailed
			}
		}
	case "retired":
		b.withoutDisk(disk)
	}
}

// The same of a replacement through the view, a file renamed onto another's name on the disk of the copies presented,
// and of a deletion through the view: carried out on the other disk from the journal, the file replaced or deleted
// there to its trash, the file renamed going to the name it took, and the operations taken in.
func TestAViewReplacementOrDeletionDoneOnADiskThenTakenOutIsCarriedOutOnTheOthers(t *testing.T) {
	for _, how := range []string{"failed", "retired"} {
		t.Run("a replacement, "+how, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Films/a.mkv", "x")
				b.write(id, "Films/b.mkv", "the other film")
			}
			b.scan(true)
			disk := b.presented("Films/b.mkv")
			if got := b.presented("Films/a.mkv"); got != disk {
				t.Fatalf("a.mkv presented from %s, b.mkv from %s", got, disk)
			}
			other := map[string]string{"t1": "t2", "t2": "t1"}[disk]
			if err := b.viewOf().Rename(t.Context(), "Films/b.mkv", "Films/a.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			b.takeOut(disk, how)
			for range 3 {
				b.settle()
				b.now += settleNS + 60_000_000_000
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
			}
			if got := b.readMedia(other, "Films/a.mkv"); got != "the other film" {
				t.Errorf("%s holds at a.mkv %q", other, got)
			}
			if got := b.readMedia(other, "Films/b.mkv"); got != "absent" {
				t.Errorf("%s still holds b.mkv: %q", other, got)
			}
			if got := b.contentAnywhere("x"); len(got) != 2 {
				t.Errorf("the file replaced is at %v, want on %s and in %s's trash", got, disk, other)
			}
			if got := b.text("SELECT group_concat(CAST(lpath AS TEXT), ' ') FROM files"); got != "Films/a.mkv" {
				t.Errorf("the catalog holds %s", got)
			}
			if out := b.pass(); len(out.Decisions) != 0 || len(out.Operations) != 0 {
				t.Errorf("one more pass still decides %+v and runs %+v", out.Decisions, out.Operations)
			}
		})
		t.Run("a deletion, "+how, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Films/a.mkv", "x")
			}
			b.scan(true)
			disk := b.presented("Films/a.mkv")
			other := map[string]string{"t1": "t2", "t2": "t1"}[disk]
			if err := b.viewOf().Unlink(t.Context(), "Films/a.mkv", viewer); err != nil {
				t.Fatal(err)
			}
			b.takeOut(disk, how)
			for range 3 {
				b.settle()
				b.now += settleNS + 60_000_000_000
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
			}
			if got := b.readMedia(other, "Films/a.mkv"); got != "absent" {
				t.Errorf("%s still holds a.mkv: %q", other, got)
			}
			if got := b.presented("Films/a.mkv"); got != "" {
				t.Errorf("the view presents a.mkv from %s", got)
			}
			if out := b.pass(); len(out.Decisions) != 0 || len(out.Operations) != 0 {
				t.Errorf("one more pass still decides %+v and runs %+v", out.Decisions, out.Operations)
			}
		})
	}
}

// A disk only missing may come back with what the view did there: its operations wait, as they always did, the file at
// its old name on the other disk; once the disk is back, its walk finds the rename and the pass follows it.
func TestAViewRenameDoneOnADiskMissingWaitsForIt(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Films/a.mkv", "x")
	}
	b.scan(true)
	disk := b.presented("Films/a.mkv")
	other := map[string]string{"t1": "t2", "t2": "t1"}[disk]
	if err := b.viewOf().Rename(t.Context(), "Films/a.mkv", "Films/c.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.gone[b.dirs[disk]] = true
	for range 3 {
		b.settle()
		b.now += settleNS + 60_000_000_000
	}
	if open := b.openViewOps(); len(open) != 1 {
		t.Errorf("%d operations of the view open, want the rename's", len(open))
	}
	if got := b.readMedia(other, "Films/a.mkv"); got != "x" {
		t.Errorf("%s holds at a.mkv %q while %s is missing", other, got, disk)
	}
	b.gone[b.dirs[disk]] = false
	b.viewSettled(t, "Films/a.mkv", "Films/c.mkv")
	if got := b.readMedia(other, "Films/c.mkv"); got != "x" {
		t.Errorf("%s holds at c.mkv %q once %s is back", other, got, disk)
	}
}

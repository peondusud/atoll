package jobs

import (
	"slices"
	"testing"
)

// A file's rename through the view, done on the disk of the copy presented, that disk failed before any pass: the first
// pass starts the clock of its copy there from the journal (carriedOut), and the next renames the copy on the other
// disk. A dry run of that next pass, `atoll daemon --until-idle --dry-run`, says that rename too: it reads, as a pass
// does, each file with a copy whose clock the catalog holds, besides what its own looks saw (flaw 100 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-16, "what a pass reads too").
func TestADryRunDecidesAFileWhoseClockAPassStarted(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Films/z.mkv", "film z")
	}
	b.scan(true)
	disk := b.presented("Films/z.mkv")
	if err := b.viewOf().Rename(t.Context(), "Films/z.mkv", "Films/c.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.takeOut(disk, "failed")
	b.pass()
	b.now += settleNS + 60_000_000_000
	dry := b.dryPass()
	real := b.pass()
	want := []Decision{{Path: "Films/z.mkv", Kind: "renamed", To: "Films/c.mkv"}}
	if !slices.Equal(real.Decisions, want) {
		t.Fatalf("the pass decides %+v, want %+v", real.Decisions, want)
	}
	if !slices.Equal(dry.Decisions, real.Decisions) {
		t.Errorf("the dry run decides %+v, the pass after it %+v", dry.Decisions, real.Decisions)
	}
}

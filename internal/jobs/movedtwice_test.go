package jobs

import (
	"fmt"
	"slices"
	"testing"
)

// A file a walk saw moved to a name, decided on a page, and a file a page later that wants that name only by what the
// view's journal says of its copy on a disk taken out (carriedOut), which no walk reads: the first takes the name, and
// the second, the name taken, is decided once, not pulling the first into its page again (the pass's movedTo; flaws
// 98, 99). A dry run says the same as the pass after it: it reads the second by its clock (flaw 100) and takes the name
// the first got on its earlier page as taken, as the pass's rows say (landed).
func TestAFileDecidedOnAnEarlierPageIsNotDecidedAgainForAMoveTheJournalSays(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Films/b.mkv", "film b")
		b.write(id, "Films/z.mkv", "film z")
		for i := range 1000 {
			b.write(id, fmt.Sprintf("Films/m/%04d.mkv", i), "f")
		}
	}
	b.scan(true)
	disk := b.presented("Films/z.mkv")
	other := map[string]string{"t1": "t2", "t2": "t1"}[disk]
	if err := b.viewOf().Rename(t.Context(), "Films/z.mkv", "Films/c.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.takeOut(disk, "failed")
	b.rename(other, "Films/b.mkv", "Films/c.mkv")
	// A thousand files between the two, each due, so that b.mkv and z.mkv fall on two pages.
	for i := range 1000 {
		b.rename(other, fmt.Sprintf("Films/m/%04d.mkv", i), fmt.Sprintf("Films/n/%04d.mkv", i))
	}
	b.pass()
	b.now += settleNS + 60_000_000_000
	dry := b.dryPass()
	real := b.pass()
	if !slices.Equal(dry.Decisions, real.Decisions) {
		t.Errorf("the dry run decides %d, the pass after it %d; first difference %+v", len(dry.Decisions), len(real.Decisions), firstDiff(dry.Decisions, real.Decisions))
	}
	told := map[string]int{}
	var mine []Decision
	for _, d := range real.Decisions {
		told[d.Path]++
		if d.Path == "Films/b.mkv" || d.Path == "Films/z.mkv" {
			mine = append(mine, d)
		}
	}
	for path, n := range told {
		if n > 1 {
			t.Errorf("%s told of %d times", path, n)
		}
	}
	want := []Decision{{Path: "Films/b.mkv", Kind: "renamed", To: "Films/c.mkv"}, {Path: "Films/z.mkv", Kind: "path-taken", To: "Films/c.mkv"}}
	if !slices.Equal(mine, want) {
		t.Errorf("the pass decides %+v, want %+v", mine, want)
	}
}

// firstDiff gives the first decision where two lists differ, as a pair, for a message.
func firstDiff(a, b []Decision) [2]*Decision {
	for i := range max(len(a), len(b)) {
		var x, y *Decision
		if i < len(a) {
			x = &a[i]
		}
		if i < len(b) {
			y = &b[i]
		}
		if x == nil || y == nil || *x != *y {
			return [2]*Decision{x, y}
		}
	}
	return [2]*Decision{}
}

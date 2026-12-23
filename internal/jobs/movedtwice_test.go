package jobs

import (
	"cmp"
	"fmt"
	"slices"
	"testing"
)

// A file a walk saw moved to a name, decided on a page, and a file a page later that wants that name only by what the
// view's journal says of its copy on a disk taken out (carriedOut), which no walk reads: the second comes along to the
// first's page (viewedAt), the first takes the name, and the second keeps its own, the view's rename gone with its disk
// (solver.keepNames; flaw 98), each decided once. A dry run says the same as the pass after it, the second read by its
// clock (flaw 100).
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

// The same file z.mkv wants a second name too, d.mkv, where a user moved its copy on the other disk, and which a third
// file holds on t1 and t3: with c.mkv b.mkv's, z.mkv goes where the user moved it, d.mkv, in conflict there with the
// file that holds it, as one the view never renamed (flaw 99), and a dry run says what the pass after it says. Before,
// z.mkv waited for c.mkv at every pass, path-taken, for good, the view showing its copy on the disk read at neither name.
func TestAFileMovedOnFromANameLostWithADiskGoesWhereTheUserPutIt(t *testing.T) {
	// No replica: t1 failed leaves no copy to make again on t3.
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Films/b.mkv", "film b")
		b.write(id, "Films/z.mkv", "film z")
		for i := range 1000 {
			b.write(id, fmt.Sprintf("Films/m/%04d.mkv", i), "f")
		}
	}
	for _, id := range []string{"t1", "t3"} {
		b.write(id, "Films/d.mkv", "film d")
	}
	b.scan(true)
	// The view presents z.mkv's copy on t1, the older: its rename there is the one the journal carries.
	if disk := b.presented("Films/z.mkv"); disk != "t1" {
		t.Fatalf("z.mkv presented on %s", disk)
	}
	if err := b.viewOf().Rename(t.Context(), "Films/z.mkv", "Films/c.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.takeOut("t1", "failed")
	b.rename("t2", "Films/b.mkv", "Films/c.mkv")
	b.rename("t2", "Films/z.mkv", "Films/d.mkv")
	// A thousand files between b.mkv and z.mkv, each due, so that the two fall on two pages.
	for i := range 1000 {
		b.rename("t2", fmt.Sprintf("Films/m/%04d.mkv", i), fmt.Sprintf("Films/n/%04d.mkv", i))
	}
	b.pass()
	b.now += settleNS + 60_000_000_000
	dry := b.dryPass()
	real := b.pass()
	// The two read their files by pages of their own, a pass those with a copy moved or gone alone: which page a file one
	// before brings along falls in differs, and with it the order of the decisions, not what they are.
	byPath := func(list []Decision) []Decision {
		return slices.SortedStableFunc(slices.Values(list), func(a, b Decision) int { return cmp.Compare(a.Path, b.Path) })
	}
	if d, r := byPath(dry.Decisions), byPath(real.Decisions); !slices.Equal(d, r) {
		t.Errorf("the dry run decides %d, the pass after it %d; first difference %+v", len(d), len(r), firstDiff(d, r))
	}
	mine := func(out *Outcome) []Decision {
		return slices.DeleteFunc(slices.Clone(out.Decisions), func(d Decision) bool { return len(d.Path) != len("Films/b.mkv") })
	}
	want := []Decision{{Path: "Films/b.mkv", Kind: "renamed", To: "Films/c.mkv"}, {Path: "Films/z.mkv", Kind: "deleted"}}
	if got := mine(real); !slices.Equal(got, want) {
		t.Errorf("the pass decides %+v, want %+v", got, want)
	}
	b.now += settleNS + 60_000_000_000
	want = []Decision{{Path: "Films/z.mkv", Kind: "renamed", To: "Films/d.mkv"}, {Path: "Films/d.mkv", Kind: "conflict"}}
	if got := mine(b.pass()); !slices.Equal(got, want) {
		t.Errorf("the next pass decides %+v, want %+v", got, want)
	}
	for at, version := range map[string]string{"t2 Films/c.mkv": "film b", "t2 Films/d.mkv": "film z", "t3 Films/d.mkv": "film d"} {
		if got := b.readMedia(at[:2], at[3:]); got != version {
			t.Errorf("%s holds %q, want %q", at, got, version)
		}
	}
	if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = 'done'"); n != 0 {
		t.Errorf("%d operations of the view not taken in", n)
	}
}

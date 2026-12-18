package jobs

import (
	"fmt"
	"reflect"
	"testing"
)

// Two files moved onto a third's name, each on its own disk, each overwriting the copy there: g.mkv on t1, zz.mkv on
// t2, both onto h.mkv. A pass decides the three together, the movers pulled into h.mkv's page, whatever page each falls
// in: the same decisions and operations whether all three are in one page or zz.mkv in the next (solver.Decide's
// handovers; flaw 76).
func TestTwoFilesMovedOntoOneNameAreDecidedTogetherAcrossPages(t *testing.T) {
	type result struct {
		operations []Operation
		decisions  []Decision
	}
	names := []string{"Films/g.mkv", "Films/h.mkv", "Films/zz.mkv"}
	run := func(apply, apart bool) result {
		b := newBench(t, "t1", "t2")
		for _, id := range []string{"t1", "t2"} {
			for _, n := range names {
				b.write(id, n, "film "+n)
			}
			if apart {
				// g.mkv and h.mkv close the first page, zz.mkv opens the next.
				for i := range 998 {
					b.write(id, fmt.Sprintf("Films/aa/%04d.mkv", i), "f")
				}
			}
		}
		b.scan(true)
		b.rename("t1", "Films/g.mkv", "Films/h.mkv")
		b.rename("t2", "Films/zz.mkv", "Films/h.mkv")
		b.pass()
		b.now += settleNS + 60_000_000_000
		out := b.dryPass()
		if apply {
			out = b.pass()
		}
		var r result
		r.operations = out.Operations
		for _, d := range out.Decisions {
			for _, n := range names {
				if d.Path == n {
					r.decisions = append(r.decisions, d)
				}
			}
		}
		return r
	}
	for _, apply := range []bool{false, true} {
		one, apart := run(apply, false), run(apply, true)
		t.Logf("applied %v: %+v", apply, one)
		if !reflect.DeepEqual(one, apart) {
			t.Errorf("applied %v:\none page    %+v\npages apart %+v", apply, one, apart)
		}
	}
}

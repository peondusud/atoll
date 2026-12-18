package jobs

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
)

// A file moved onto a name another file holds, on a disk where that file has no copy, waits while that file stays: with
// deletes.direct = "restore", one of its copies deleted on another disk is made again, and the name stays its own, in a
// dry run as in a pass, the two files in one page of the pass or in pages of their own, the file holding the name decided
// first. What holds the name was overwritten nowhere: it hands nothing over (solver.Decide's handovers; flaw 76).
func TestAFileMovedOntoANameAFileWithACopyGoneHoldsWaits(t *testing.T) {
	type result struct {
		operations []Operation
		decisions  []Decision
	}
	run := func(apply, apart bool) result {
		b := newBenchWith(t, "[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
		held, mover := "Films/a.mkv", "Films/b.mkv"
		for _, id := range []string{"t1", "t2"} {
			b.write(id, held, "x")
		}
		for _, id := range []string{"t1", "t3"} {
			b.write(id, mover, "the other film")
		}
		b.pagedApart(apart)
		b.scan(true)
		b.remove("t2", held)
		b.rename("t3", mover, held)
		// A first pass starts the clocks of the copy gone and of the copy moved; the next decides them.
		b.pass()
		b.now += settleNS + 60_000_000_000
		out := b.dryPass()
		if apply {
			out = b.pass()
		}
		var r result
		r.operations = out.Operations
		for _, d := range out.Decisions {
			if d.Path == held || d.Path == mover {
				r.decisions = append(r.decisions, d)
			}
		}
		return r
	}
	for _, apply := range []bool{false, true} {
		one, apart := run(apply, false), run(apply, true)
		name := fmt.Sprintf("applied %v", apply)
		if !reflect.DeepEqual(one, apart) {
			t.Errorf("%s:\none page    %+v\npages apart %+v", name, one, apart)
		}
		if !slices.ContainsFunc(one.decisions, func(d Decision) bool { return d.Path == "Films/b.mkv" && d.Kind == "path-taken" }) {
			t.Errorf("%s: decisions %+v, want the file moved waiting, its name taken", name, one.decisions)
		}
		if !slices.ContainsFunc(apart.decisions, func(d Decision) bool { return d.Path == "Films/b.mkv" && d.Kind == "path-taken" }) {
			t.Errorf("%s: pages apart, decisions %+v, want the file moved waiting, its name taken", name, apart.decisions)
		}
	}
}

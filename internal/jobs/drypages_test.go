package jobs

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// A pass decides a file renamed onto another's name on one disk the same, whether the two come in one page of the
// files a pass decides or in pages of their own, the file overwritten first or the one that moved there: what moved
// onto the name comes along with the file it overwrote, and that file with what moved there, in a dry run too, whose
// rows do not say what it decided (solver.Decide's handovers; flaw 76). The rename is followed, or, the other disk's
// copy of the file overwritten edited, the file is a conflict. The rename is made on either disk, the edit on the other.
func TestARenameOntoAnotherFileIsDecidedTheSameAcrossPages(t *testing.T) {
	type result struct {
		operations []Operation
		decisions  []Decision
		files      string
	}
	run := func(on string, edited, moverFirst, apply, apart bool) result {
		b := newBenchWith(t, "", "t1", "t2")
		held, mover := "Films/a.mkv", "Films/b.mkv"
		if moverFirst {
			held, mover = mover, held
		}
		for _, id := range []string{"t1", "t2"} {
			b.write(id, held, "x")
			b.write(id, mover, "the other film")
		}
		b.pagedApart(apart)
		b.scan(true)
		other := map[string]string{"t1": "t2", "t2": "t1"}[on]
		if edited {
			b.changeAgain(other, held, "a new version")
		}
		b.rename(on, mover, held)
		b.now = max(b.now, b.ctimeOf("t1", held)+settleNS, b.ctimeOf("t2", held)+settleNS)
		if !apply {
			out := b.dryPass()
			return result{out.Operations, out.Decisions, ""}
		}
		// Three passes: the first starts the moved copy's clock, the second decides the file overwritten, a deletion or,
		// its other copy edited, a modification, and the third the rename or the conflict, the handover given in the
		// second; all they ran and decided kept, pass by pass, so that a decision a pass later is no other.
		var r result
		for i := range 3 {
			out := b.pass()
			r.operations, r.decisions = append(r.operations, out.Operations...), append(r.decisions, out.Decisions...)
			r.decisions = append(r.decisions, Decision{Path: fmt.Sprintf("the end of pass %d", i)})
			b.now += settleNS + 60_000_000_000
		}
		r.files = b.text("SELECT group_concat(CAST(lpath AS TEXT) || ' ' || state, ', ') FROM (SELECT lpath, state FROM files " +
			"WHERE CAST(lpath AS TEXT) NOT LIKE 'Films/aa/%' ORDER BY lpath)")
		return r
	}
	for _, on := range []string{"t1", "t2"} {
		for _, edited := range []bool{false, true} {
			for _, moverFirst := range []bool{false, true} {
				for _, apply := range []bool{false, true} {
					one, apart := run(on, edited, moverFirst, apply, false), run(on, edited, moverFirst, apply, true)
					name := fmt.Sprintf("renamed on %s, edited %v, the mover first %v, applied %v", on, edited, moverFirst, apply)
					if len(one.operations) == 0 || !reflect.DeepEqual(one, apart) {
						t.Errorf("%s:\none page    %+v\npages apart %+v", name, one, apart)
					}
					if apply && edited && !strings.Contains(one.files, "conflict") {
						t.Errorf("%s: files %s, want a conflict", name, one.files)
					}
					if !slices.ContainsFunc(one.decisions, func(d Decision) bool { return d.Kind != "" }) {
						t.Errorf("%s: no decision", name)
					}
				}
			}
		}
	}
}

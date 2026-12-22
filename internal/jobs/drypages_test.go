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

// Two films moved directly onto the two names of a third, its own on t2 and the one its copy on t1 is behind at, and the
// third edited on t3: a dry run decides them the same, whether they come in one page of the files it reads or in three.
// The first to have moved, decided on a page before the third's, is passed over there, and the second comes along all the
// same: its copies left at its own name go to the trash. Without it on that page, the dry run said that it takes the
// third's name, which a pass does not do.
func TestTwoFilesMovedOntoTheNamesOfAThirdAreDecidedTheSameAcrossPages(t *testing.T) {
	run := func(apart bool) ([]Decision, []Operation) {
		b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n", "t1", "t2", "t3")
		for _, id := range b.ids() {
			b.write(id, "Films/a.mkv", "film A")
			b.write(id, "Films/z.mkv", "film Z")
			b.write(id, "Films/c.mkv", "film C")
		}
		if apart {
			for i := range 1000 {
				b.write("t1", fmt.Sprintf("Films/aa/%04d.mkv", i), "f")
				b.write("t1", fmt.Sprintf("Films/bb/%04d.mkv", i), "f")
			}
		}
		b.scan(true)
		b.passesLater(2)
		pastTick()
		b.gone[b.dirs["t1"]] = true
		b.rename("t2", "Films/z.mkv", "Films/b.mkv")
		b.rename("t3", "Films/z.mkv", "Films/b.mkv")
		pastTick()
		b.passesLater(2)
		b.changeAgain("t3", "Films/b.mkv", "film Z, a new version")
		b.rename("t1", "Films/a.mkv", "Films/z.mkv")
		b.rename("t2", "Films/c.mkv", "Films/b.mkv")
		b.gone[b.dirs["t1"]] = false
		pastTick()
		b.now += settleNS + 60_000_000_000
		out := b.dryPass()
		return out.Decisions, out.Operations
	}
	decisions, operations := run(false)
	want := []Decision{{Path: "Films/a.mkv", Kind: "renamed", To: "Films/z.mkv"}, {Path: "Films/c.mkv", Kind: "deleted"}}
	if !reflect.DeepEqual(decisions, want) {
		t.Fatalf("one page decides %+v, want %+v", decisions, want)
	}
	if d, o := run(true); !reflect.DeepEqual(d, decisions) || !reflect.DeepEqual(o, operations) {
		t.Errorf("one page    %+v %+v\npages apart %+v %+v", decisions, operations, d, o)
	}
}

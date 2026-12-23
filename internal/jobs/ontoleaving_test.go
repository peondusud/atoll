package jobs

import (
	"fmt"
	"slices"
	"testing"
)

// A film deleted, directly or through the view, while a disk that holds it is away, then another renamed to its name,
// directly or through the view: once the disk is back, its copy of the first goes to the trash, as its user wanted, and
// the second takes the name on every disk, in no conflict (specs.md §15.12, Rivals; flaw 99 of
// conformance/models/README.md; the random test of the passes, seed 228140). Before, the second joined the first there,
// in conflict, and the deletion was canceled, as only a deletion no pass had taken in yet kept a name from its rivals.
func TestAFileRenamedOntoOneWhoseDeletionWaitsForADiskAwayTakesItsName(t *testing.T) {
	for _, tc := range []struct {
		direct                string
		deletedThere, renamed bool // through the view
	}{
		{"propagate", true, true},
		{"propagate", true, false},
		{"propagate", false, true},
		{"propagate", false, false},
		{"restore", true, true},
		{"restore", true, false},
	} {
		for _, on := range [][]string{{"t1"}, {"t1", "t2", "t3"}} {
			for _, during := range []bool{false, true} {
				name := fmt.Sprintf("%s, deleted through the view %v, renamed through it %v, on %d, a pass before the disk is back %v",
					tc.direct, tc.deletedThere, tc.renamed, len(on), during)
				t.Run(name, func(t *testing.T) {
					b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = %d\n[deletes]\ndirect = %q\n", len(on)-1, tc.direct),
						"t1", "t2", "t3")
					for _, id := range b.ids() {
						b.write(id, "keep.mkv", "the rest")
						b.write(id, "Films/x.mkv", "film x")
						if slices.Contains(on, id) {
							b.write(id, "Films/y.mkv", "film y")
						}
					}
					b.scan(true)
					settlesThroughView(t, b)
					pastTick()
					b.gone[b.dirs["t3"]] = true
					b.realClock()
					if tc.deletedThere {
						if err := b.gatedView().Unlink(t.Context(), "Films/x.mkv", viewer); err != nil {
							t.Fatal(err)
						}
					} else {
						b.remove("t1", "Films/x.mkv")
					}
					b.passesLater(3)
					if n := b.count("SELECT count(*) FROM jobs WHERE kind = 'trash' AND reason = 'deleted' AND state = 'queued'"); n != 1 {
						t.Fatalf("%d deletions wait for the disk away, want 1: %s", n, b.filesLine())
					}
					pastTick()
					b.realClock()
					if tc.renamed {
						if err := b.gatedView().Rename(t.Context(), "Films/y.mkv", "Films/x.mkv", false, viewer); err != nil {
							t.Fatal(err)
						}
					} else {
						b.rename("t1", "Films/y.mkv", "Films/x.mkv")
					}
					pastTick()
					if during {
						b.passesLater(1)
					}
					delete(b.gone, b.dirs["t3"])
					restsAsTheDaemon(t, b)
					for _, id := range b.ids() {
						want := "absent"
						if slices.Contains(on, id) {
							want = "film y"
						}
						if got := b.readMedia(id, "Films/x.mkv"); got != want {
							t.Errorf("%s holds %q at Films/x.mkv, want %q: %s", id, got, want, b.filesLine())
						}
						if got := b.readMedia(id, "Films/y.mkv"); got != "absent" {
							t.Errorf("%s still holds %q at Films/y.mkv", id, got)
						}
					}
					if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
						t.Errorf("%d files in conflict: %s", n, b.filesLine())
					}
				})
			}
		}
	}
}

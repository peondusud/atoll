package jobs

import (
	"slices"
	"testing"
)

// Two overwriting moves crossed on the two disks, a.mkv moved onto b.mkv directly on t2 and b.mkv onto a.mkv on t1,
// under either deletes.direct, a disk lost once between or not: the files hold each other's target and are decided
// together (specs.md §15.12), each taking the other's name on both disks. Both versions are kept, each at one name, and
// the pool comes to rest. ViewNames.tla does not decide them together under restore yet (ViewMvOverRestoreLive,
// conformance/models/README.md).
func TestCrossedOverwritingMovesSettleAsASwap(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		for _, lost := range []bool{false, true} {
			name := direct
			if lost {
				name += ", t1 lost once"
			}
			t.Run(name, func(t *testing.T) {
				b := newBenchWith(t, "[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2")
				for _, id := range []string{"t1", "t2"} {
					b.write(id, "Films/a.mkv", "the first")
					b.write(id, "Films/b.mkv", "the second")
				}
				b.scan(true)
				b.rename("t2", "Films/a.mkv", "Films/b.mkv")
				b.rename("t1", "Films/b.mkv", "Films/a.mkv")
				if lost {
					b.pass()
					b.gone[b.dirs["t1"]] = true
					b.pass()
					b.gone[b.dirs["t1"]] = false
				}
				for range 5 {
					b.settle()
					b.now += settleNS + 60_000_000_000
				}
				for _, id := range []string{"t1", "t2"} {
					if a, bb := b.readMedia(id, "Films/a.mkv"), b.readMedia(id, "Films/b.mkv"); a != "the second" || bb != "the first" {
						t.Errorf("%s holds a %q, b %q", id, a, bb)
					}
				}
				if got := b.text("SELECT group_concat(CAST(lpath AS TEXT) || ':' || state, ' ') FROM (SELECT lpath, state FROM files ORDER BY lpath)"); got != "Films/a.mkv:ok Films/b.mkv:ok" {
					t.Errorf("the catalog holds %s", got)
				}
				if got := b.contentAnywhere("the first"); !slices.Contains(got, "t1:media/Films/b.mkv") || !slices.Contains(got, "t2:media/Films/b.mkv") {
					t.Errorf("the first is at %v", got)
				}
				if out := b.pass(); len(out.Decisions) != 0 || len(out.Operations) != 0 {
					t.Errorf("one more pass still decides %+v and runs %+v", out.Decisions, out.Operations)
				}
			})
		}
	}
}

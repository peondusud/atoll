package jobs

import "testing"

func TestAnEditIsTakenInOnceItsCopyFollowsAFolderOfTheView(t *testing.T) {
	for _, lost := range []string{"failed", "retired"} {
		t.Run(lost, func(t *testing.T) {
			b := benchOnTheKernelsClock(t, "propagate", 1, map[string][]string{"B/g": {"t3"}, "B/h": {"t3"}})
			pastTick()
			b.write("t2", "B/h", "an edit made directly on t2")
			pastTick()
			b.realClock()
			renamedInView(t, b, "B", "C")
			pastTick()
			b.realClock()
			unlinkedInView(t, b, "C/h")
			if got := b.readMedia("t2", "C/h"); got != "an edit made directly on t2" {
				t.Fatalf("t2 holds %q once the view removed the film", got)
			}
			b.pass()
			b.neverReadAgain(lost, "t3")
			b.now += settleNS
			passes := b.asTheDaemon(t)
			if out := b.pass(); len(out.Decisions)+len(out.Operations) > 0 {
				t.Errorf("after the daemon's %d passes, a whole one decides %+v and does %+v", len(passes), out.Decisions, out.Operations)
			}
			for _, id := range []string{"t1", "t2"} {
				if got := b.readMedia(id, "C/h"); got != "an edit made directly on t2" {
					t.Errorf("%s holds %q at C/h, want the edit", id, got)
				}
			}
		})
	}
}

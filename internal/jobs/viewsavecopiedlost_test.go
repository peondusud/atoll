package jobs

import (
	"strconv"
	"testing"
)

func TestASaveCopiedToADiskThenLostStaysOnTheOthers(t *testing.T) {
	const film, show, saved = "Films/g.mkv", "Shows/g.mkv", "saved on t2"
	all := []string{"t1", "t2", "t3"}
	for _, c := range []struct {
		how, direct string
		replicas    int
	}{
		{"failed", "propagate", 2},
		{"failed", "restore", 1},
		{"retired", "propagate", 1},
		{"retired", "restore", 2},
	} {
		t.Run(c.how+" "+c.direct+" "+strconv.Itoa(c.replicas), func(t *testing.T) {
			b := benchOnTheKernelsClock(t, c.direct+"\"\ndebounce = \"1s", c.replicas, map[string][]string{film: all[:c.replicas+1], show: all[:c.replicas+1]})
			due := func() {
				b.realClock()
				b.waitUntil(b.now + 1_050_000_000)
				b.pass()
			}
			if err := b.gatedView().Unlink(t.Context(), show, viewer); err != nil {
				t.Fatal(err)
			}
			due()
			if err := b.gatedView().Rename(t.Context(), film, show, false, viewer); err != nil {
				t.Fatal(err)
			}
			saveThroughView(t, b, "t2", show, saved)
			due()
			if got := b.readMedia("t1", show); got != saved {
				t.Fatalf("t1 holds %q at %s, want the save", got, show)
			}
			b.neverReadAgain(c.how, "t1")
			b.realClock()
			b.pass()
			b.passesLater(6)
			for _, id := range all[1:] {
				if got := b.readMedia(id, show); got != saved {
					t.Errorf("%s holds %q at %s, want the save", id, got, show)
				}
				if got := b.readMedia(id, film); got != "absent" {
					t.Errorf("%s holds %q at %s, want nothing", id, got, film)
				}
			}
		})
	}
}

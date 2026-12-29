package jobs

import (
	"fmt"
	"testing"
)

func TestAFileMadeAgainAtANameTheViewTookAwayOutlivesTheDiskOfThatAct(t *testing.T) {
	const saved, made = "saved through the view", "made again through the view"
	all := []string{"t1", "t2", "t3"}
	for _, direct := range []string{"propagate", "restore"} {
		for _, state := range []string{"failed", "retired"} {
			for passes := 1; passes <= 3; passes++ {
				t.Run(fmt.Sprintf("%s, %s after %d", direct, state, passes), func(t *testing.T) {
					b := benchOnTheKernelsClock(t, direct, 2, map[string][]string{"A/h.mkv": all, "A/k.mkv": all})
					saveThroughView(t, b, "t1", "A/h.mkv", saved)
					unlinkedInView(t, b, "A/h.mkv")
					madeInView(t, b, "t2", "A/h.mkv.save", made)
					b.passesLater(passes)
					b.neverReadAgain(state, "t1")
					b.passesLater(6)
					for _, id := range all[1:] {
						if got := b.readMedia(id, "A/h.mkv.save"); got != made {
							t.Errorf("%s holds %q at A/h.mkv.save, want %q", id, got, made)
						}
						if got := b.readMedia(id, "A/h.mkv"); got != "absent" {
							t.Errorf("%s holds %q at A/h.mkv", id, got)
						}
					}
					b.settledView()
				})
			}
		}
	}
}

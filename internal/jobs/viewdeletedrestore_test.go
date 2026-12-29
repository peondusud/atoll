package jobs

import (
	"fmt"
	"testing"
)

func TestAFilmSavedRenamedAndDeletedInAFolderJustRenamedStaysDeleted(t *testing.T) {
	all := []string{"t1", "t2", "t3"}
	for _, direct := range []string{"propagate", "restore"} {
		for _, replicas := range []int{0, 1, 2} {
			t.Run(fmt.Sprintf("%s, %d", direct, replicas), func(t *testing.T) {
				b := benchOnTheKernelsClock(t, direct, replicas, map[string][]string{"A/g.mkv": all, "A/k.mkv": all})
				renamedInView(t, b, "A", "B")
				renamedInView(t, b, "B/g.mkv", "B/h.mkv")
				saveThroughView(t, b, "t3", "B/h.mkv", "saved through the view")
				renamedInView(t, b, "B/h.mkv", "B/x.mkv")
				unlinkedInView(t, b, "B/x.mkv")
				b.passesLater(6)
				for _, id := range all {
					for _, name := range []string{"A/g.mkv", "B/g.mkv", "B/h.mkv", "B/x.mkv"} {
						if got := b.readMedia(id, name); got != "absent" {
							t.Errorf("%s holds %q at %s", id, got, name)
						}
					}
				}
				b.settledView()
			})
		}
	}
}

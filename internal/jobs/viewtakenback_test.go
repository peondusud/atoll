package jobs

import "testing"

func TestAFilmTakenBackToItsOldNameHasItsReplicaOnceADiskIsLost(t *testing.T) {
	const before, after = "A/g.mkv", "C/g.mkv"
	all := []string{"t1", "t2", "t3"}
	for _, state := range []string{"retired", "failed"} {
		for _, direct := range []string{"propagate", "restore"} {
			t.Run(state+", "+direct, func(t *testing.T) {
				b := benchOnTheKernelsClock(t, direct, 1, map[string][]string{before: all, "A/k.mkv": all, "F/m.mkv": all})
				b.actsOfForm(t, "rename A C; save "+after+" t1; move t2 "+after+" "+before+"; away t3")
				b.neverReadAgain("failed", "t3")
				if state == "retired" {
					b.withoutDisk("t3")
				}
				b.realClock()
				b.now += settleNS + 60_000_000_000
				b.asTheDaemon(t)
				for name, want := range map[string]string{before: "film " + before, after: "saved on t1"} {
					for _, id := range []string{"t1", "t2"} {
						if got := b.readMedia(id, name); got != want {
							t.Errorf("%s holds %q at %s, want %q: %s", id, got, name, want, b.filesLine())
						}
					}
				}
			})
		}
	}
}

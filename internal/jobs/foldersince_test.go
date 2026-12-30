package jobs

import (
	"fmt"
	"testing"
)

func TestAFilmPutInAFolderMadeAgainAtItsOldNameStaysThere(t *testing.T) {
	for replicas := range 3 {
		for _, on := range []string{"t1", "t2", "t3"} {
			for before := range 3 {
				t.Run(fmt.Sprintf("%d replicas, on %s, %d passes before", replicas, on, before), func(t *testing.T) {
					b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = %d\n", replicas), "t1", "t2", "t3")
					b.write("t1", "B/g.mkv", "a film")
					b.scan(true)
					b.passesLater(2)
					pastTick()
					for _, id := range []string{"t1", "t2", "t3"} {
						if b.readMedia(id, "B/g.mkv") != "absent" {
							b.rename(id, "B", "D")
						}
					}
					pastTick()
					b.write(on, "B/h.mkv", "a new film")
					for range before {
						b.pass()
						pastTick()
					}
					b.passesLater(4)
					if out := b.pass(); len(out.Decisions)+len(out.Operations) > 0 {
						t.Errorf("no rest: %+v %+v", out.Decisions, out.Operations)
					}
					for name, text := range map[string]string{"B/h.mkv": "a new film", "D/g.mkv": "a film", "D/h.mkv": "", "B/g.mkv": ""} {
						n := 0
						for _, id := range []string{"t1", "t2", "t3"} {
							switch got := b.readMedia(id, name); {
							case got == text && text != "":
								n++
							case got != "absent":
								t.Errorf("%s holds %q at %s", id, got, name)
							}
						}
						if text != "" && n != replicas+1 {
							t.Errorf("%d copies of %s, want %d", n, name, replicas+1)
						}
					}
				})
			}
		}
	}
}

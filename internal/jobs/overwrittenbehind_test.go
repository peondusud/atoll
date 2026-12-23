package jobs

import (
	"fmt"
	"testing"
)

func TestACopyBehindThatAnotherFileOverwroteLeavesItsDisk(t *testing.T) {
	const b1, g1, h1 = "Films/B/g.mkv", "Films/F/g.mkv", "Films/F/h.mkv"
	for _, settle := range []string{"0s", "10m"} {
		for _, away := range []bool{true, false} {
			t.Run(fmt.Sprintf("settle %s, away %v", settle, away), func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \""+settle+"\"\nreplicas = 1\n", "t1", "t2", "t3")
				besideTheRest(b)
				for _, id := range b.ids() {
					b.write(id, g1, "film g")
					b.write(id, h1, "film h")
				}
				b.write("t1", b1, "film b")
				b.write("t3", b1, "film b")
				b.scan(true)
				b.passesLater(2)
				pastTick()
				b.realClock()
				b.rename("t1", b1, g1)
				b.rename("t3", g1, h1)
				b.rename("t2", h1, g1)
				if away {
					b.gone = map[string]bool{b.dirs["t1"]: true}
					b.passesLater(3)
					b.gone = map[string]bool{}
				}
				b.passesLater(4)
				last := b.passesLater(1)
				for _, o := range last.Operations {
					if o.Kind != KindRename || o.Outcome != "path-taken" {
						t.Errorf("the last pass does %+v", o)
					}
				}
				for _, film := range []string{"film b", "film g", "film h"} {
					n := 0
					for _, id := range b.ids() {
						for _, name := range []string{b1, g1, h1} {
							if b.readMedia(id, name) == film {
								n++
							}
						}
					}
					if n < 2 {
						t.Errorf("%s has %d copies: %s", film, n, b.filesLine())
					}
				}
			})
		}
	}
}

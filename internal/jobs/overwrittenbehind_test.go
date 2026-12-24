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
				for at, want := range map[string]string{
					"t2 " + h1: "film g", "t3 " + h1: "film g",
					"t1 " + g1: "film b", "t2 " + g1: "film h",
				} {
					if got := b.readMedia(at[:2], at[3:]); got != want {
						t.Errorf("%s holds %q, want %q: %s", at, got, want, b.filesLine())
					}
				}
				if state := b.text("SELECT state FROM files WHERE lpath = CAST('" + g1 + "' AS BLOB)"); state != "conflict" {
					t.Errorf("the two films at the name are %s: %s", state, b.filesLine())
				}
				if n, m := inTrash(b, b1, "deleted"), inTrash(b, h1, "renamed"); n != 1 || m != 1 {
					t.Errorf("the trash holds %d second copies of film b and %d of film h, want one of each", n, m)
				}
			})
		}
	}
}

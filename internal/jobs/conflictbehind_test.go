package jobs

import (
	"fmt"
	"slices"
	"testing"
)

func TestAFileInConflictKeepsItsCopyBehindFromAnotherAtItsName(t *testing.T) {
	const old, now, film, third = "Films/g.mkv", "Films/h.mkv", "Films/z.mkv", "Films/w.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, resolved := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, resolved %v", direct, resolved), func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
				besideTheRest(b)
				for _, id := range b.ids() {
					b.write(id, old, "film h")
					b.write(id, film, "film z")
					b.write(id, third, "film w")
				}
				b.scan(true)
				b.passesLater(2)
				pastTick()
				b.realClock()
				b.gone = map[string]bool{b.dirs["t3"]: true}
				b.rename("t1", old, now)
				b.rename("t2", third, old)
				b.passesLater(3)
				b.neverVerified()
				b.rename("t2", old, now)
				b.passesLater(3)
				if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 1 {
					t.Fatalf("%d files in conflict: %s", n, b.filesLine())
				}
				b.exec("UPDATE copies SET verified_ns = ?", b.now)
				b.rename("t3", film, now)
				b.gone = map[string]bool{}
				var last *Outcome
				for range 5 {
					last = b.passesLater(1)
					if slices.ContainsFunc(last.Operations, func(o Operation) bool { return o.Kind == KindTrash }) {
						t.Errorf("sent to the trash: %+v", last.Operations)
					}
				}
				for _, id := range []string{"t1", "t2"} {
					if got := b.readMedia(id, film); got != "film z" {
						t.Errorf("%s holds %q at %s", id, got, film)
					}
					if got := b.readMedia(id, now); got != map[string]string{"t1": "film h", "t2": "film w"}[id] {
						t.Errorf("%s holds %q at %s", id, got, now)
					}
				}
				if got := b.readMedia("t3", old); got != "film h" {
					t.Errorf("t3 holds %q at the old name: %+v", got, last)
				}
				if !resolved {
					return
				}
				b.now += 60_000_000_000
				b.resolve(now, "t1")
				if last = b.passesLater(6); len(last.Decisions)+len(last.Operations) != 0 {
					t.Errorf("once resolved, the last pass does %+v %+v", last.Decisions, last.Operations)
				}
				if first, other := b.readMedia("t1", now), b.readMedia("t3", now); first != "film h" || other != "film z" {
					t.Errorf("once resolved, t1 holds %q and t3 %q at %s", first, other, now)
				}
				if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 1 {
					t.Errorf("once resolved, %d files in conflict: %s", n, b.filesLine())
				}
			})
		}
	}
}

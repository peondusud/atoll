package jobs

import (
	"fmt"
	"testing"
)

// A film renamed through the view onto another's name, B/h onto B/g, on the disk the view presents them from, t1; then
// that name saved through the view, landing on t3, while on t1 the first film's copy, which the view put at B/g, is
// moved directly to B/g.save, before the pass or as it looks at t1. The save was made for the file the view presented
// at B/g, the first film, which has left both its names since, by a user's move: the save waits for it no more, and is
// a file at B/g, replicated, the first film at B/g.save on every disk, and the view's operations taken in (specs.md
// §15.10; the random test of the passes, seed 144835, reduced; a regression of this branch, never released). Before,
// the save waited with no row for good, Atoll's own view hiding it, and the view's operations were never taken in.
func TestASaveForAFileThatLeftItsNamesSinceIsAFileThere(t *testing.T) {
	const sbg, sbh = "Shows/B/g.mkv", "Shows/B/h.mkv"
	for _, during := range []bool{false, true} {
		t.Run(fmt.Sprintf("during=%v", during), func(t *testing.T) {
			rules := "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"restore\"\n"
			b := newBenchWith(t, rules, "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, sbg, "film "+sbg)
				b.write(id, sbh, "film "+sbh)
			}
			b.scan(true)
			b.passesLater(2)
			b.write("t3", sbg, "edited "+sbg)
			pastTick()
			b.realClock()
			if err := b.gatedView().Rename(t.Context(), sbh, sbg, false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			saveThroughView(t, b, "t3", sbg, "saved "+sbg)
			moved := false
			move := func() {
				moved = true
				b.rename("t1", sbg, sbg+".save")
				pastTick()
			}
			if !during {
				move()
			}
			b.fail = map[string]func(call, name string) error{b.dirs["t1"]: func(call, name string) error {
				if !moved && call == "info" && name == "media" {
					move()
				}
				return nil
			}}
			b.passesLater(1)
			b.fail = map[string]func(call, name string) error{}
			if !moved {
				t.Fatal("the pass never looked at t1's root")
			}
			b.realClock()
			b.now += settleNS + 60_000_000_000
			b.asTheDaemon(t)
			if out := b.passesLater(1); len(out.Decisions) != 0 || len(out.Operations) != 0 {
				t.Errorf("a whole pass after the daemon's still decides %+v and runs %+v", out.Decisions, out.Operations)
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("%d operations of the view no pass took in: %+v", len(open), open)
			}
			saved := 0
			for _, id := range b.ids() {
				if b.readMedia(id, sbg) == "saved "+sbg {
					saved++
				}
				if got, want := b.readMedia(id, sbg+".save"), "film "+sbh; got != want {
					t.Errorf("%s: %s = %q, want %q", id, sbg+".save", got, want)
				}
			}
			if saved != 2 {
				t.Errorf("the save is on %d disks, want 2", saved)
			}
			if n := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = ?", []byte(sbg)); n != 2 {
				t.Errorf("%s has %d copies in the catalog, want 2", sbg, n)
			}
		})
	}
}

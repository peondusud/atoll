package jobs

import (
	"fmt"
	"testing"
)

// A file changed on t1 while t2 is away, decided modified by its size alone, its copy on t2 stale; changed on t1 again,
// to the same size, while the pass that decided it runs, before its replica is made: the next pass has no copy in sync
// to compare the change with, the only other one stale, and its modification waits; that pass then sends the stale copy
// to the trash, t2 back, which lets the change be decided. It asks for the next pass at once, which decides the change
// and makes its replica (specs.md §15.12; flaw 152 of conformance/models/README.md, the maintainer's remedy of
// 2026-12-21, "next pass at once"). Before, the passes came to rest, and the file's new version stayed in one copy until
// the rescan (the random test of the passes, seed 81545; in v0.1.1 too).
func TestAModificationThatWaitedGoesOnOnceAJobOfItsFileRan(t *testing.T) {
	for _, form := range []string{"directly", "through the view"} {
		t.Run(form, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"propagate\"\n", "t1", "t2", "t3")
			for _, id := range []string{"t1", "t2", "t3"} {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, "Shows/A/h.mkv", "film Shows/A/h")
			}
			b.passesLater(2)
			change := func(text string) {
				if form == "directly" {
					b.write("t1", "Shows/A/h.mkv", text)
				} else {
					saveWithout(t, b, "t2", "t1", "Shows/A/h.mkv", text)
				}
			}
			pastTick()
			change("saved 1 Shows/A/h")
			pastTick()
			// At the first call of the pass on t3, the file changes again.
			changed := false
			b.fail = map[string]func(call, name string) error{b.dirs["t3"]: func(string, string) error {
				if !changed {
					changed = true
					fail := b.fail
					b.fail = map[string]func(call, name string) error{}
					pastTick()
					change("saved 3 Shows/A/h")
					b.fail = fail
				}
				return nil
			}}
			b.gone = map[string]bool{b.dirs["t2"]: true}
			b.passesLater(1)
			b.fail = map[string]func(call, name string) error{}
			b.gone = map[string]bool{}
			if err := b.gatedView().Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			restsAsTheDaemon(t, b)
			held := 0
			for _, id := range []string{"t1", "t2", "t3"} {
				switch got := b.readMedia(id, "Shows/A/h.mkv"); got {
				case "saved 3 Shows/A/h":
					held++
				case "absent":
				default:
					t.Errorf("%s holds %q: %s", id, got, b.filesLine())
				}
			}
			if held != 2 {
				t.Errorf("the change is in %d copies, want 2: %s", held, b.filesLine())
			}
		})
	}
}

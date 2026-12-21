package jobs

import (
	"fmt"
	"testing"
)

// A film renamed through the view, its copy on t3 left behind the rename as a save through the view lands at the new name
// on t3 during the pass that takes the rename in, while another operation of the view stays open: the walk of t3 then
// finds the save at the film's path, the file made again (specs.md §15.10, "as on one disk"), on a disk that still holds
// the film's copy behind, at its old name. One disk holds one row of a file: the save waits with no row until the copy
// behind lets go of it, and the save is then the film's version everywhere, the version before in the trash (§15.12;
// register line 279 of CONFIRM.md). Before, the walk gave the file a second row on t3 and failed, and every pass with it,
// for good (found by the random test of the passes, seed 82942; a regression of this branch, never released: v0.1.1
// recorded the save, and its replicas came at the next whole pass).
func TestASaveThroughTheViewWhereTheFilesCopyIsBehindWaitsForItsRow(t *testing.T) {
	for _, form := range []string{"another operation open", "another operation open, no reprise", "no other operation"} {
		t.Run(form, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \"propagate\"\n", "t1", "t2", "t3")
			for _, id := range []string{"t1", "t2", "t3"} {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, "Shows/A/h.mkv", "film Shows/A/h")
			}
			b.write("t1", "Films/h.mkv", "film Films/h")
			b.passesLater(2)
			pastTick()
			if err := b.gatedView().Rename(t.Context(), "Films/h.mkv", "Films/g.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			b.passesLater(1)
			pastTick()
			if form != "no other operation" {
				if err := b.gatedView().Unlink(t.Context(), "Shows/A/h.mkv", viewer); err != nil {
					t.Fatal(err)
				}
			}
			pastTick()
			// At the first call of the pass on t3, the save lands there.
			saved := false
			b.fail = map[string]func(call, name string) error{b.dirs["t3"]: func(string, string) error {
				if !saved {
					saved = true
					fail := b.fail
					b.fail = map[string]func(call, name string) error{}
					pastTick()
					saveWithout(t, b, "", "t3", "Films/g.mkv", "saved Films/g")
					b.fail = fail
				}
				return nil
			}}
			b.passesLater(1)
			b.fail = map[string]func(call, name string) error{}
			if form != "another operation open, no reprise" {
				if err := b.gatedView().Reprise(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			restsAsTheDaemon(t, b)
			for _, id := range []string{"t1", "t2", "t3"} {
				if got := b.readMedia(id, "Films/g.mkv"); got != "saved Films/g" {
					t.Errorf("%s holds %q at Films/g.mkv: %s", id, got, b.filesLine())
				}
				if got := b.readMedia(id, "Films/h.mkv"); got != "absent" {
					t.Errorf("%s holds %q at Films/h.mkv: %s", id, got, b.filesLine())
				}
			}
			if !b.holdsSomewhere("film Films/h") {
				t.Errorf("the version before the save is on no disk: %s", b.filesLine())
			}
		})
	}
}

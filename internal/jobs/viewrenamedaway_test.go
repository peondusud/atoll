package jobs

import (
	"fmt"
	"testing"
)

// A film renamed through the view, onto another file or to a free name, then deleted through the view or not, and a
// new file saved through the view at its old name, on a disk that held no copy of the film, before a pass followed:
// the new file is a file of its own (specs.md §15.10; conformance/models/README.md, flaw 150, the maintainer's remedy
// of 2026-12-21, "two files", as for flaw 145). Before, the pass that walked that disk joined it to the film, still at
// that name in the catalog, as a copy of another size: a conflict, and the film's copy on the disk behind stayed at
// the old name; found by the random test of the passes, seed 73118, where a second save during a pass followed.
func TestAFileSavedThroughTheViewAtANameItRenamedAwayIsAFileOfItsOwn(t *testing.T) {
	const g, h = "Shows/A/g.mkv", "Shows/A/h.mkv"
	for _, form := range []struct {
		name              string
		onto, deleted     bool
		againDuringAPass  bool
		wantG, wantLastAt string
	}{
		{name: "renamed onto another, deleted, saved where no copy was", onto: true, deleted: true, wantLastAt: "saved 1"},
		{name: "renamed onto another, deleted, saved again during a pass", onto: true, deleted: true, againDuringAPass: true, wantLastAt: "saved 2"},
		{name: "renamed to a free name, saved where no copy was", wantG: "film h", wantLastAt: "saved 1"},
	} {
		t.Run(form.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
			}
			if form.onto {
				b.write("t1", g, "film g")
				b.write("t2", g, "film g")
			}
			b.write("t2", h, "film h")
			b.write("t3", h, "film h")
			b.scan(true)
			b.passesLater(2)
			pastTick()
			b.realClock()
			if err := b.gatedView().Rename(t.Context(), h, g, false, viewer); err != nil {
				t.Fatal(err)
			}
			if form.deleted {
				pastTick()
				b.realClock()
				if err := b.gatedView().Unlink(t.Context(), g, viewer); err != nil {
					t.Fatal(err)
				}
			}
			pastTick()
			saveWithout(t, b, "", "t1", h, "saved 1")
			pastTick()
			if form.againDuringAPass {
				calls := 25
				b.fail = map[string]func(call, name string) error{b.dirs["t2"]: func(string, string) error {
					if calls--; calls == -1 {
						fail := b.fail
						b.fail = map[string]func(call, name string) error{}
						pastTick()
						saveWithout(t, b, "", "t2", h, "saved 2")
						pastTick()
						b.fail = fail
					}
					return nil
				}}
				b.passesLater(1)
				b.fail = map[string]func(call, name string) error{}
			}
			restsAsTheDaemon(t, b)
			for _, id := range b.ids() {
				if got := b.readMedia(id, h); got != "absent" && got != form.wantLastAt {
					t.Errorf("%s holds %q at %s: %s", id, got, h, b.filesLine())
				}
				if got := b.readMedia(id, g); got != "absent" && got != form.wantG {
					t.Errorf("%s holds %q at %s: %s", id, got, g, b.filesLine())
				}
			}
			if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
				t.Errorf("%d files in conflict: %s", n, b.filesLine())
			}
		})
	}
}

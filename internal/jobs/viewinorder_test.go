package jobs

import (
	"fmt"
	"testing"
)

// Through the view, a folder renamed, then a file of it renamed onto another of it, the one it replaced to the trash,
// then, in some forms, the file deleted at that name and a new file saved there on another disk; the disk the view did
// it on then alive, failed or taken out of the pool, all before a pass. The pass carries out what the view did in the
// order of its journal, below the folder it had just renamed too, whatever became of that disk: the file replaced goes
// to the trash before its name is taken again, the one deleted too, and the save is a file of its own (specs.md §21.2;
// flaw 160 of conformance/models/README.md, the maintainer's remedy of 2026-12-22, "in order"). Before, the file
// replaced followed the folder's rename on the other disks instead of going to the trash, then waited for the name the
// save took, at each pass, for good, mergerfs presenting it there rather than the save; with the disk taken out, the
// file renamed and the one it replaced ended in conflict, or the passes never came to rest (found by the random test of
// the passes, seed 105894; in v0.1.1 too).
func TestTheViewsOperationsBelowAFolderItRenamedAreCarriedOutInOrder(t *testing.T) {
	type form struct {
		name                   string
		deleted, saved         bool
		how                    string
		everywhere, passBefore bool
		wantG, wantH           string
	}
	for _, f := range []form{
		{name: "replaced, then deleted, then saved", deleted: true, saved: true, how: "alive", wantG: "absent", wantH: "saved 1"},
		{name: "replaced, then saved", saved: true, how: "alive", wantG: "absent", wantH: "saved 1"},
		{name: "replaced, then deleted, then saved, its disk failed", deleted: true, saved: true, how: "failed", wantG: "absent", wantH: "saved 1"},
		{name: "replaced, then deleted, then saved, its disk taken out", deleted: true, saved: true, how: "retired", wantG: "absent", wantH: "saved 1"},
		{name: "replaced, its disk taken out", how: "retired", wantG: "absent", wantH: "film g"},
		{name: "replaced, then deleted, its disk taken out", deleted: true, how: "retired", wantG: "absent", wantH: "absent"},
		{name: "replaced, then saved, its disk failed", saved: true, how: "failed", wantG: "absent", wantH: "saved 1"},
		{name: "replaced, then saved, its disk taken out", saved: true, how: "retired", wantG: "absent", wantH: "saved 1"},
		{name: "replaced, then saved over its copy", saved: true, how: "alive", everywhere: true, wantG: "absent", wantH: "saved 1"},
		{name: "replaced, then saved over its copy, its disk failed after a pass", saved: true, how: "failed", everywhere: true, passBefore: true, wantG: "absent", wantH: "saved 1"},
		{name: "replaced, then saved over its copy, its disk taken out after a pass", saved: true, how: "retired", everywhere: true, passBefore: true, wantG: "absent", wantH: "saved 1"},
	} {
		t.Run(f.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, "Shows/A/g.mkv", "film g")
			}
			b.write("t1", "Shows/A/h.mkv", "film h")
			b.write("t3", "Shows/A/h.mkv", "film h")
			if f.everywhere {
				b.write("t2", "Shows/A/h.mkv", "film h")
			}
			b.scan(true)
			b.passesLater(2)
			pastTick()
			b.realClock()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(b.gatedView().Rename(t.Context(), "Shows/A", "Shows/B", false, viewer))
			pastTick()
			must(b.gatedView().Rename(t.Context(), "Shows/B/g.mkv", "Shows/B/h.mkv", false, viewer))
			pastTick()
			if f.deleted {
				must(b.gatedView().Unlink(t.Context(), "Shows/B/h.mkv", viewer))
				pastTick()
			}
			if f.saved {
				saveWithout(t, b, "", "t2", "Shows/B/h.mkv", "saved 1")
				pastTick()
			}
			if f.passBefore {
				b.pass()
				pastTick()
			}
			var lost []string
			if f.how != "alive" {
				b.neverReadAgain(f.how, "t1")
				lost = []string{"t1"}
			}
			restsAsTheDaemon(t, b, lost...)
			for _, id := range []string{"t2", "t3"} {
				if got := b.readMedia(id, "Shows/B/g.mkv"); got != f.wantG {
					t.Errorf("%s holds %q at B/g: %s", id, got, b.filesLine())
				}
				// The save stays where it was made, or reaches t3 as a version of film g, whose copy was there.
				if got := b.readMedia(id, "Shows/B/h.mkv"); got != f.wantH && (!f.saved || id != "t3" || got != "absent") {
					t.Errorf("%s holds %q at B/h, not %q: %s", id, got, f.wantH, b.filesLine())
				}
				if got := b.readMedia(id, "Shows/A/h.mkv"); got != "absent" {
					t.Errorf("%s holds %q at A/h: %s", id, got, b.filesLine())
				}
			}
			if b.count("SELECT count(*) FROM files WHERE state = 'conflict'") > 0 {
				t.Errorf("a conflict: %s", b.filesLine())
			}
		})
	}
}

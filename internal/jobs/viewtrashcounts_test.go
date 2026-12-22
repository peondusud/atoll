package jobs

import (
	"fmt"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A film renamed through the view onto another's name, the view sending the copy it replaced on its disk to the
// trash; then, while the pass that follows sends the other film's copy on another disk to the trash as that rename's
// deletion, that name saved through the view on that disk, which sends that copy to the trash before the pass does.
// The journal of the view says which copy it sent there, by its inode: that copy is in the trash already, its row
// goes, and the other film's deletion ends there; the save is the new version of the file the view presented at that
// name, the film renamed, replicated at once (specs.md §21.2; flaw 163 of conformance/models/README.md, the
// maintainer's remedy of 2026-12-22, "its trash counts"). Before, the pass's trash job found the save there and ended
// changed, and the catalog kept that copy as the other film's: the save in one copy, the other film's old copy kept on
// a third disk as in sync, until the net let go of the view's operations a day later; with a disk taken out, the
// save's replica ended changed at every pass (the random test of the passes, seed 138768, reduced). In both forms,
// the third disk kept or taken out.
func TestASaveThroughTheViewDuringTheTrashOfTheCopyItReplacedCounts(t *testing.T) {
	const fh, sag, sbh, saved = "Films/h.mkv", "Shows/A/g.mkv", "Shows/B/h.mkv", "saved Shows/B/h.mkv"
	for _, away := range []bool{false, true} {
		t.Run(fmt.Sprintf("away=%v", away), func(t *testing.T) {
			rules := "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"restore\"\n"
			b := newBenchWith(t, rules, "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, fh, "film "+fh)
				b.write(id, sbh, "film "+sbh)
			}
			b.write("t2", sag, "film "+sag)
			b.write("t3", sag, "film "+sag)
			b.scan(true)
			b.passesLater(2)
			pastTick()
			b.realClock()
			if err := b.gatedView().Rename(t.Context(), sag, sbh, false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			b.passesLater(1)
			pastTick()
			// The save, through the view, lands on t1 as the pass's trash job there makes its way to the trash.
			saving := false
			b.fail = map[string]func(call, name string) error{b.dirs["t1"]: func(_, name string) error {
				if name != "trash" || saving {
					return nil
				}
				saving = true
				fail := b.fail
				b.fail = map[string]func(call, name string) error{}
				pastTick()
				saveThroughView(t, b, "t1", sbh, saved)
				b.fail = fail
				return nil
			}}
			b.passesLater(1)
			b.fail = map[string]func(call, name string) error{}
			if !saving {
				t.Fatal("the pass sent nothing to the trash on t1")
			}
			if away {
				b.neverReadAgain("failed", "t3")
				if _, err := catalog.DropPlannedOn(t.Context(), b.db, "t3", b.now); err != nil {
					t.Fatal(err)
				}
				b.base += rules
				b.withoutDisk("t3")
			}
			b.realClock()
			b.now += settleNS + 60_000_000_000
			b.asTheDaemon(t)
			b.holdsEverywhere(sbh, saved, 2)
			for _, id := range b.ids() {
				if got := b.readMedia(id, sag); got != "absent" {
					t.Errorf("%s holds %q at %s, which the view's user renamed", id, got, sag)
				}
			}
			if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = 'done'"); n != 0 {
				t.Errorf("%d operations of the view not taken in", n)
			}
			if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
				t.Errorf("%d files in conflict: %s", n, b.filesLine())
			}
		})
	}
}

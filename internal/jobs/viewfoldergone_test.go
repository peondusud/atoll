package jobs

import (
	"fmt"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A folder renamed through the view whose files have their copies on one disk alone, which then fails, leaves the pool
// or is unplugged before a pass took that rename in: the walks of the other disks find the folder renamed there, empty,
// which says nothing of the files below it, and only the next pass takes the view's rename in from its journal. The pass
// that found it asks for that one at once, and has the disk walked again (viewFolderMoves; specs.md §15.13, §21.2;
// observation 26 of conformance/models/README.md, the maintainer's choice of 2026-12-19, "next pass at once"). Before,
// the daemon's passes stopped there, the file left at the old name, the operation open, until the next rescan (the
// random test of the passes, seed 97554).
func TestAFolderTheViewRenamedOverADiskThatLeftIsTakenInByTheDaemon(t *testing.T) {
	for _, how := range []string{"taken out", "failed", "unplugged"} {
		t.Run(how, func(t *testing.T) {
			rules := "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"restore\"\n"
			b := newBenchWith(t, rules, "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.mkdir(id, "Shows/B")
			}
			b.write("t2", "Shows/B/h.mkv", "film Shows/B/h.mkv")
			b.scan(true)
			b.passesLater(2)
			pastTick()
			if err := b.gatedView().Rename(t.Context(), "Shows/B", "Shows/C", false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			switch how {
			case "unplugged":
				b.gone[b.dirs["t2"]] = true
			default:
				b.neverReadAgain("failed", "t2")
				if how == "taken out" {
					if _, err := catalog.DropPlannedOn(t.Context(), b.db, "t2", b.now); err != nil {
						t.Fatal(err)
					}
					b.base += rules
					b.withoutDisk("t2")
				}
			}
			b.realClock()
			b.now += settleNS + 60_000_000_000
			b.asTheDaemon(t)
			if b.count("SELECT count(*) FROM files WHERE lpath = CAST('Shows/C/h.mkv' AS BLOB)") != 1 {
				t.Errorf("after the daemon's passes, the catalog holds %s", b.filesLine())
			}
			if out := b.pass(); len(out.Decisions) > 0 {
				t.Errorf("a whole pass after the daemon's decides %+v", out.Decisions)
			}
		})
	}
}

package trash

import (
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// Retire answers for the copy on the disk it is asked of, whatever surplus copy of the file comes before it: each stays
// below the file's level here, as the other copies alone do not reach it (specs.md §13.3, §17.3).
func TestRetireAnswersForTheDiskAskedOf(t *testing.T) {
	b := newBench(t)
	b.exec("UPDATE copies SET state = 'surplus' WHERE disk_id = 't2'")
	dry, err := Open(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	defer dry.Close()
	for _, disk := range []string{"t2", "t3"} {
		if got, err := dry.Retire(t.Context(), b.fileA(), disk, catalog.ReasonRebalance); err != nil || got != "below-level" {
			t.Errorf("%s: %q, %v", disk, got, err)
		}
	}
}

// The level a prune keeps a file at is the larger of the one the last look recorded and the configuration's: a
// configuration that now asks for fewer copies sends none to the trash before a look records its level (specs.md
// §17.3).
func TestAPruneKeepsTheLevelTheLastLookRecorded(t *testing.T) {
	b := newBench(t)
	b.exec("UPDATE files SET replicas_target = 2")
	items, _ := b.prune()
	if len(items) != 1 || items[0].Outcome != "below-level" || !b.sourceThere() {
		t.Errorf("%+v", items)
	}
}

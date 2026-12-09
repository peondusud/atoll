package trash

import (
	"testing"

	"github.com/peondusud/atoll/internal/config"
)

// drainingAfterPrune is pruned, with a disk the configuration then marks draining: t3's copy of a is in t3's trash, and
// nothing is at a on t1.
func drainingAfterPrune(t *testing.T, id string) *bench {
	t.Helper()
	b := pruned(t)
	for i := range b.config.Disks {
		if b.config.Disks[i].ID == id {
			b.config.Disks[i].State = config.DiskDraining
		}
	}
	return b
}

// A draining disk is a target for nothing: no entry is copied to one, and none goes back to its own disk while that
// disk drains, each saying disk-unavailable with nothing journaled. Its trash is read all the same, so that its entry
// can be put on another disk (specs.md §17.4, §18).
func TestADrainingDiskTakesNoRestore(t *testing.T) {
	t.Run("to a draining disk", func(t *testing.T) {
		b := drainingAfterPrune(t, "t1")
		outcomes, summary := b.restoredTo("a", "t1", true)
		if len(outcomes) != 1 || outcomes[0] != outcomeUnavailable || summary.Stayed != 1 {
			t.Errorf("%v, %+v", outcomes, summary)
		}
		if b.read("t1", "a") != "" || b.partsOn("t1") != 0 || b.count("SELECT count(*) FROM ops WHERE kind IN ('create', 'restore', 'mkdir')") != 0 {
			t.Error("a draining disk was written to, or an operation journaled for it")
		}
	})
	t.Run("back to its own disk, draining", func(t *testing.T) {
		b := drainingAfterPrune(t, "t3")
		outcomes, summary := b.restored("a")
		if len(outcomes) != 1 || outcomes[0] != outcomeUnavailable || summary.Stayed != 1 {
			t.Errorf("%v, %+v", outcomes, summary)
		}
		if b.read("t3", "a") != "" || b.count("SELECT count(*) FROM ops WHERE kind IN ('create', 'restore', 'mkdir')") != 0 {
			t.Error("a draining disk was written to, or an operation journaled for it")
		}
	})
	t.Run("to its own disk by name, draining", func(t *testing.T) {
		b := drainingAfterPrune(t, "t3")
		outcomes, _ := b.restoredTo("a", "t3", true)
		if len(outcomes) != 1 || outcomes[0] != outcomeUnavailable || b.read("t3", "a") != "" {
			t.Errorf("%v, t3 holds %q", outcomes, b.read("t3", "a"))
		}
	})
	t.Run("from a draining disk to another", func(t *testing.T) {
		b := drainingAfterPrune(t, "t3")
		outcomes, _ := b.restoredTo("a", "t1", true)
		if len(outcomes) != 1 || outcomes[0] != OutcomeRestored || b.read("t1", "a") != "x" {
			t.Errorf("%v, t1 holds %q", outcomes, b.read("t1", "a"))
		}
	})
	t.Run("a dry run says so too", func(t *testing.T) {
		b := drainingAfterPrune(t, "t1")
		if outcomes, _ := b.restoredTo("a", "t1", false); len(outcomes) != 1 || outcomes[0] != outcomeUnavailable {
			t.Errorf("%v", outcomes)
		}
	})
}

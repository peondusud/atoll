package trash

import (
	"testing"
)

// A disk is away in a session while it is missing, as its row says or as the session found it, and may be found
// again; one failed or retired is out of the pool for good, and is not away, nor is one there (specs.md §10).
func TestADiskIsAwayOnlyWhileMissing(t *testing.T) {
	b := newBench(t)
	b.exec("UPDATE disks SET state = 'failed' WHERE id = 't3'")
	s := b.opened()
	if s.Away("t1") {
		t.Error("t1, there, is away")
	}
	// A look of the session's finds t1 missing.
	if err := s.MarkMissing(t.Context(), "t1"); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"t1": true, "t2": false, "t3": false, "none": false} {
		if got := s.Away(id); got != want {
			t.Errorf("%s away: %v, want %v", id, got, want)
		}
	}
}

// What a session began with is the highest ids the catalog had given as it opened: an operation journaled since is
// past it (specs.md §9).
func TestASessionKeepsTheIDsGivenAsItOpened(t *testing.T) {
	b := trashed(t, "b")
	op, file := b.count("SELECT max(id) FROM ops"), b.count("SELECT max(id) FROM files")
	s := b.opened()
	b.prune()
	if began := s.Began(); began.Op != int64(op) || began.File != int64(file) {
		t.Errorf("began at op %d, file %d, want %d, %d", began.Op, began.File, op, file)
	}
}

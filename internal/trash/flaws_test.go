//go:build flaws

package trash

import (
	"slices"
	"testing"
)

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 105 of conformance/models/README.md, found by TLC in Trash.tla's TrashCorrupt on 2026-12-17: an entry
// overwritten whose version the file has again, as atoll trash restore --to makes it, its entry kept, and whose copies a
// scrub then found corrupt, holds the file's last sound bytes; a purge for room takes it with no look, as it does any
// entry overwritten. Here the entry's reason and the copies' state are set in the catalog, the rest of the trace
// (an edit, its refresh, a deletion, the restore --to, the rot) being the model's.
func TestFlaw105AnEntryHoldingTheFileOfCorruptCopiesStaysForRoom(t *testing.T) {
	b := newBench(t)
	b.prunedSurplus()
	for _, q := range []string{
		"UPDATE trash SET reason = 'overwritten'",
		"UPDATE copies SET state = 'corrupt'",
		"UPDATE files SET state = 'corrupt'",
	} {
		if _, err := b.db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	b.overFull()
	if got := b.purgedWhy(); !slices.Equal(got, nil) || b.count("SELECT count(*) FROM trash") != 1 {
		t.Errorf("the file's last sound bytes went for room: %v, %d in the trash", got, b.count("SELECT count(*) FROM trash"))
	}
}

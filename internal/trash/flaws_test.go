//go:build flaws

package trash

import (
	"testing"
)

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 105's second form (Trash.tla, NoKeptLost: FlawTrashRotConflict), open: atoll trash restore --to copies an entry
// of a version before onto a disk where its file has another version, which makes the file a conflict (specs.md §17.4,
// §15.10); that copy, unverified, rots, which a scrub finds, and the entry is its version's last sound bytes. The
// catalog's hash of the file is the other version, so that the purge for room takes the entry with no look. Here the
// catalog as the trace leaves it: t1's copy corrupt holds the entry's version, the file's hash another.
func TestFlaw105AnEntryOfAVersionACopyInConflictHoldsStaysForRoom(t *testing.T) {
	b := newBench(t)
	b.sameVersionOverwritten()
	b.exec("UPDATE copies SET state = 'corrupt' WHERE disk_id = 't1'")
	b.exec("UPDATE files SET state = 'conflict', blake3 = zeroblob(32)")
	b.overFull()
	if got := b.purgedWhy(); len(got) != 0 || b.count("SELECT count(*) FROM trash") != 1 {
		t.Errorf("for room: %v, %d in the trash", got, b.count("SELECT count(*) FROM trash"))
	}
}

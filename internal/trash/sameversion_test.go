package trash

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// sameVersionOverwritten sends t3's copy of a to the trash and makes its entry overwritten, as a refresh sends a copy a
// pass made stale: here it holds the version the file at its path has, as atoll trash restore --to makes it again
// (specs.md §17.4). The rest of flaw 105's trace, an edit, its refresh, a deletion and the restore --to, is the model's
// (conformance/models/README.md, FlawTrashRotRoom).
func (b *bench) sameVersionOverwritten() {
	b.t.Helper()
	b.prunedSurplus()
	b.exec("UPDATE trash SET reason = 'overwritten'")
}

// Flaw 105 of conformance/models/README.md (Trash.tla, NoKeptLost: FlawTrashRotRoom), fixed with the maintainer's
// remedy same-version-looked (2026-12-17): an entry of any reason whose version the file at its path has again goes,
// for room, at its time or with --older-than, only once a look finds a verified copy of it on another disk, as a
// surplus entry does (specs.md §17; invariant 1). Its file's copies found corrupt since, the entry is that version's
// last verified data: it went for room with no look.
func TestAnEntryWhoseFileHasItsVersionAgainWaitsForAVerifiedCopy(t *testing.T) {
	t.Run("the copies corrupt", func(t *testing.T) {
		b := newBench(t)
		b.sameVersionOverwritten()
		b.exec("UPDATE copies SET state = 'corrupt'")
		b.exec("UPDATE files SET state = 'corrupt'")
		b.elapsed += int64(month)
		if b.due() {
			t.Error("an entry that waits is due")
		}
		if got := b.purgedWhy(); len(got) != 0 {
			t.Errorf("past its time: %v", got)
		}
		if got := b.purgedOlder(0); len(got) != 0 {
			t.Errorf("with an age: %v", got)
		}
		b.overFull()
		if got := b.purgedWhy(); len(got) != 0 || b.count("SELECT count(*) FROM trash") != 1 {
			t.Fatalf("for room: %v, %d in the trash", got, b.count("SELECT count(*) FROM trash"))
		}
		// A healthy copy again, verified, as a repair or a scrub leaves it: the entry goes, after a look.
		b.exec("UPDATE copies SET state = 'ok'")
		b.exec("UPDATE files SET state = 'ok'")
		looked := b.looksAt("a", "t1", "t2")
		if got := b.purgedWhy(); !slices.Equal(got, []string{"expired purged"}) || *looked == 0 {
			t.Errorf("with a verified copy: %v, %d looks", got, *looked)
		}
	})
	t.Run("the copies gone directly", func(t *testing.T) {
		b := newBench(t)
		b.sameVersionOverwritten()
		for _, id := range []string{"t1", "t2"} {
			if err := os.Remove(filepath.Join(b.dirs[id], "media", "a")); err != nil {
				t.Fatal(err)
			}
		}
		b.overFull()
		// The catalog still says t1's and t2's copies hold a: the look finds them gone, and the entry stays.
		if got := b.purgedWhy(); !slices.Equal(got, []string{"max-size changed"}) || b.count("SELECT count(*) FROM trash") != 1 {
			t.Fatalf("%v, %d in the trash", got, b.count("SELECT count(*) FROM trash"))
		}
	})
	t.Run("another version at its path", func(t *testing.T) {
		b := newBench(t)
		b.sameVersionOverwritten()
		b.exec("UPDATE copies SET state = 'corrupt'")
		b.exec("UPDATE files SET state = 'corrupt', blake3 = zeroblob(32)")
		b.overFull()
		// A version before, which the file at its path no longer has: it goes for room as before, with no look.
		looked := b.looksAt("a", "t1", "t2")
		if got := b.purgedWhy(); !slices.Equal(got, []string{"max-size purged"}) || *looked != 0 {
			t.Errorf("%v, %d looks", got, *looked)
		}
	})
}

// Flaw 105's second form (Trash.tla, NoKeptLost: FlawTrashRotConflict), fixed with the maintainer's remedy
// conflict-waits (2026-12-17): atoll trash restore --to copies an entry of a version before onto a disk where its file
// has another version, which makes the file a conflict (specs.md §17.4, §15.10); that copy, unverified, rots, which a
// scrub finds, and the entry is its version's last sound bytes. The catalog's hash of the file is the other version, and
// the purge for room took the entry with no look. An entry whose file at its path is a conflict waits, whatever its
// reason and hash, for every purge, while the conflict stands (specs.md §17). Here the catalog as the trace leaves it:
// t1's copy corrupt holds the entry's version, the file's hash another.
func TestAnEntryOfAFileInConflictWaits(t *testing.T) {
	conflicted := func(t *testing.T) *bench {
		b := newBench(t)
		b.sameVersionOverwritten()
		b.exec("UPDATE copies SET state = 'corrupt' WHERE disk_id = 't1'")
		b.exec("UPDATE files SET state = 'conflict', blake3 = zeroblob(32)")
		return b
	}
	t.Run("for room, past its time and with an age", func(t *testing.T) {
		b := conflicted(t)
		b.overFull()
		if got := b.purgedWhy(); len(got) != 0 || b.count("SELECT count(*) FROM trash") != 1 {
			t.Fatalf("for room: %v, %d in the trash", got, b.count("SELECT count(*) FROM trash"))
		}
		b.elapsed += int64(month)
		if b.due() {
			t.Error("an entry that waits is due")
		}
		if got := b.purgedWhy(); len(got) != 0 {
			t.Errorf("past its time: %v", got)
		}
		if got := b.purgedOlder(0); len(got) != 0 {
			t.Errorf("with an age: %v", got)
		}
	})
	t.Run("an entry with no hash", func(t *testing.T) {
		b := conflicted(t)
		b.exec("UPDATE trash SET blake3 = NULL")
		b.elapsed += int64(month)
		if got := b.purgedWhy(); len(got) != 0 {
			t.Errorf("past its time: %v", got)
		}
	})
	t.Run("the conflict resolved", func(t *testing.T) {
		b := conflicted(t)
		// The conflict over, the other version the file's: the entry holds a version before, which goes for room as
		// before, with no look.
		b.exec("UPDATE copies SET state = 'ok'")
		b.exec("UPDATE files SET state = 'ok'")
		b.overFull()
		looked := b.looksAt("a", "t1", "t2")
		if got := b.purgedWhy(); !slices.Equal(got, []string{"max-size purged"}) || *looked != 0 {
			t.Errorf("%v, %d looks", got, *looked)
		}
	})
	t.Run("every copy of the file gone", func(t *testing.T) {
		b := conflicted(t)
		b.exec("UPDATE copies SET gone_ns = 1")
		b.elapsed += int64(month)
		if got := b.purgedWhy(); !slices.Equal(got, []string{"expired purged"}) {
			t.Errorf("past its time: %v", got)
		}
	})
}

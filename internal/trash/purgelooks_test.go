package trash

import (
	"slices"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/watch"
)

// looksAt counts the looks at a name of the root on those disks, from now on.
func (b *bench) looksAt(name string, ids ...string) *int {
	n := new(int)
	for _, id := range ids {
		b.fail[b.dirs[id]] = func(call, at string) error {
			if call == "stat" && at == name {
				*n++
			}
			return nil
		}
	}
	return n
}

// purgedOlder purges as atoll trash purge --older-than does, and gives each entry's why and outcome.
func (b *bench) purgedOlder(age time.Duration) []string {
	b.t.Helper()
	s := b.opened()
	defer s.Close()
	var out []string
	if _, err := s.Purge(b.t.Context(), &age, func(i *EntryItem) error {
		out = append(out, i.Why+" "+i.Outcome)
		return nil
	}); err != nil {
		b.t.Fatal(err)
	}
	return out
}

// due says whether the daemon would purge now, as it asks after each pass.
func (b *bench) due() bool {
	b.t.Helper()
	due, err := PurgeDue(b.t.Context(), b.db, b.config, b.Now())
	if err != nil {
		b.t.Fatal(err)
	}
	return due
}

const month = 31 * 24 * time.Hour

// A purge by age, and one by --older-than, look first as one for room does (specs.md §17; invariant 1; the maintainer,
// 2026-12-09): a surplus entry whose file the catalog still has goes only once a look finds a verified copy of it on
// another disk, as its row says. One the look finds otherwise stays, changed. It went with no look, on the catalog's
// word, which may be a pass old.
func TestAPurgeByAgeLooksFirst(t *testing.T) {
	b := newBench(t)
	b.goneAtJournal()
	b.prunedSurplus()
	b.elapsed += int64(month)
	looked := b.looksAt("a", "t1", "t2")
	// The catalog still says t1's and t2's copies hold a: the look finds them gone, and the entry stays.
	if got := b.purgedWhy(); !slices.Equal(got, []string{"expired changed"}) || *looked == 0 || b.count("SELECT count(*) FROM trash") != 1 {
		t.Fatalf("%v, %d looks, %d in the trash", got, *looked, b.count("SELECT count(*) FROM trash"))
	}
	if got := b.purgedOlder(0); !slices.Equal(got, []string{"older-than changed"}) || b.count("SELECT count(*) FROM trash") != 1 {
		t.Fatalf("with an age: %v, %d in the trash", got, b.count("SELECT count(*) FROM trash"))
	}
	// A scan since knows them gone: the entry is the deleted file's last data, which goes at its time, by its own date,
	// with no look.
	if _, err := watch.Scan(t.Context(), b.db, b.config, b, watch.Options{}); err != nil {
		t.Fatal(err)
	}
	looked = b.looksAt("a", "t1", "t2")
	if got := b.purgedWhy(); !slices.Equal(got, []string{"expired purged"}) || *looked != 0 {
		t.Errorf("once known gone: %v, %d looks", got, *looked)
	}
}

// An entry surplus, rebalance or renamed whose file the catalog still has waits, past its time and with an age too,
// while no other disk that can be read holds a verified copy of that file at its path, the file neither in conflict
// nor corrupt, as prune asks of the copies that stay (specs.md §17, §17.3): it may be the file's last verified data.
// No purge reaches it, nothing is looked at, and the daemon has nothing to purge. Once such a copy is there, it goes.
func TestAnEntryOfAFileStillThereWaitsForAVerifiedCopy(t *testing.T) {
	for _, tc := range []struct {
		name  string
		dress []string
	}{
		{"no other copy verified", []string{"UPDATE copies SET verified_ns = NULL"}},
		{"the other copies corrupt", []string{"UPDATE copies SET state = 'corrupt'", "UPDATE files SET state = 'corrupt'"}},
		{"a file corrupt, a copy of it still verified", []string{"UPDATE copies SET state = 'corrupt' WHERE disk_id = 't1'", "UPDATE files SET state = 'corrupt'"}},
		{"a file in conflict", []string{"UPDATE files SET state = 'conflict'"}},
		{"the other copies stale", []string{"UPDATE copies SET state = 'stale'"}},
		{"the other copies not at the file's path yet", []string{"UPDATE copies SET old_lpath = CAST('old' AS BLOB)"}},
		{"one found gone, the other never verified", []string{"UPDATE copies SET gone_ns = 1 WHERE disk_id = 't1'", "UPDATE copies SET verified_ns = NULL WHERE disk_id = 't2'"}},
		{"the only verified copy on the entry's own disk", []string{
			"UPDATE copies SET verified_ns = NULL",
			"INSERT INTO copies(file_id, disk_id, created_by, first_seen_ns, verified_ns, state) SELECT id, 't3', 'atoll', 1, 1, 'ok' FROM files",
		}},
	} {
		for _, reason := range []string{"surplus", "rebalance", "renamed"} {
			t.Run(tc.name+", "+reason, func(t *testing.T) {
				b := newBench(t)
				b.prunedSurplus()
				b.exec("UPDATE trash SET reason = ?", reason)
				for _, q := range tc.dress {
					b.exec(q)
				}
				b.elapsed += int64(month)
				looked := b.looksAt("a", "t1", "t2", "t3")
				if got := b.purgedWhy(); len(got) != 0 {
					t.Errorf("by its age: %v", got)
				}
				if got := b.purgedOlder(0); len(got) != 0 {
					t.Errorf("with an age: %v", got)
				}
				if items, _, left := b.until(b.Now() + int64(time.Hour)); len(items) != 0 || left {
					t.Errorf("by slices: %+v, left %v", items, left)
				}
				if *looked != 0 || b.due() || b.count("SELECT count(*) FROM trash") != 1 {
					t.Errorf("%d looks, due %v, %d in the trash", *looked, b.due(), b.count("SELECT count(*) FROM trash"))
				}
			})
		}
	}
}

// The entry goes once a verified copy is back on another disk, the look finding it as its row says (specs.md §17).
func TestAnEntryThatWaitedGoesOnceACopyIsVerified(t *testing.T) {
	b := newBench(t)
	b.prunedSurplus()
	b.exec("UPDATE copies SET verified_ns = NULL")
	b.elapsed += int64(month)
	if got := b.purgedWhy(); len(got) != 0 || b.due() {
		t.Fatalf("%v, due %v", got, b.due())
	}
	b.exec("UPDATE copies SET verified_ns = 1 WHERE disk_id = 't2'")
	looked := b.looksAt("a", "t2")
	if !b.due() {
		t.Error("the daemon has nothing to purge")
	}
	if got := b.purgedWhy(); !slices.Equal(got, []string{"expired purged"}) || *looked == 0 {
		t.Errorf("%v, %d looks", got, *looked)
	}
}

// An entry whose file the user deleted or replaced since is that version's last data: it goes at its time, counted
// from its own date, as a deleted entry does, with no look, and never for room before it (specs.md §17; the
// maintainer, 2026-12-10; flaw 28 of conformance/models/README.md). So does one with no hash, which nothing can be
// compared with.
func TestAnEntryWhoseFileIsGoneGoesAtItsTime(t *testing.T) {
	for _, tc := range []struct {
		name  string
		dress []string
	}{
		{"replaced since", []string{"UPDATE files SET blake3 = zeroblob(32)"}},
		{"deleted since, its rows gone", []string{"DELETE FROM copies", "DELETE FROM file_chunks", "DELETE FROM files"}},
		{"deleted since, its copies found gone", []string{"UPDATE copies SET gone_ns = 1"}},
		{"its copies still to make", []string{"UPDATE copies SET state = 'pending'"}},
		{"an entry with no hash", []string{"UPDATE trash SET blake3 = NULL"}},
	} {
		for _, reason := range []string{"surplus", "rebalance", "renamed"} {
			t.Run(tc.name+", "+reason, func(t *testing.T) {
				b := newBench(t)
				b.prunedSurplus()
				b.exec("UPDATE trash SET reason = ?", reason)
				for _, q := range tc.dress {
					b.exec(q)
				}
				b.overFull()
				looked := b.looksAt("a", "t1", "t2")
				if got := b.purgedWhy(); len(got) != 0 || b.due() {
					t.Fatalf("before its time: %v, due %v", got, b.due())
				}
				b.elapsed += int64(month)
				if !b.due() {
					t.Error("the daemon has nothing to purge at its time")
				}
				if got := b.purgedWhy(); !slices.Equal(got, []string{"expired purged"}) || *looked != 0 {
					t.Errorf("at its time: %v, %d looks", got, *looked)
				}
			})
		}
	}
}

// A renamed entry holds its file's old name: the file is found by its hash, at its new name, where the look finds
// the copy that vouches for it (specs.md §15.3, §17). So is the file of a surplus entry renamed since.
func TestAnEntryIsVouchedForAtItsFilesNewName(t *testing.T) {
	for _, reason := range []string{"renamed", "surplus"} {
		t.Run(reason, func(t *testing.T) {
			b := newBench(t)
			b.prunedSurplus()
			// The entry names another path than its file's, as the copy a rename left at the old name does.
			b.exec("UPDATE trash SET reason = ?, lpath = CAST('old' AS BLOB)", reason)
			b.elapsed += int64(month)
			old, looked := b.looksAt("old", "t1", "t2"), new(int)
			for _, id := range []string{"t1", "t2"} {
				was := b.fail[b.dirs[id]]
				b.fail[b.dirs[id]] = func(call, at string) error {
					if call == "stat" && at == "a" {
						*looked++
					}
					return was(call, at)
				}
			}
			if !b.due() {
				t.Error("the daemon has nothing to purge")
			}
			if got := b.purgedWhy(); !slices.Equal(got, []string{"expired purged"}) || *looked == 0 || *old != 0 {
				t.Errorf("%v, %d looks at the new name, %d at the old", got, *looked, *old)
			}
		})
	}
}

// A purge for room asks as much: a copy never verified, or of a file in conflict, vouches for no entry (specs.md §17;
// the maintainer, 2026-12-09). The entry counts in its disk's trash, which stays full.
func TestAnEntryForRoomAsksForAVerifiedCopy(t *testing.T) {
	for _, dress := range []string{"UPDATE copies SET verified_ns = NULL", "UPDATE files SET state = 'conflict'"} {
		b := newBench(t)
		b.prunedSurplus()
		b.exec(dress)
		b.overFull()
		looked := b.looksAt("a", "t1", "t2")
		s := b.opened()
		var got []string
		summary, err := s.Purge(t.Context(), nil, func(i *EntryItem) error {
			got = append(got, i.Why+" "+i.Outcome)
			return nil
		})
		if err != nil || len(got) != 0 || *looked != 0 || !slices.Equal(summary.Full, []string{"t3"}) {
			t.Errorf("%s: %v, %v, %d looks, full %v", dress, got, err, *looked, summary.Full)
		}
		s.Close()
		b.exec("UPDATE copies SET verified_ns = 1")
		b.exec("UPDATE files SET state = 'ok'")
		if got := b.purgedWhy(); !slices.Equal(got, []string{"max-size purged"}) {
			t.Errorf("%s: once verified: %v", dress, got)
		}
	}
}

// A disk the catalog holds away vouches for nothing: the entry waits, nothing is looked at, and the daemon has nothing
// to purge. One the run finds away only when it looks leaves the entry, changed (specs.md §17; invariant 4).
func TestAnEntryWaitsWhileTheOtherDisksAreAway(t *testing.T) {
	b := newBench(t)
	b.prunedSurplus()
	b.elapsed += int64(month)
	for _, id := range []string{"t1", "t2"} {
		b.unread[b.dirs[id]] = true
	}
	if got := b.purgedWhy(); !slices.Equal(got, []string{"expired changed"}) || b.count("SELECT count(*) FROM trash") != 1 {
		t.Fatalf("%v, %d in the trash", got, b.count("SELECT count(*) FROM trash"))
	}
	if b.diskState("t1") != "missing" || b.diskState("t2") != "missing" {
		t.Fatalf("t1 %s, t2 %s", b.diskState("t1"), b.diskState("t2"))
	}
	looked := b.looksAt("a", "t1", "t2")
	if got := b.purgedWhy(); len(got) != 0 || *looked != 0 || b.due() || b.count("SELECT count(*) FROM trash") != 1 {
		t.Fatalf("%v, %d looks, due %v, %d in the trash", got, *looked, b.due(), b.count("SELECT count(*) FROM trash"))
	}
	if items, _, left := b.until(b.Now() + int64(time.Hour)); len(items) != 0 || left {
		t.Errorf("by slices: %+v, left %v", items, left)
	}
	if full, err := FullOncePurged(t.Context(), b.db, b.config, b.Now()); err != nil || len(full) != 0 {
		t.Errorf("full %v, %v", full, err)
	}
	b.overFull()
	if full, err := FullOncePurged(t.Context(), b.db, b.config, b.Now()); err != nil || !full["t3"] {
		t.Errorf("past its share: full %v, %v", full, err)
	}
	b.exec("UPDATE disks SET state = 'online' WHERE id = 't2'")
	b.unread[b.dirs["t2"]] = false
	if !b.due() {
		t.Error("once a disk is back, the daemon has nothing to purge")
	}
	if got := b.purgedWhy(); !slices.Equal(got, []string{"expired purged"}) {
		t.Errorf("once back: %v", got)
	}
}

// A copy on a draining disk vouches for nothing: it leaves, as prune counts it among none that stay (specs.md §17.3,
// §18).
func TestACopyOnADrainingDiskVouchesForNothing(t *testing.T) {
	b := newBench(t)
	b.prunedSurplus()
	b.elapsed += int64(month)
	for i := range b.config.Disks {
		if b.config.Disks[i].ID != "t3" {
			b.config.Disks[i].State = config.DiskDraining
		}
	}
	looked := b.looksAt("a", "t1", "t2")
	if got := b.purgedWhy(); len(got) != 0 || *looked != 0 || b.due() {
		t.Fatalf("%v, %d looks, due %v", got, *looked, b.due())
	}
	// No longer draining, as the next check of its mount records.
	b.config.Disks[0].State = ""
	if got := b.purgedWhy(); !slices.Equal(got, []string{"expired purged"}) {
		t.Errorf("%v", got)
	}
}

// What the daemon asks before it checks a disk reads each disk's own state from the configuration: t1 and t3 draining,
// t2 not, the verified copy on t2 vouches for t3's entry, as t1's, not verified, would not (specs.md §15.13, §17.3,
// §18). A disk given another's state took t1 for present and t2 for draining, and the entry waited.
func TestWhatIsDueReadsEachDisksOwnState(t *testing.T) {
	b := newBench(t)
	b.prunedSurplus()
	b.elapsed += int64(month)
	b.exec("UPDATE copies SET verified_ns = NULL WHERE disk_id = 't1'")
	for i := range b.config.Disks {
		if b.config.Disks[i].ID != "t2" {
			b.config.Disks[i].State = config.DiskDraining
		}
	}
	if !b.due() {
		t.Error("t2's verified copy vouches for the entry, which is due")
	}
	b.exec("UPDATE copies SET verified_ns = NULL WHERE disk_id = 't2'")
	if b.due() {
		t.Error("with no verified copy on a disk not draining, the entry waits")
	}
}

// A purge by slices goes past what waits to what goes, and leaves nothing for a next slice (specs.md §15.13, §17).
func TestAPurgeSliceGoesPastWhatWaits(t *testing.T) {
	b := trashed(t, "b")
	b.exec("UPDATE trash SET expires_ns = 1")
	b.exec("UPDATE copies SET verified_ns = NULL WHERE file_id = (SELECT id FROM files WHERE CAST(lpath AS TEXT) = 'a')")
	if !b.due() {
		t.Fatal("the daemon has nothing to purge")
	}
	items, _, left := b.until(b.Now() + int64(time.Hour))
	if len(items) != 1 || items[0].Path != "b" || items[0].Outcome != OutcomePurged || left {
		t.Errorf("%+v, left %v", items, left)
	}
	if b.due() || b.text("SELECT CAST(lpath AS TEXT) FROM trash") != "a" {
		t.Errorf("due %v, %d in the trash", b.due(), b.count("SELECT count(*) FROM trash"))
	}
}

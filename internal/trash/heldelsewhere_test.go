package trash

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/watch"
)

// entryOfA gives the trash's entry of a, which prune sent there from t3.
func (b *bench) entryOfA() *catalog.TrashEntry {
	b.t.Helper()
	list, err := catalog.TrashEntries(b.t.Context(), b.db)
	if err != nil || len(list) != 1 || list[0].Path != "a" {
		b.t.Fatalf("%+v, %v", list, err)
	}
	return &list[0]
}

// The look before a surplus entry goes finds its version on another disk only in a verified copy the catalog calls ok,
// as its row says, of a file whose hash is the entry's, at the entry's path or, when no such file is there, wherever
// the catalog has one: never in a stale copy or one never verified, nor in a file of another version or one the
// catalog lost, nor for an entry with no hash; and each file is read again right before the look (specs.md §17;
// conformance/models/README.md, flaw 28).
func TestTheLookForAnEntrysVersionElsewhere(t *testing.T) {
	nothing := func(*bench, *catalog.TrashEntry) {}
	for _, tc := range []struct {
		name         string
		dress, since func(b *bench, e *catalog.TrashEntry)
		files        int
		vouched      bool
		want         bool
	}{
		{"copies as their rows say", nothing, nothing, 1, true, true},
		{"a stale copy before one that holds", func(b *bench, _ *catalog.TrashEntry) {
			b.exec("UPDATE copies SET state = 'stale' WHERE disk_id = 't1'")
		}, nothing, 1, true, true},
		{"a copy never verified before one that holds", func(b *bench, _ *catalog.TrashEntry) {
			b.exec("UPDATE copies SET verified_ns = NULL WHERE disk_id = 't1'")
		}, nothing, 1, true, true},
		{"every other copy stale", func(b *bench, _ *catalog.TrashEntry) {
			b.exec("UPDATE copies SET state = 'stale' WHERE disk_id IN ('t1', 't2')")
		}, nothing, 1, false, false},
		{"the file of another version", func(b *bench, _ *catalog.TrashEntry) {
			b.exec("UPDATE files SET blake3 = zeroblob(32)")
		}, nothing, 0, false, false},
		{"an entry of another path, its file found by its hash", func(_ *bench, e *catalog.TrashEntry) { e.Path = "z" }, nothing, 1, true, true},
		{"an entry with no hash", func(_ *bench, e *catalog.TrashEntry) { e.Hash = nil }, nothing, 0, false, false},
		{"the file of another version since it was asked", nothing, func(b *bench, _ *catalog.TrashEntry) {
			b.exec("UPDATE files SET blake3 = zeroblob(32)")
		}, 1, true, false},
		{"the file in conflict since it was asked", nothing, func(b *bench, _ *catalog.TrashEntry) {
			b.exec("UPDATE files SET state = 'conflict'")
		}, 1, true, false},
		{"the file gone since it was asked", nothing, func(b *bench, _ *catalog.TrashEntry) {
			b.exec("DELETE FROM copies")
			b.exec("DELETE FROM file_chunks")
			b.exec("DELETE FROM files")
		}, 1, true, false},
		{"no copy verified any more since it was asked", nothing, func(b *bench, _ *catalog.TrashEntry) {
			b.exec("UPDATE copies SET verified_ns = NULL")
		}, 1, true, false},
		{"the copies changed on their disks", nothing, func(b *bench, _ *catalog.TrashEntry) {
			b.write("t1", "a", "other")
			b.write("t2", "a", "other")
		}, 1, true, false},
		{"one copy changed on its disk, the other as its row says", nothing, func(b *bench, _ *catalog.TrashEntry) {
			b.write("t1", "a", "other")
		}, 1, true, true},
	} {
		b := newBench(t)
		b.prunedSurplus()
		e := b.entryOfA()
		tc.dress(b, e)
		s := b.opened()
		asked, err := backings(t.Context(), b.db, s.present, []*catalog.TrashEntry{e})
		if err != nil {
			t.Fatal(err)
		}
		back := asked[e.OpID]
		if back == nil || len(back.files) != tc.files || back.vouched != tc.vouched || back.waits() != (tc.files > 0 && !tc.vouched) {
			t.Errorf("%s: the catalog said %+v", tc.name, back)
			continue
		}
		tc.since(b, e)
		got, err := s.heldElsewhere(t.Context(), e, back)
		if err != nil || got != tc.want {
			t.Errorf("%s: %v, %v", tc.name, got, err)
		}
	}
}

// An entry whose file is no longer at its path is backed by every file that holds its version, each of which a copy
// must vouch for: which of them it was a copy of is not known (specs.md §17). A file all of whose copies went, or are
// still to make, is none.
func TestEveryFileThatHoldsAnEntrysVersionBacksIt(t *testing.T) {
	for _, tc := range []struct {
		name    string
		dress   []string
		files   int
		vouched bool
		want    bool
	}{
		{"two files, each vouched for", nil, 2, true, true},
		{"one of them never verified", []string{"UPDATE copies SET verified_ns = NULL WHERE file_id = (SELECT id FROM files WHERE CAST(lpath AS TEXT) = 'y')"}, 2, false, false},
		{"one of them in conflict", []string{"UPDATE files SET state = 'conflict' WHERE CAST(lpath AS TEXT) = 'y'"}, 2, false, false},
		{"one of them found gone", []string{"UPDATE copies SET gone_ns = 1 WHERE file_id = (SELECT id FROM files WHERE CAST(lpath AS TEXT) = 'y')"}, 1, true, true},
		{"one of them still to make", []string{"UPDATE copies SET state = 'pending' WHERE file_id = (SELECT id FROM files WHERE CAST(lpath AS TEXT) = 'y')"}, 1, true, true},
		{"both found gone", []string{"UPDATE copies SET gone_ns = 1"}, 0, false, false},
	} {
		b := newBench(t)
		b.prunedSurplus()
		// a and y hold the entry's version, and the entry names neither.
		for _, id := range []string{"t1", "t2"} {
			b.write(id, "y", "x")
		}
		if _, err := watch.Scan(t.Context(), b.db, b.config, b, watch.Options{Full: true}); err != nil {
			t.Fatal(err)
		}
		b.exec("UPDATE copies SET verified_ns = 1 WHERE verified_ns IS NULL")
		b.exec("UPDATE trash SET lpath = CAST('old' AS BLOB)")
		if got := b.count("SELECT count(*) FROM files f JOIN trash t ON t.blake3 = f.blake3"); got != 2 {
			t.Fatalf("%d files hold the entry's version", got)
		}
		for _, q := range tc.dress {
			b.exec(q)
		}
		list, err := catalog.TrashEntries(t.Context(), b.db)
		if err != nil || len(list) != 1 || list[0].Path != "old" {
			t.Fatalf("%+v, %v", list, err)
		}
		e := &list[0]
		s := b.opened()
		asked, err := backings(t.Context(), b.db, s.present, []*catalog.TrashEntry{e})
		if err != nil {
			t.Fatal(err)
		}
		back := asked[e.OpID]
		if len(back.files) != tc.files || back.vouched != tc.vouched {
			t.Errorf("%s: the catalog said %+v", tc.name, back)
			continue
		}
		if got, err := s.heldElsewhere(t.Context(), e, back); err != nil || got != tc.want {
			t.Errorf("%s: %v, %v", tc.name, got, err)
		}
	}
}

// A purge that reaches an entry by its age before a surplus one for room still asks the catalog of the surplus one:
// one whose version no copy the catalog calls ok holds waits for its retention, unreached, and the other goes by its
// age (specs.md §17; conformance/models/README.md, flaw 28).
func TestASurplusEntryForRoomAfterOneByItsAgeIsAskedToo(t *testing.T) {
	b := trashed(t, "b")
	b.exec("UPDATE trash SET expires_ns = 1 WHERE CAST(lpath AS TEXT) = 'a'")
	b.exec("UPDATE copies SET state = 'stale' WHERE disk_id IN ('t1', 't2') AND file_id = (SELECT id FROM files WHERE CAST(lpath AS TEXT) = 'b')")
	b.overFull()
	if got := b.purgedWhy(); !slices.Equal(got, []string{"expired purged"}) || b.text("SELECT CAST(lpath AS TEXT) FROM trash") != "b" {
		t.Errorf("%v, %d in the trash", got, b.count("SELECT count(*) FROM trash"))
	}
}

// A purge by slices whose time has come purges nothing, and says some are left (specs.md §15.13, §17).
func TestAPurgeSliceAtItsTimePurgesNothing(t *testing.T) {
	b := trashed(t, "b")
	b.exec("UPDATE trash SET expires_ns = 1")
	items, _, left := b.until(b.Now())
	if len(items) != 0 || !left || b.count("SELECT count(*) FROM trash") != 2 {
		t.Errorf("%+v, left %v", items, left)
	}
}

// An entry whose own file, the one at its path with its hash, counts no more, each of its copies found gone, is that
// file's last data: another file of the same bytes does not stand for it (specs.md §17). With two files of one content,
// as an episode kept under two names, the surplus copy of one, in the trash, went for room once a scan knew that
// file's other copies gone, vouched for by the other file's (conformance/scenarios/trash-purge-max-size-surplus-looked.json).
func TestAnEntrysOwnFileGoneIsNotBackedByAnotherOfItsBytes(t *testing.T) {
	b := newBench(t)
	b.prunedSurplus()
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "y", "x")
	}
	if _, err := watch.Scan(t.Context(), b.db, b.config, b, watch.Options{Full: true}); err != nil {
		t.Fatal(err)
	}
	b.exec("UPDATE copies SET verified_ns = 1 WHERE verified_ns IS NULL")
	if got := b.count("SELECT count(*) FROM files f JOIN trash t ON t.blake3 = f.blake3"); got != 2 {
		t.Fatalf("%d files hold the entry's version", got)
	}
	b.exec("UPDATE copies SET gone_ns = 1 WHERE file_id = (SELECT id FROM files WHERE CAST(lpath AS TEXT) = 'a')")
	e := b.entryOfA()
	s := b.opened()
	asked, err := backings(t.Context(), b.db, s.present, []*catalog.TrashEntry{e})
	s.Close()
	if err != nil {
		t.Fatal(err)
	}
	if back := asked[e.OpID]; len(back.files) != 0 || back.vouched {
		t.Errorf("the catalog said %+v, want no file: its own is gone", back)
	}
	b.overFull()
	if got := b.purgedWhy(); len(got) != 0 || b.count("SELECT count(*) FROM trash") != 1 {
		t.Errorf("%v, want the entry kept: the deleted file's last data never goes for room", got)
	}
}

package trash

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
)

// whyOf gives each entry a purge reached, as its why and its outcome.
func whyOf(items []EntryItem) []string {
	out := make([]string, 0, len(items))
	for i := range items {
		out = append(out, items[i].Why+" "+items[i].Outcome)
	}
	return out
}

// A purge for room looks first, as one by age does, a whole purge's and the daemon's by slices (specs.md §15.13, §17;
// flaw 28's remedy, surplus-looked): the catalog still says t1's and t2's copies hold the surplus entry's file, the
// look finds them gone, and the entry stays, changed. What the catalog said backs each entry that goes for room is
// kept for that look; without it, the entry went on the catalog's word.
func TestAPurgeForRoomLooksFirst(t *testing.T) {
	for _, by := range []string{"a purge", "a slice"} {
		t.Run(by, func(t *testing.T) {
			b := newBench(t)
			b.goneAtJournal()
			b.prunedSurplus()
			b.overFull()
			looked := b.looksAt("a", "t1", "t2")
			var got []string
			if by == "a purge" {
				got = b.purgedWhy()
			} else {
				items, _, _ := b.until(b.Now() + int64(time.Hour))
				got = whyOf(items)
			}
			if !slices.Equal(got, []string{"max-size changed"}) || *looked == 0 || b.count("SELECT count(*) FROM trash") != 1 {
				t.Fatalf("%v, %d looks, %d in the trash", got, *looked, b.count("SELECT count(*) FROM trash"))
			}
		})
	}
}

// A purge looks at one copy that vouches for an entry, the first it finds as its row says, and at no other: each look
// may wake a disk (specs.md §17).
func TestAPurgeLooksAtOneCopyThatVouches(t *testing.T) {
	b := newBench(t)
	b.prunedSurplus()
	b.elapsed += int64(month)
	looked := b.looksAt("a", "t1", "t2")
	if got := b.purgedWhy(); !slices.Equal(got, []string{"expired purged"}) || *looked != 1 {
		t.Errorf("%v, %d looks, want one", got, *looked)
	}
}

// What backs an entry is asked for each entry a purge goes for, whatever comes before it in the order it goes: an entry
// of a deletion, which looks at nothing, before a surplus one, which waits for a verified copy of its file (specs.md
// §17). Asked of none past the deletion, the surplus entry went with no look.
func TestAPurgeAsksPastAnEntryThatLooksAtNothing(t *testing.T) {
	// A purge goes for its entries in the order of their operations: the deletion's first.
	b := trashed(t, "b")
	b.exec("UPDATE trash SET reason = 'deleted' WHERE op_id = (SELECT min(op_id) FROM trash)")
	b.exec("UPDATE copies SET verified_ns = NULL WHERE file_id = (SELECT f.id FROM files f, trash e WHERE f.lpath = e.lpath AND e.op_id = (SELECT max(op_id) FROM trash))")
	want := b.text("SELECT max(op_id) FROM trash")
	if got := b.purgedOlder(0); !slices.Equal(got, []string{"older-than purged"}) {
		t.Errorf("%v, want the deletion's entry alone", got)
	}
	if got := b.text("SELECT op_id FROM trash"); got != want {
		t.Errorf("the trash holds the entry of operation %s, want that of %s, which waits", got, want)
	}
}

// What backs each entry is answered for every entry asked, one with no hash among them, which nothing backs
// (specs.md §17).
func TestEachEntryAskedHasWhatBacksIt(t *testing.T) {
	b := newBench(t)
	entries := []*catalog.TrashEntry{{OpID: 1, Path: "a", Disk: "t3"}, {OpID: 2, Path: "a", Disk: "t3"}}
	got, err := backings(t.Context(), b.db, func(string) bool { return true }, entries)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if bk := got[e.OpID]; bk == nil || len(bk.files) != 0 || bk.vouched {
			t.Errorf("entry %d: %+v, want an answer that nothing backs it", e.OpID, bk)
		}
	}
}

// A purge tells how many entries wait for a verified copy of their file, and says nothing of it when none does
// (specs.md §17).
func TestAPurgeTellsWhatWaits(t *testing.T) {
	const waits = "entries stay in the trash: the catalog has no verified copy"
	b := newBench(t)
	b.prunedSurplus()
	b.elapsed += int64(month)
	b.exec("UPDATE copies SET verified_ns = NULL")
	out := logged(t)
	if got := b.purgedWhy(); len(got) != 0 {
		t.Fatalf("%v, want the entry to wait", got)
	}
	if !strings.Contains(out.String(), waits) || !strings.Contains(out.String(), "entries=1") {
		t.Errorf("the log: %q", out.String())
	}
	out.Reset()
	b.exec("UPDATE copies SET verified_ns = 1")
	if got := b.purgedWhy(); !slices.Equal(got, []string{"expired purged"}) {
		t.Fatalf("%v", got)
	}
	if strings.Contains(out.String(), waits) {
		t.Errorf("nothing waits, and the log says: %q", out.String())
	}
}

// The daemon's purge by slices tells once of all the entries of a page that wait, and goes past them to what goes, with
// no page read again from the first that waits (specs.md §15.13, §17).
func TestAPurgeSliceTellsOnceWhatWaits(t *testing.T) {
	const waits = "entries stay in the trash: the catalog has no verified copy"
	b := trashed(t, "b")
	b.exec("UPDATE trash SET expires_ns = 1")
	b.exec("UPDATE copies SET verified_ns = NULL")
	out := logged(t)
	if items, _, left := b.until(b.Now() + int64(time.Hour)); len(items) != 0 || left {
		t.Fatalf("%v, left %v, want both entries to wait", whyOf(items), left)
	}
	if got := strings.Count(out.String(), waits); got != 1 || !strings.Contains(out.String(), "entries=2") {
		t.Errorf("told %d times: %q", got, out.String())
	}
}

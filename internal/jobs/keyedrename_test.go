package jobs

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// Whether a folder's job finds on t2 another folder than the one the last folder's rename of the view between its
// names keyed there (keyedElsewhere; flaw 48, the maintainer's remedy of 2026-12-06, "keyed-rename"): not without such
// a rename, nor when it keyed none there, nor on the folder it keyed, nor on one Atoll made there itself, by its inode;
// on any other, a user's. On t2 with no key, of a rename that keyed t1, a folder born after the rename was journaled is
// a user's, unless Atoll made it (flaw 47, the maintainer's remedy of 2026-12-06, "born-after"); not one born at that
// very time or before, nor one with no creation time to read, nor any when the rename keyed no holder at all.
func TestWhetherAFolderJobFindsAnotherFolderThanTheViewKeyed(t *testing.T) {
	const before, after = 1, -1 // the journal's time, after the folder's birth or before it
	for _, tc := range []struct {
		name      string
		key       func(ino string) string // t2's key, "" for none; nil for no rename journaled
		t1        bool                    // t1 keyed
		since     int64                   // the journal's time, after t2's folder's birth
		birthless bool
		setup     string // an update of t2's entry at Shows/D
		want      bool
	}{
		{"no rename of the view", nil, false, before, false, "", false},
		{"no key on t2", func(string) string { return "" }, false, before, false, "", false},
		{"the folder keyed", func(ino string) string { return ino }, true, before, false, "", false},
		{"a user's folder", func(string) string { return "1" }, true, before, false, "", true},
		{"a folder Atoll made there, that one", func(string) string { return "1" }, true, before, false, "created_by = 'atoll'", false},
		{"a folder Atoll made there, another one", func(string) string { return "1" }, true, before, false, "created_by = 'atoll', file_key = '2'", true},
		{"no key on t2, t1 keyed, born before the journal", func(string) string { return "" }, true, before, false, "", false},
		{"no key on t2, t1 keyed, born at the journal's time", func(string) string { return "" }, true, 0, false, "", false},
		{"no key on t2, t1 keyed, born after the journal", func(string) string { return "" }, true, after, false, "", true},
		{"no key on t2, t1 keyed, born after, no creation time to read", func(string) string { return "" }, true, after, true, "", false},
		{"no key on t2, t1 keyed, born after, a folder Atoll made there", func(string) string { return "" }, true, after, false, "created_by = 'atoll'", false},
		{"no key on any holder, born after the journal", func(string) string { return "" }, false, after, false, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, p := keyedPool(t)
			st := b.statOf("t2", "Shows/D")
			if tc.birthless {
				st.HasBirth = false
			}
			ino := strconv.FormatUint(st.Ino, 10)
			if tc.setup != "" {
				b.exec("UPDATE entries SET " + tc.setup + " WHERE disk_id = 't2' AND lpath = CAST('Shows/D' AS BLOB)")
			}
			if tc.key != nil {
				t1 := strconv.FormatUint(b.inode("t1", "Shows/D"), 10)
				v := catalog.ViewOp{Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
					FileKey: t1, Holders: []string{"t1", "t2"}, AtNS: b.birthOf("t2", "Shows/D") + tc.since}
				if err := catalog.BeginViewOp(t.Context(), b.db, &v); err != nil {
					t.Fatal(err)
				}
				keys := map[string]string{"t2": tc.key(ino)}
				if tc.t1 {
					keys["t1"] = t1
				}
				for _, disk := range []string{"t1", "t2"} {
					if keys[disk] == "" {
						continue
					}
					if err := catalog.KeyViewHolder(t.Context(), b.db, v.ID, disk, keys[disk]); err != nil {
						t.Fatal(err)
					}
				}
				if err := catalog.FinishViewOp(t.Context(), b.db, &v, catalog.OpDone, false, b.now); err != nil {
					t.Fatal(err)
				}
			}
			got, err := p.keyedElsewhere(t.Context(), "t2", &catalog.FolderJob{From: "Shows/D", To: "Shows/E"}, &st)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("another folder than the one keyed: %v, want %v", got, tc.want)
			}
		})
	}
}

// Flaw 48 of conformance/models/README.md, fixed with the maintainer's remedy of 2026-12-06, "keyed-rename", in the
// form the code gives: Shows/D holds a file on t1 and t2; the view renames it to Shows/E on both, each keyed, then t2
// is lost, and the passes decide t1's move, the view's, and queue t2's folder's job, Shows/D to Shows/E. Meanwhile a
// user takes t2's folder, now at Shows/E, out of the pool directly, and makes another, empty, at Shows/D. That new
// folder is a user's, and stays at Shows/D once t2 is back: the job takes only the folder the view keyed for t2, which
// t2 no longer holds there. Before, the job, finding at Shows/D the folder t2's walk recorded there, took it to
// Shows/E. Nothing was lost.
func TestAFolderMadeAgainAtTheOldNameWhileItsJobWaitedStays(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.scan(true)
	b.now += 60_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") || !b.exists("t2", "media/Shows/E/e1.mkv") {
		t.Fatal("the rename is not made on both disks")
	}
	b.gone[b.dirs["t2"]] = true
	b.passes(2)
	// Out of the pool, not removed: its inode stays taken, so the folder made after it gets another one, as it may not
	// on a filesystem that hands a freed inode out again at once.
	if err := os.Rename(filepath.Join(b.dirs["t2"], "media", "Shows/E"), filepath.Join(b.dirs["t2"], "away")); err != nil {
		t.Fatal(err)
	}
	b.mkdir("t2", "Shows/D")
	made := b.inodeOf("t2", "Shows/D")
	delete(b.gone, b.dirs["t2"])
	b.passes(6)
	if b.exists("t2", "media/Shows/E") {
		t.Error("t2's folder made again at Shows/D went to Shows/E")
	}
	if got := b.inodeOf("t2", "Shows/D"); got != made {
		t.Errorf("t2 holds at Shows/D the inode %d, not the folder the user made, %d", got, made)
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") {
		t.Error("t1 no longer holds Shows/E/e1.mkv")
	}
	if got, want := b.filesOf(), "Shows/E/e1.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// Flaw 48's form that TLC gave first: Shows/D holds a file on t1, and on t2 nothing; the view renames it to Shows/E on
// both, each keyed; a pass finds both moves, not yet due. A user takes t2's folder, now at Shows/E, out of the pool
// directly; during the next pass, once the pass first looked at the old name on t2, the user makes a folder at Shows/D
// there. That folder is a user's, and stays at Shows/D: the journal's key tells it from the one t2 missed. The code
// kept it so before the remedy too; the test of the build tag flaws that stood for it showed the flaw only because the
// filesystem gave the new folder the inode of the one removed, which no inode can tell (DONE.md, 2026-12-06).
func TestAFolderMadeAgainAtTheOldNameOnceThePassLookedThereStays(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.mkdir("t2", "Shows/D")
	b.scan(true)
	b.now += 60_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") || !b.exists("t2", "media/Shows/E") || b.exists("t2", "media/Shows/D") {
		t.Fatal("the rename is not made on both disks")
	}
	b.pass()
	if err := os.Rename(filepath.Join(b.dirs["t2"], "media", "Shows/E"), filepath.Join(b.dirs["t2"], "away")); err != nil {
		t.Fatal(err)
	}
	// Made right before the pass's second look there, its first finding nothing.
	looks := 0
	var again uint64
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call == "stat" && name == "D" {
			if looks++; looks == 2 {
				b.mkdir("t2", "Shows/D")
				again = b.inodeOf("t2", "Shows/D")
			}
		}
		return nil
	}
	b.passes(1)
	b.fail[b.dirs["t2"]] = nil
	if again == 0 {
		t.Fatal("the pass looked at nothing at Shows/D on t2")
	}
	b.passes(6)
	if b.exists("t2", "media/Shows/E") {
		t.Error("t2's folder made again at Shows/D went to Shows/E")
	}
	if got := b.inodeOf("t2", "Shows/D"); got != again {
		t.Errorf("t2 holds at Shows/D the inode %d, not the folder the user made, %d", got, again)
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") {
		t.Error("t1 no longer holds Shows/E/e1.mkv")
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// Flaw 48's other form, which TLC gave (FlawViewFolderMadeAgainOnMaker): Shows/D holds a file on both disks; the view
// renames it to Shows/E on both, t1 its journal's disk. A user makes a folder at Shows/D on t1, then renames Shows/E to
// Shows/F there. That folder at Shows/D is a user's, and stays there whatever the passes make of the rest: a pass's
// rename of Shows/D to Shows/E on t1 takes only the folder the view keyed for t1, which the user moved to Shows/F. The
// code kept it so before the remedy too.
func TestAFolderMadeAgainOnTheRenamesOwnDiskStays(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.scan(true)
	b.now += 60_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") || !b.exists("t2", "media/Shows/E/e1.mkv") {
		t.Fatal("the rename is not made on both disks")
	}
	if open := b.openViewOps(); len(open) != 1 || open[0].Disk != "t1" {
		t.Fatalf("the rename is not t1's: %+v", open)
	}
	b.mkdir("t1", "Shows/D")
	made := b.inodeOf("t1", "Shows/D")
	b.rename("t1", "Shows/E", "Shows/F")
	b.passes(8)
	if got := b.inodeOf("t1", "Shows/D"); got != made {
		t.Errorf("t1 holds at Shows/D the inode %d, not the folder the user made, %d", got, made)
	}
	for _, id := range []string{"t1", "t2"} {
		if b.exists(id, "media/Shows/E/e1.mkv") == b.exists(id, "media/Shows/F/e1.mkv") {
			t.Errorf("%s holds the episode at both names or at neither", id)
		}
	}
}

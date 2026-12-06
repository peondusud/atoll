//go:build flaws

package jobs

import (
	"os"
	"path/filepath"
	"testing"
)

// Flaw 47 of conformance/models/README.md, open: TLC gave it on 2026-12-05 while observation 2's remedy was checked.
// Shows/D holds a file on t1, and on t2 nothing; the view renames it to Shows/E with no handle on t2, which it never
// keys (catalog.KeyViewHolder), made on t1 alone; then a user removes t2's folder directly and makes another, empty,
// at Shows/D, before a pass walked t2. That folder is a user's, and should stay at Shows/D; with no key for t2, the
// pass reads it as the folder t2 missed, and takes it to Shows/E. Nothing is lost. It fails until the maintainer's
// remedy is in.
func TestFlawAFolderMadeAgainOnAHolderTheViewNeverKeyed(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.mkdir("t2", "Shows/D")
	b.scan(true)
	b.now += 60_000_000_000
	before := b.inodeOf("t2", "Shows/D")
	w, handles := b.viewAndHandles()
	handles.Drop("t2")
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") || !b.exists("t2", "media/Shows/D") || b.exists("t2", "media/Shows/E") {
		t.Fatal("the rename is not made on t1 alone")
	}
	// Made first under another name, so that the new folder cannot take the inode of the one removed.
	b.mkdir("t2", "Shows/new")
	if err := os.Remove(filepath.Join(b.dirs["t2"], "media", "Shows/D")); err != nil {
		t.Fatal(err)
	}
	b.rename("t2", "Shows/new", "Shows/D")
	again := b.inodeOf("t2", "Shows/D")
	if again == before || again == 0 {
		t.Fatalf("the folder made again has the inode %d, the one removed %d", again, before)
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

// Flaw 48 of conformance/models/README.md, open: TLC gave it on 2026-12-05 while observation 2's remedy was checked.
// Shows/D holds a file on t1, and on t2 nothing; the view renames it to Shows/E on both, each keyed; a pass finds both
// moves, not yet due. A user removes t2's folder, now at Shows/E, directly; during the next pass, once t2's walk is
// over and the pass read what t2 holds at the old name, the user makes a folder at Shows/D there. That folder is a
// user's, and should stay at Shows/D; the pass, deciding from what it read before, reads it as the folder t2 missed,
// and takes it to Shows/E (in the model, the folder's job given t2 takes it). Nothing is lost. It fails until the
// maintainer's remedy is in.
func TestFlawAFolderMadeAgainAtTheOldNameOnceThePassLookedThere(t *testing.T) {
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
	if err := os.Remove(filepath.Join(b.dirs["t2"], "media", "Shows/E")); err != nil {
		t.Fatal(err)
	}
	var again uint64
	b.fail[b.dirs["t2"]] = func(_, name string) error {
		if again == 0 && name == "D" {
			b.mkdir("t2", "Shows/new")
			b.rename("t2", "Shows/new", "Shows/D")
			again = b.inodeOf("t2", "Shows/D")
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

// Flaw 49 of conformance/models/README.md, open: TLC gave it on 2026-12-05 while observation 1's remedy was checked, no
// view needed in the code. Other/D holds a file on t1 and t2; a user renames t1's folder to Other/E directly while t2
// is away, and the file follows there, t2's copy behind at Other/D. Once t2 is back, a user renames t2's folder to
// Other/E by hand, and t1's on to Other/F: the next pass finds t2's copy at its file's path, caught up, and t1's moved
// to Other/F. That is the file's one move, which every disk follows (specs.md §15.12); the solver lists the file's own
// path among the targets the copies moved to, by the copy's position (solver.wanted), and the file splits in two,
// Other/E/e1.mkv t2's copy alone, and Other/F/e1.mkv t1's. Nothing is lost. It fails until the maintainer's remedy is
// in.
func TestFlawACopyCaughtUpByHandAndAUserRenameElsewhereSplitTheFile(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Other/D/e1.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	b.gone[b.dirs["t2"]] = true
	b.rename("t1", "Other/D", "Other/E")
	b.passes(3)
	if got := b.filesOf(); got != "Other/E/e1.mkv" {
		t.Fatalf("the catalog holds %s, not Other/E/e1.mkv", got)
	}
	delete(b.gone, b.dirs["t2"])
	b.rename("t2", "Other/D", "Other/E")
	b.rename("t1", "Other/E", "Other/F")
	b.passes(8)
	if got := b.filesOf(); got != "Other/F/e1.mkv" {
		t.Errorf("the catalog holds %s, not Other/F/e1.mkv", got)
	}
	if got := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST(? AS BLOB) AND c.old_lpath IS NULL",
		"Other/F/e1.mkv"); got != 2 {
		t.Errorf("the catalog holds %d copies of Other/F/e1.mkv at its path, not 2", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Other/F/e1.mkv") || b.exists(id, "media/Other/E") || b.exists(id, "media/Other/D") {
			t.Errorf("%s does not hold Other/F/e1.mkv alone: %s", id, b.tree(id, "media", 0))
		}
	}
}

// Flaw 51 of conformance/models/README.md, open: the code's test of a trace TLC gave on 2026-12-05 while observation
// 1's remedy was checked (FlawChainMissedSplit). Other/D holds a file on t1 and t2; the view renames it to Other/F on
// both, then to Other/E, made on t1, t2 failing it. t2's copy at Other/F, a name the chain passed, reads as a user's
// move, no rename of the view putting it there at the chain's end (viewMoved), and the solver lists both targets, the
// view's Other/E and Other/F (solver.wanted): the file splits in two, Other/E/e1.mkv t1's copy alone, and
// Other/F/e1.mkv t2's. Flaw 23's rename of t2's folder on to Other/E, which each later pass gives, would carry t2's
// copy onto the other file's path, and goes (landsBadly). Nothing is lost. It fails until the maintainer's remedy is
// in.
func TestFlawADiskThatMissedALaterRenameOfAChainSplitsTheFile(t *testing.T) {
	b := missedLater(t)
	b.passes(8)
	b.heldOnceAt("Other/E", "Other/D", "Other/F")
}

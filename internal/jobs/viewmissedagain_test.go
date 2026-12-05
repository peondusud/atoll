package jobs

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Observation 2 of 2026-12-05, found by the tests of viewops.go's mutants (DONE.md), fixed with the maintainer's
// remedy of that day, "holder-keys" read on every holder: Shows/D holds a file on t1, and on t2 nothing; the view
// renames it to Shows/E, made on t1, t2's rename failing after the journal keyed t2's folder; then a user removes
// t2's folder directly and makes another, empty, at Shows/D. That new folder is a user's, made there since, by the journal's key: it stays at
// Shows/D, and the rename is taken in. Before, a holder that missed the rename read a folder at the old name as the
// one it missed, and the pass took the user's new folder to Shows/E.
func TestAFolderMadeAgainOnAHolderThatMissedARenameOfTheViewStaysWhereTheUserMadeIt(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.mkdir("t2", "Shows/D")
	b.scan(true)
	b.now += 60_000_000_000
	before := b.inodeOf("t2", "Shows/D")
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call == "rename" && name == "E" {
			return syscall.EIO
		}
		return nil
	}
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail[b.dirs["t2"]] = nil
	if err := b.viewOf().Reprise(t.Context()); err != nil {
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
	if got, want := b.filesOf(), "Shows/E/e1.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

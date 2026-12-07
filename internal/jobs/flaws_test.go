//go:build flaws

package jobs

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Flaw 56 of conformance/models/README.md, found in the code on 2026-12-07: Shows/D holds a file on t2 and nothing on
// t1; the view renames it to Shows/E on both, journaled on t1. Before any pass, a user removes the empty folder at
// Shows/E on t1 directly and makes another at Shows/D, with a file in it. On the rename's own disk, folderUndone reads
// a folder at the old name other than the one the journal keyed as the rename undone at once, without waiting for the
// other holders' moves to be decided (keyedDecided), as it does on any other holder: the rename is taken in as moot,
// t2's move then reads as a user's own, which every disk follows, and t1's folder goes to Shows/E with the user's
// file. Nothing is lost.
func TestFlaw56AFolderMadeAgainOnTheRenamesOwnDiskStays(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.mkdir("t1", "Shows/D")
	b.scan(true)
	b.birthOf("t1", "Shows/D")
	b.now = time.Now().UnixNano() + 1_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	if !b.exists("t2", "media/Shows/E/e1.mkv") || !b.exists("t1", "media/Shows/E") || b.exists("t1", "media/Shows/D") {
		t.Fatal("the rename is not made on both disks")
	}
	waitPast(b.now)
	if err := os.Remove(filepath.Join(b.dirs["t1"], "media", "Shows/E")); err != nil {
		t.Fatal(err)
	}
	b.write("t1", "Shows/D/mine.txt", "the user's")
	b.passes(6)
	if b.exists("t1", "media/Shows/E/mine.txt") || !b.exists("t1", "media/Shows/D/mine.txt") {
		t.Error("t1's folder made again at Shows/D went to Shows/E with the user's file")
	}
	if !b.exists("t2", "media/Shows/E/e1.mkv") {
		t.Error("t2 no longer holds Shows/E/e1.mkv")
	}
}

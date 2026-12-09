package jobs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A part observation 2's remedy needed, found by TLC on 2026-12-05 (conformance/models/README.md): the view renames
// Shows/D to Shows/E on both disks, each keyed; during the next pass, once t1's walk found its move, not yet due, a
// user makes a folder at Shows/D on t2 directly, with a file in it, and removes t2's at Shows/E. t2 holds at the old
// name a folder made there since, a user's, which reads as the rename undone there. Taken in then, t1's move, decided
// by the next pass, read as a user's own rename, which every disk follows, and t2's folder went to Shows/E with the
// user's file; the take-in now waits until t1's move is decided (keyedDecided), which t2 does not follow.
func TestAFolderMadeAgainOnAHolderWaitsForTheOtherMovesBeforeTheTakeIn(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.mkdir("t2", "Shows/D")
	b.scan(true)
	b.now += 60_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	var again uint64
	b.walkFail[b.dirs["t2"]] = func(string, string) error {
		if again == 0 {
			b.mkdir("t2", "Shows/new")
			b.rename("t2", "Shows/new", "Shows/D")
			again = b.inodeOf("t2", "Shows/D")
			b.write("t2", "Shows/D/mine.txt", "the user's")
			if err := os.Remove(filepath.Join(b.dirs["t2"], "media", "Shows/E")); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	b.pass()
	b.walkFail[b.dirs["t2"]] = nil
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

// Flaw 56's steps (conformance/models/README.md), recorded on 2026-12-07 as failing, which they never did on the
// committed code (observation 12): Shows/D holds a file on t2 and nothing on t1; the view renames it to Shows/E on
// both, journaled on t1. Before any pass, a user removes the empty folder at Shows/E on t1 directly and makes another
// at Shows/D, with a file in it. The user's folder and file stay at
// Shows/D: the view recorded its rename on t2 itself, no walk finds t2's folder moved, and the rename taken in as
// undone on t1 leaves nothing to follow, with the maintainer's remedy (a), keyedDecided on that disk too, or without.
func TestAFolderMadeAgainOnTheRenamesOwnDiskWithItsFileStays(t *testing.T) {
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

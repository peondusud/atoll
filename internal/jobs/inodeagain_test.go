package jobs

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/fsx"
)

// reinodedDir gives one inode as another, as a filesystem that hands a freed inode out again at once does (ext4, and
// overlayfs on it, often do): the folder made at a name holds then the inode of the one removed just before.
type reinodedDir struct {
	fsx.Dir
	from, to uint64
}

func (d *reinodedDir) Unwrap() fsx.Dir { return d.Dir }

func (d *reinodedDir) reinode(st fsx.Stat, err error) (fsx.Stat, error) {
	if st.Ino == d.from {
		st.Ino = d.to
	}
	return st, err //nolint:wrapcheck // a test double
}

func (d *reinodedDir) Info() (fsx.Stat, error) { return d.reinode(d.Dir.Info()) }

func (d *reinodedDir) Stat(name string) (fsx.Stat, error) { return d.reinode(d.Dir.Stat(name)) }

func (d *reinodedDir) OpenDir(name string) (fsx.Dir, error) {
	sub, err := d.Dir.OpenDir(name)
	if err != nil {
		return nil, err //nolint:wrapcheck // a test double
	}
	return &reinodedDir{Dir: sub, from: d.from, to: d.to}, nil
}

// The maintainer's remedy of 2026-12-06 for a folder's inode handed out again, "born-after" everywhere: Shows/D holds a
// file on t1 and nothing on t2; the view renames it to Shows/E on both, each keyed. Before any pass, a user removes the
// empty folder at Shows/E on t2 directly and makes another at Shows/D, with a file in it, which the filesystem gives the
// inode of the one removed. That folder, born after the rename was journaled, is a user's, and stays at Shows/D with
// what the user put in it, whatever its inode. Before, it read as the folder the view keyed there, the rename missed
// on that disk, and a job took it to Shows/E with the user's file. Nothing was lost. The same on the rename's own disk
// is flaw 56, whatever the inode (viewkeyeddecided_test.go).
func TestAFolderMadeAgainWithTheInodeOfTheOneRemovedStays(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.mkdir("t2", "Shows/D")
	b.scan(true)
	key := b.inodeOf("t2", "Shows/D")
	b.birthOf("t2", "Shows/D")
	// The view's clock is the disks' own, as the daemon's is: the rename is journaled after the folder was made.
	b.now = time.Now().UnixNano() + 1_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") || !b.exists("t2", "media/Shows/E") || b.exists("t2", "media/Shows/D") {
		t.Fatal("the rename is not made on both disks")
	}
	waitPast(b.now)
	if err := os.Remove(filepath.Join(b.dirs["t2"], "media", "Shows/E")); err != nil {
		t.Fatal(err)
	}
	b.write("t2", "Shows/D/mine.txt", "the user's")
	made := b.inodeOf("t2", "Shows/D")
	b.tops[b.dirs["t2"]] = func(top fsx.Dir) fsx.Dir { return &reinodedDir{Dir: top, from: made, to: key} }
	b.passes(6)
	if b.exists("t2", "media/Shows/E/mine.txt") {
		t.Error("t2's folder made again at Shows/D went to Shows/E with the user's file")
	}
	if !b.exists("t2", "media/Shows/D/mine.txt") {
		t.Error("t2 no longer holds Shows/D/mine.txt")
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") {
		t.Error("t1 no longer holds Shows/E/e1.mkv")
	}
}

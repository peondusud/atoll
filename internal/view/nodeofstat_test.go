package view

import (
	"testing"

	"github.com/peondusud/atoll/internal/fsx"
)

// What a look found on a disk is presented as the view presents what it made or wrote there: a file with its
// modification time in nanoseconds and its inode as its key, a folder with one link and no key, a symbolic link with
// its target as its size (NodeOfStat; specs.md §21.2).
func TestNodeOfStatPresentsWhatALookFound(t *testing.T) {
	st := fsx.Stat{Kind: fsx.KindFile, Mode: 0o640, Uid: 1000, Gid: 100, Size: 11, Ino: 42, Nlink: 2,
		Mtime: fsx.Time{Sec: 3, Nsec: 7}}
	n := NodeOfStat("t1", &st, "")
	if n.Kind != NodeFile || n.Disk != "t1" || n.Mode != 0o640 || n.UID != 1000 || n.GID != 100 || n.Size != 11 ||
		n.MtimeNS != 3_000_000_007 || n.Nlink != 2 || n.FileKey != "42" {
		t.Errorf("a file: %+v", n)
	}
	st.Kind = fsx.KindDir
	if n := NodeOfStat("t1", &st, ""); n.Kind != NodeDir || n.Nlink != 1 || n.FileKey != "" || n.MtimeNS != 3_000_000_007 {
		t.Errorf("a folder: %+v", n)
	}
	st.Kind = fsx.KindSymlink
	if n := NodeOfStat("t1", &st, "a.mkv"); n.Kind != NodeSymlink || n.Target != "a.mkv" || n.Size != 5 || n.FileKey != "" {
		t.Errorf("a symbolic link: %+v", n)
	}
}

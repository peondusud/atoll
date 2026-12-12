package watch

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// A file's record never reaches the tree of the folders watched, whatever sits at its name by the time it is read. A
// file made and renamed away, then a folder made at its name, all before one read: the folder is watched, by its own
// record. Taken through what a folder's record does, the file's first record would watch the folder that took its
// name, its second would set that folder aside as one that left, and the end of the read would forget it, with its
// watch, though it is there (specs.md §15.1).
func TestAFilesRecordsLeaveTheFolderThatTookItsNameWatched(t *testing.T) {
	root := t.TempDir()
	s, sc := scriptedInotify(t, root)
	// The folder is there by the time the file's records are read.
	if err := os.Mkdir(filepath.Join(root, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	rootWD := s.tree.root.key
	sc.steps = []readStep{{data: events(
		inotifyEvent(rootWD, unix.IN_CREATE, 0, "x"),
		inotifyEvent(rootWD, unix.IN_MOVED_FROM, 9, "x"),
		inotifyEvent(rootWD, unix.IN_CREATE|unix.IN_ISDIR, 0, "x"),
	)}}
	out, _, err := s.drain(make([]byte, 4096))
	if err != nil {
		t.Fatal(err)
	}
	if nodeAt(s.tree, "x") == nil || len(s.moved) != 0 {
		t.Errorf("the folder at x is not watched, or a folder waits for its other end: %d waiting, changes %+v", len(s.moved), out)
	}
}

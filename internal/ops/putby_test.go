package ops

import (
	"errors"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

func TestAFileTheViewPutAtTheNewNameOfARenameStays(t *testing.T) {
	const saved = "a file saved at b"
	for _, by := range []string{"the view", "a program", "nothing asked"} {
		t.Run(by, func(t *testing.T) {
			mount := newMount(t)
			put(t, mount, "media/a", "film")
			row := rowAt(t, mount, "a")
			op := &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "a", Path2: "b", FileKey: row.FileKey.String}
			renamed, done := false, false
			d := openAt(t, mount, func(call, name string) error {
				if renamed && !done {
					done = true
					save(t, mount, "media/b", saved)
				}
				renamed = renamed || call == "rename" && name == "b"
				return nil
			})
			asked := ""
			if by != "nothing asked" {
				d.LeaveWhatIsPutBy(func(path, key string) bool {
					asked = path
					return by == "the view" && key == keyAt(t, mount, "media/b")
				})
			}
			_, _, err := d.RenameFile(op, row)
			if !errors.Is(err, ErrGone) {
				t.Fatalf("the rename gave %v, want the copy gone", err)
			}
			at, free := "media/a", "media/b"
			if by == "the view" {
				at, free = free, at
			}
			if !holding(mount, at, saved) || !absent(mount, free) {
				t.Errorf("the file saved is not at %s alone", at)
			}
			if by != "nothing asked" && asked != "b" {
				t.Errorf("asked of %q, want of b", asked)
			}
		})
	}
}

func TestARenameRecordsTheCopyAndNotAFileSavedOverItSince(t *testing.T) {
	mount := newMount(t)
	put(t, mount, "media/a", "film")
	row := rowAt(t, mount, "a")
	op := &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "a", Path2: "b", FileKey: row.FileKey.String}
	moved, _, err := openAt(t, mount, onceAfter("rename", "syncentry", func() { save(t, mount, "media/b", "a longer save") }, nil)).RenameFile(op, row)
	if err != nil {
		t.Fatal(err)
	}
	if got := keyOf(&moved.Stat); got != row.FileKey.String || moved.Stat.Size != int64(len("film")) {
		t.Errorf("it recorded the inode %s, of %d bytes, want the copy's %s", got, moved.Stat.Size, row.FileKey.String)
	}
	if !holding(mount, "media/b", "a longer save") {
		t.Error("the file saved is not at b")
	}
}

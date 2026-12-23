package writer

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/view"
)

// linkOn puts a symbolic link on a disk, as the catalog records it.
func (b *bench) linkOn(disk, path, target string) {
	b.t.Helper()
	if err := os.Symlink(target, filepath.Join(b.mount[disk], "media", filepath.FromSlash(path))); err != nil {
		b.t.Fatal(err)
	}
	b.exec(`INSERT INTO entries(lpath, disk_id, kind, target, mode, mtime_ns, created_by) VALUES (CAST(? AS BLOB), ?, 'symlink', CAST(? AS BLOB), 511, 5, 'user')`,
		path, disk, target)
}

// leads gives what a symbolic link of a disk leads to, "none" for a name that is no link.
func (b *bench) leads(disk, path string) string {
	to, err := os.Readlink(filepath.Join(b.mount[disk], "media", filepath.FromSlash(path)))
	if err != nil {
		return "none"
	}
	return to
}

// A symbolic link is renamed through the view as a file is, on the disk that presents it: to a name that is free, onto a
// file, whose copy goes to the trash first, or onto another link, which is removed first and goes to no trash, as a
// file renamed onto a link removes it (specs.md §21.2; conformance/models/README.md, flaw 118, the maintainer's remedy
// of 2026-12-19, "links renamed as files are"). Before, each answered an error, and the copy of a file there went to the
// trash all the same.
func TestASymbolicLinkIsRenamedAsAFileIs(t *testing.T) {
	for _, tc := range []struct {
		name string
		// on is the disk of the link at the new name, if any; to the new name; from what is renamed, Films/new by default.
		on, from, to string
		trash        string
	}{
		{name: "to a free name", to: "Films/free"},
		{name: "onto a file of another disk, its own holding a copy", to: "Films/a.mkv", trash: "t1"},
		{name: "onto a link of its disk", on: "t1", to: "Films/old"},
		{name: "onto a link of another disk", on: "t2", to: "Films/old"},
		{name: "a file onto a link of its disk", on: "t2", from: "Films/a.mkv", to: "Films/old"},
		{name: "a file onto a link of another disk", on: "t1", from: "Films/a.mkv", to: "Films/old"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			disk, from := "t1", "Films/new"
			b.linkOn("t1", from, "made")
			if tc.from != "" {
				disk, from = "t2", tc.from
			}
			if tc.on != "" {
				b.linkOn(tc.on, tc.to, "before")
			}
			if n := b.lookup(from); n.Disk != disk {
				t.Fatalf("%s is presented from %s", from, n.Disk)
			}
			if err := b.w.Rename(t.Context(), from, tc.to, false, root); err != nil {
				t.Fatalf("the rename: %v", err)
			}
			n := b.lookup(tc.to)
			if tc.from == "" && (n == nil || n.Kind != view.NodeSymlink || n.Target != "made" || b.leads("t1", tc.to) != "made") {
				t.Errorf("the new name presents %+v, and leads on t1 to %q", n, b.leads("t1", tc.to))
			}
			if tc.from != "" && (n == nil || n.Kind != view.NodeFile || b.on("t2", tc.to) != "from t2") {
				t.Errorf("the new name presents %+v, and t2 holds %q", n, b.on("t2", tc.to))
			}
			if _, err := os.Lstat(filepath.Join(b.mount[disk], "media", filepath.FromSlash(from))); err == nil {
				t.Error("the old name is still there")
			}
			if tc.on != "" && b.leads(tc.on, tc.to) == "before" {
				t.Error("the link replaced is still there")
			}
			if got := b.viewStates(catalog.ViewUnlink); (tc.on != "") != slices.Equal(got, []string{"done"}) || len(got) > 1 {
				t.Errorf("the journal's removals: %q", got)
			}
			for _, id := range []string{"t1", "t2"} {
				if got := len(b.trashed(id)); (got == 1) != (id == tc.trash) || got > 1 {
					t.Errorf("the trash of %s holds %d files", id, got)
				}
			}
			if b.planned() != 0 {
				t.Errorf("%d operations left planned", b.planned())
			}
		})
	}
}

// A rename between two disks one of which holds a symbolic link at the new name, the other presenting something else
// there, moves nothing and removes nothing: EXDEV, on which a program copies (specs.md §21.2, flaw 118).
func TestARenameOntoANameTwoDisksHoldOneOfThemALinkMovesNothing(t *testing.T) {
	t.Run("the link behind the file presented", func(t *testing.T) {
		b := acrossBench(t, false, false)
		if err := os.Symlink("behind", filepath.Join(b.mount["t1"], "media", "Films", "a.mkv")); err != nil {
			t.Fatal(err)
		}
		if err := b.w.Rename(t.Context(), "Films/new.mkv", "Films/a.mkv", false, root); !errors.Is(err, ErrNameLeftThere) {
			t.Errorf("the rename: %v, want %v", err, ErrNameLeftThere)
		}
		if b.on("t1", "Films/new.mkv") != "new" || b.leads("t1", "Films/a.mkv") != "behind" || b.on("t2", "Films/a.mkv") != "from t2" {
			t.Error("something moved")
		}
	})
	t.Run("the link presented before a file", func(t *testing.T) {
		b := newBench(t, "ext4")
		b.linkOn("t1", "Films/old", "before")
		if err := os.WriteFile(filepath.Join(b.mount["t2"], "media", "Films", "old"), []byte("behind"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := b.w.Rename(t.Context(), "Films/a.mkv", "Films/old", false, root); !errors.Is(err, ErrNameLeftThere) {
			t.Errorf("the rename: %v, want %v", err, ErrNameLeftThere)
		}
		if b.on("t2", "Films/a.mkv") != "from t2" || b.leads("t1", "Films/old") != "before" || b.on("t2", "Films/old") != "behind" {
			t.Error("something moved")
		}
	})
}

// A symbolic link that could not be removed keeps its name, and nothing is renamed; once it is removed, a rename that
// fails leaves what was to move at its old name, and one a disk lost leaves planned is finished by the reprise.
func TestARenameOntoASymbolicLinkWithAFault(t *testing.T) {
	for _, tc := range []struct {
		name, call string
		err        error
		// left and at: what the old name and the new one lead to on t1 after the reprise.
		left, at string
	}{
		{"the link not removed", "unlink", syscall.EACCES, "made", "before"},
		{"the rename refused", "rename", syscall.EACCES, "made", "none"},
		{"the disk lost at the rename", "rename", syscall.EIO, "made", "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			b.linkOn("t1", "Films/new", "made")
			b.linkOn("t1", "Films/old", "before")
			b.machine.setFail(b.mount["t1"], func(call, _ string) error {
				if call == tc.call {
					return tc.err
				}
				return nil
			})
			err := b.w.Rename(t.Context(), "Films/new", "Films/old", false, root)
			if !errors.Is(err, tc.err) && !errors.Is(err, ops.ErrDiskLost) {
				t.Errorf("the rename: %v", err)
			}
			b.machine.setFail(b.mount["t1"], nil)
			if err := b.w.Reprise(t.Context()); err != nil {
				t.Fatal(err)
			}
			if left, at := b.leads("t1", "Films/new"), b.leads("t1", "Films/old"); left != tc.left || at != tc.at {
				t.Errorf("the old name leads to %q and the new one to %q, want %q and %q", left, at, tc.left, tc.at)
			}
			if b.planned() != 0 {
				t.Errorf("%d operations left planned", b.planned())
			}
		})
	}
}

// On a driver with no RENAME_NOREPLACE a link is renamed through tmp/, as a file is, and nothing stays there.
func TestASymbolicLinkIsRenamedThroughTmp(t *testing.T) {
	b := ntfs3gBench(t)
	b.linkOn("t2", "Films/new", "made")
	b.linkOn("t2", "Films/old", "before")
	b.asNTFS3G("t2", nil)
	if err := b.w.Rename(t.Context(), "Films/new", "Films/old", false, root); err != nil {
		t.Fatalf("the rename: %v", err)
	}
	if left, at := b.leads("t2", "Films/new"), b.leads("t2", "Films/old"); left != "none" || at != "made" {
		t.Errorf("the old name leads to %q and the new one to %q", left, at)
	}
	if got := b.inTmp("t2"); len(got) != 0 || b.planned() != 0 {
		t.Errorf("tmp/ holds %q, %d operations planned", got, b.planned())
	}
	if done, named := b.renameOps(); !slices.Equal(done, []string{"t2:done"}) || named != 1 {
		t.Errorf("the rename's operations: %v, %d named by the view's journal", done, named)
	}
}

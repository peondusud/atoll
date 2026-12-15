package ops

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/fsx"
)

// A pin compares what a check found with what a look finds: the inode, the kind, the owner, the group and the mode,
// all that a check reads, never the size, the times or the names; a path the check did not look at, or no check at
// all, takes anything, and one where it found nothing takes nothing (specs.md §21.2; scrutineer's finding 9,
// 2026-12-09).
func TestAPinHoldsWhatTheCheckFound(t *testing.T) {
	st := fsx.Stat{Ino: 7, Kind: fsx.KindFile, Uid: 1000, Gid: 1001, Mode: 0o640, Size: 3, Nlink: 1, Mtime: fsx.Time{Sec: 1}}
	but := func(change func(*fsx.Stat)) fsx.Stat {
		s := st
		change(&s)
		return s
	}
	checked := Checked{"Films/a.mkv": PinOf(&st, true), "Films/b.mkv": PinOf(&st, false)}
	for _, tc := range []struct {
		name    string
		c       Checked
		logical string
		st      fsx.Stat
		holds   bool
	}{
		{"no check", nil, "Films/a.mkv", but(func(s *fsx.Stat) { s.Ino = 8 }), true},
		{"a path it did not look at", checked, "Films/c.mkv", but(func(s *fsx.Stat) { s.Ino = 8 }), true},
		{"what it found", checked, "Films/a.mkv", st, true},
		{"what it found, written and linked since", checked, "Films/a.mkv", but(func(s *fsx.Stat) {
			s.Size, s.Nlink, s.Mtime = 9, 2, fsx.Time{Sec: 2}
		}), true},
		{"another inode", checked, "Films/a.mkv", but(func(s *fsx.Stat) { s.Ino = 8 }), false},
		{"another kind", checked, "Films/a.mkv", but(func(s *fsx.Stat) { s.Kind = fsx.KindSymlink }), false},
		{"another owner", checked, "Films/a.mkv", but(func(s *fsx.Stat) { s.Uid = 0 }), false},
		{"another group", checked, "Films/a.mkv", but(func(s *fsx.Stat) { s.Gid = 0 }), false},
		{"another mode", checked, "Films/a.mkv", but(func(s *fsx.Stat) { s.Mode = 0o4755 }), false},
		{"where it found nothing", checked, "Films/b.mkv", st, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.c.Holds(tc.logical, &tc.st); got != tc.holds {
				t.Errorf("holds: %v", got)
			}
			err := tc.c.changed(tc.logical, &tc.st)
			if tc.holds != (err == nil) || err != nil && (!errors.Is(err, ErrChanged) || !errors.Is(err, ErrGone)) {
				t.Errorf("%v", err)
			}
		})
	}
	if pin := PinOf(&st, false); pin != (Pin{}) {
		t.Errorf("nothing found: %+v", pin)
	}
	for _, p := range [][2]string{{"Films/a.mkv", "Films"}, {"a.mkv", ""}, {"A/B/c", "A/B"}} {
		if got := parentOf(p[0]); got != p[1] {
			t.Errorf("the folder of %q: %q", p[0], got)
		}
	}
}

// theirs is what a file another account puts at a name holds.
const theirs = "not theirs"

// plantedTree is a disk of the account that runs the tests, under media/: Series/e01, a file, Series/S01 and
// Series/Empty, folders, Series/latest, a symbolic link to e01, and Films, a folder; and under Planted what another
// account puts at those names: file, 0600, dir, 0700, empty, and link, a symbolic link to elsewhere.
type plantedTree struct {
	t        *testing.T
	mount    string
	uid, gid uint32
}

func newPlantedTree(t *testing.T) *plantedTree {
	t.Helper()
	tr := &plantedTree{t: t, mount: newMount(t), uid: uint32(os.Getuid()), gid: uint32(os.Getgid())} //nolint:gosec // an account's number
	put(t, tr.mount, "media/Series/e01", "episode")
	put(t, tr.mount, "media/Planted/file", theirs)
	for _, folder := range []string{"Series/S01", "Series/Empty", "Films", "Planted/dir"} {
		mustMkdir(t, tr.path(folder))
	}
	for path, mode := range map[string]os.FileMode{"Planted/file": 0o600, "Planted/dir": 0o700} {
		if err := os.Chmod(tr.path(path), mode); err != nil {
			t.Fatal(err)
		}
	}
	for path, target := range map[string]string{"Series/latest": "e01", "Planted/link": "elsewhere"} {
		if err := os.Symlink(target, tr.path(path)); err != nil {
			t.Fatal(err)
		}
	}
	return tr
}

// path is the full path of a logical path.
func (tr *plantedTree) path(logical string) string {
	return filepath.Join(tr.mount, "media", filepath.FromSlash(logical))
}

// pin gives what a check finds at each logical path now.
func (tr *plantedTree) pin(logical ...string) Checked {
	tr.t.Helper()
	c := Checked{}
	for _, l := range logical {
		if _, err := os.Lstat(tr.path(l)); errors.Is(err, fs.ErrNotExist) {
			c[l] = Pin{}
			continue
		}
		st := statAt(tr.t, tr.mount, "media/"+l)
		c[l] = PinOf(&st, true)
	}
	return c
}

// key is the inode of what is at a logical path, as a look before an operation gives it.
func (tr *plantedTree) key(logical string) string {
	tr.t.Helper()
	return keyAt(tr.t, tr.mount, "media/"+logical)
}

// swapIn puts what another account planted at a logical path, a folder there going to its name with .old first.
func (tr *plantedTree) swapIn(planted, logical string) {
	tr.t.Helper()
	if info, err := os.Lstat(tr.path(logical)); err == nil && info.IsDir() {
		tr.rename(logical, logical+".old")
	}
	tr.rename("Planted/"+planted, logical)
}

func (tr *plantedTree) rename(from, to string) {
	tr.t.Helper()
	if err := os.Rename(tr.path(from), tr.path(to)); err != nil {
		tr.t.Error(err)
	}
}

// linkInto gives what is at a logical path another name in the planted folder, a hard link of it: the same entry in
// another folder.
func (tr *plantedTree) linkInto(logical string) {
	tr.t.Helper()
	if err := os.Link(tr.path(logical), tr.path("Planted/dir/"+filepath.Base(logical))); err != nil {
		tr.t.Error(err)
	}
}

// plantedFile checks that the file at a logical path is the planted one, as it was planted.
func (tr *plantedTree) plantedFile(t *testing.T, logical string) {
	t.Helper()
	st := lstatOf(t, tr.path(logical))
	if st.Mode&0o7777 != 0o600 || st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Nlink != 1 ||
		st.Uid != tr.uid || st.Gid != tr.gid {
		t.Errorf("the planted file: %+v", st)
	}
	if data, err := os.ReadFile(tr.path(logical)); err != nil || string(data) != theirs {
		t.Errorf("the planted file holds %q, %v", data, err)
	}
	noAttr(t, tr.path(logical))
}

// plantedFolder checks that the folder at a logical path is the planted one, as it was planted.
func (tr *plantedTree) plantedFolder(t *testing.T, logical string) {
	t.Helper()
	if st := lstatOf(t, tr.path(logical)); st.Mode&0o7777 != 0o700 || st.Mode&syscall.S_IFMT != syscall.S_IFDIR {
		t.Errorf("the planted folder: %+v", st)
	}
	noAttr(t, tr.path(logical))
}

// plantedLink checks that the symbolic link at a logical path is the planted one, as it was planted.
func (tr *plantedTree) plantedLink(t *testing.T, logical string) {
	t.Helper()
	if target, err := os.Readlink(tr.path(logical)); err != nil || target != "elsewhere" {
		t.Errorf("the planted link: %q, %v", target, err)
	}
	if st := lstatOf(t, tr.path(logical)); st.Gid != tr.gid {
		t.Errorf("the planted link's group: %d", st.Gid)
	}
}

// absent checks that nothing is at each logical path.
func (tr *plantedTree) absent(t *testing.T, logical ...string) {
	t.Helper()
	for _, l := range logical {
		if _, err := os.Lstat(tr.path(l)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: %v", l, err)
		}
	}
}

// present checks that something is at each logical path.
func (tr *plantedTree) present(t *testing.T, logical ...string) {
	t.Helper()
	for _, l := range logical {
		if _, err := os.Lstat(tr.path(l)); err != nil {
			t.Errorf("%s: %v", l, err)
		}
	}
}

func lstatOf(t *testing.T, path string) syscall.Stat_t {
	t.Helper()
	var st syscall.Stat_t
	if err := syscall.Lstat(path, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func noAttr(t *testing.T, path string) {
	t.Helper()
	if size, err := syscall.Getxattr(path, "user.a", nil); err == nil || size > 0 {
		t.Errorf("%s has user.a", path)
	}
}

// firesAt runs change once, right before the first call of fsx of a kind that names name.
func firesAt(call, name string, change func()) func(string, string) error {
	done := false
	return func(c, n string) error {
		if !done && c == call && n == name {
			done = true
			change()
		}
		return nil
	}
}

// An operation the view asks on a user's behalf acts on what its check found and on nothing another account put at a
// name since, before the operation or as it opens what it acts on: the planted file, folder or symbolic link keeps its
// mode, its owner, its names, its content and its attributes, no name is made in a planted folder, nothing is removed
// or moved, a hard link made of the planted file goes again, and ErrChanged says that nothing was done (specs.md
// §21.2; scrutineer's finding 9, 2026-12-09). call and at are the call of fsx, and the name it names, right before which
// the change happens; with none, it happens right after the check.
func TestUserOperationsActOnlyOnWhatWasChecked(t *testing.T) {
	uid, gid := uint32(os.Getuid()), uint32(os.Getgid()) //nolint:gosec // an account's number
	group := gid
	if uid == 0 {
		group = 4242
	}
	mode := func(m uint32) *uint32 { return &m }
	like := func(string) (*fsx.Stat, error) { return &fsx.Stat{Mode: 0o755, Uid: uid, Gid: gid}, nil }
	for _, tc := range []struct {
		name     string
		checked  []string
		call, at string
		change   func(tr *plantedTree)
		do       func(d *Disk, c Checked, tr *plantedTree) error
		kept     func(t *testing.T, tr *plantedTree)
	}{
		{
			name: "a file's mode, as it opens it", checked: []string{"Series/e01"}, call: "openwrite", at: "e01",
			change: func(tr *plantedTree) { tr.swapIn("file", "Series/e01") },
			do: func(d *Disk, c Checked, _ *plantedTree) error {
				_, err := d.SetUserAttrs("Series/e01", &UserAttrs{Mode: mode(0o4755)}, c)
				return err
			},
			kept: func(t *testing.T, tr *plantedTree) { tr.plantedFile(t, "Series/e01") },
		},
		{
			name: "a folder's mode, as it opens it", checked: []string{"Series/S01"}, call: "opendir", at: "S01",
			change: func(tr *plantedTree) { tr.swapIn("dir", "Series/S01") },
			do: func(d *Disk, c Checked, _ *plantedTree) error {
				_, err := d.SetUserAttrs("Series/S01", &UserAttrs{Mode: mode(0o777)}, c)
				return err
			},
			kept: func(t *testing.T, tr *plantedTree) { tr.plantedFolder(t, "Series/S01") },
		},
		{
			name: "a symbolic link's group, as it gives it", checked: []string{"Series/latest"}, call: "lchown", at: "latest",
			change: func(tr *plantedTree) { tr.swapIn("link", "Series/latest") },
			do: func(d *Disk, c Checked, _ *plantedTree) error {
				_, err := d.SetUserAttrs("Series/latest", &UserAttrs{GID: &group}, c)
				return err
			},
			kept: func(t *testing.T, tr *plantedTree) { tr.plantedLink(t, "Series/latest") },
		},
		{
			name: "a file opened to write", checked: []string{"Series/e01"}, call: "openwrite", at: "e01",
			change: func(tr *plantedTree) { tr.swapIn("file", "Series/e01") },
			do: func(d *Disk, c Checked, _ *plantedTree) error {
				w, _, err := d.OpenUserFile("Series/e01", c)
				if err == nil {
					_ = w.Close()
				}
				return err
			},
			kept: func(t *testing.T, tr *plantedTree) { tr.plantedFile(t, "Series/e01") },
		},
		{
			name: "a file's attribute, as it opens it", checked: []string{"Series/e01"}, call: "openfile", at: "e01",
			change: func(tr *plantedTree) { tr.swapIn("file", "Series/e01") },
			do: func(d *Disk, c Checked, _ *plantedTree) error {
				return d.SetUserXattr("Series/e01", "user.a", []byte("1"), 0, c)
			},
			kept: func(t *testing.T, tr *plantedTree) { tr.plantedFile(t, "Series/e01") },
		},
		{
			name: "a folder's attribute, as it opens it", checked: []string{"Series/S01"}, call: "opendir", at: "S01",
			change: func(tr *plantedTree) { tr.swapIn("dir", "Series/S01") },
			do: func(d *Disk, c Checked, _ *plantedTree) error {
				return d.SetUserXattr("Series/S01", "user.a", []byte("1"), 0, c)
			},
			kept: func(t *testing.T, tr *plantedTree) { tr.plantedFolder(t, "Series/S01") },
		},
		{
			name: "an attribute removed, before it", checked: []string{"Series/e01"},
			change: func(tr *plantedTree) { tr.swapIn("file", "Series/e01") },
			do: func(d *Disk, c Checked, tr *plantedTree) error {
				if err := syscall.Setxattr(tr.path("Series/e01"), "user.b", []byte("1"), 0); err != nil {
					return err
				}
				return d.RemoveUserXattr("Series/e01", "user.b", c)
			},
			kept: func(t *testing.T, tr *plantedTree) {
				if size, err := syscall.Getxattr(tr.path("Series/e01"), "user.b", nil); err != nil || size != 1 {
					t.Errorf("the planted file's user.b: %d, %v", size, err)
				}
			},
		},
		{
			name: "a symbolic link removed", checked: []string{"Series", "Series/latest"},
			change: func(tr *plantedTree) { tr.swapIn("link", "Series/latest") },
			do:     func(d *Disk, c Checked, _ *plantedTree) error { return d.RemoveUser("Series/latest", false, c) },
			kept:   func(t *testing.T, tr *plantedTree) { tr.plantedLink(t, "Series/latest") },
		},
		{
			name: "a folder removed", checked: []string{"Series", "Series/Empty"},
			change: func(tr *plantedTree) { tr.swapIn("dir", "Series/Empty") },
			do:     func(d *Disk, c Checked, _ *plantedTree) error { return d.RemoveUser("Series/Empty", true, c) },
			kept:   func(t *testing.T, tr *plantedTree) { tr.plantedFolder(t, "Series/Empty") },
		},
		{
			name: "a removal, from another folder", checked: []string{"Series", "Series/latest"},
			change: func(tr *plantedTree) {
				tr.linkInto("Series/latest")
				tr.swapIn("dir", "Series")
			},
			do: func(d *Disk, c Checked, _ *plantedTree) error { return d.RemoveUser("Series/latest", false, c) },
			kept: func(t *testing.T, tr *plantedTree) {
				tr.present(t, "Series/latest", "Series.old/latest")
			},
		},
		{
			name: "a folder renamed, its mode changed since", checked: []string{"Series", "Series/S01", "Films"},
			change: func(tr *plantedTree) {
				if err := os.Chmod(tr.path("Series/S01"), 0o700); err != nil {
					tr.t.Error(err)
				}
			},
			do: func(d *Disk, c Checked, tr *plantedTree) error {
				return d.RenameUser("Series/S01", "Films/S01", true, tr.key("Series/S01"), like, c)
			},
			kept: func(t *testing.T, tr *plantedTree) {
				tr.present(t, "Series/S01")
				tr.absent(t, "Films/S01")
			},
		},
		{
			name: "a rename, into another folder", checked: []string{"Series", "Series/e01", "Films"},
			change: func(tr *plantedTree) { tr.swapIn("dir", "Films") },
			do: func(d *Disk, c Checked, tr *plantedTree) error {
				return d.RenameUser("Series/e01", "Films/e01", false, tr.key("Series/e01"), like, c)
			},
			kept: func(t *testing.T, tr *plantedTree) {
				tr.present(t, "Series/e01")
				tr.absent(t, "Films/e01", "Films.old/e01")
			},
		},
		{
			name: "a rename, from another folder", checked: []string{"Series", "Series/e01", "Films"},
			change: func(tr *plantedTree) {
				tr.linkInto("Series/e01")
				tr.swapIn("dir", "Series")
			},
			do: func(d *Disk, c Checked, tr *plantedTree) error {
				return d.RenameUser("Series/e01", "Films/e01", false, tr.key("Series/e01"), like, c)
			},
			kept: func(t *testing.T, tr *plantedTree) {
				tr.present(t, "Series/e01", "Series.old/e01")
				tr.absent(t, "Films/e01")
			},
		},
		{
			name: "a hard link, its mode changed since", checked: []string{"Series", "Series/e01"},
			change: func(tr *plantedTree) {
				if err := os.Chmod(tr.path("Series/e01"), 0o600); err != nil {
					tr.t.Error(err)
				}
			},
			do: func(d *Disk, c Checked, tr *plantedTree) error {
				_, err := d.LinkUser("Series/e01", "Series/e02", tr.key("Series/e01"), like, c)
				return err
			},
			kept: func(t *testing.T, tr *plantedTree) {
				tr.absent(t, "Series/e02")
				if st := lstatOf(t, tr.path("Series/e01")); st.Nlink != 1 {
					t.Errorf("%d names", st.Nlink)
				}
			},
		},
		{
			name: "a hard link, as it links it", checked: []string{"Series", "Series/e01"}, call: "link", at: "e02",
			change: func(tr *plantedTree) { tr.swapIn("file", "Series/e01") },
			do: func(d *Disk, c Checked, tr *plantedTree) error {
				_, err := d.LinkUser("Series/e01", "Series/e02", tr.key("Series/e01"), like, c)
				return err
			},
			kept: func(t *testing.T, tr *plantedTree) {
				tr.plantedFile(t, "Series/e01")
				tr.absent(t, "Series/e02")
			},
		},
		{
			name: "a hard link, into another folder", checked: []string{"Series", "Series/e01", "Films"},
			change: func(tr *plantedTree) { tr.swapIn("dir", "Films") },
			do: func(d *Disk, c Checked, tr *plantedTree) error {
				_, err := d.LinkUser("Series/e01", "Films/e02", tr.key("Series/e01"), like, c)
				return err
			},
			kept: func(t *testing.T, tr *plantedTree) { tr.absent(t, "Films/e02", "Films.old/e02") },
		},
		{
			name: "a file made, in another folder", checked: []string{"Films"},
			change: func(tr *plantedTree) { tr.swapIn("dir", "Films") },
			do: func(d *Disk, c Checked, _ *plantedTree) error {
				w, _, err := d.CreateUserFile("Films/new", 0o644, uid, gid, like, c)
				if err == nil {
					_ = w.Close()
				}
				return err
			},
			kept: func(t *testing.T, tr *plantedTree) { tr.absent(t, "Films/new", "Films.old/new") },
		},
		{
			name: "a folder made, where the check found none", checked: []string{"Music"},
			change: func(tr *plantedTree) { tr.rename("Planted/dir", "Music") },
			do: func(d *Disk, c Checked, _ *plantedTree) error {
				_, err := d.MakeUserFolder("Music/new", 0o755, uid, gid, like, c)
				return err
			},
			kept: func(t *testing.T, tr *plantedTree) { tr.absent(t, "Music/new") },
		},
		{
			name: "a symbolic link made, in another folder", checked: []string{"Films"},
			change: func(tr *plantedTree) { tr.swapIn("dir", "Films") },
			do: func(d *Disk, c Checked, _ *plantedTree) error {
				_, err := d.MakeUserSymlink("Films/new", "e01", uid, gid, like, c)
				return err
			},
			kept: func(t *testing.T, tr *plantedTree) { tr.absent(t, "Films/new", "Films.old/new") },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := newPlantedTree(t)
			c := tr.pin(tc.checked...)
			var fail func(string, string) error
			if tc.call == "" {
				tc.change(tr)
			} else {
				fail = firesAt(tc.call, tc.at, func() { tc.change(tr) })
			}
			err := tc.do(openAt(t, tr.mount, fail), c, tr)
			if !errors.Is(err, ErrChanged) || errors.Is(err, ErrDiskLost) {
				t.Errorf("%v, want ErrChanged alone", err)
			}
			tc.kept(t, tr)
		})
	}
}

// What the check found is what an operation acts on, written, linked or given new times since, and a folder the walk
// to a new name makes where the check found none takes it: nothing there was another account's (specs.md §21.2).
func TestUserOperationsTakeWhatTheCheckFound(t *testing.T) {
	uid, gid := uint32(os.Getuid()), uint32(os.Getgid()) //nolint:gosec // an account's number
	like := func(string) (*fsx.Stat, error) { return &fsx.Stat{Mode: 0o755, Uid: uid, Gid: gid}, nil }
	tr := newPlantedTree(t)
	c := tr.pin("Series", "Series/e01", "Series/S01", "Series/latest", "Films", "Music")
	d := openAt(t, tr.mount, nil)
	if err := os.WriteFile(tr.path("Series/e01"), []byte("episode, longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	mode := uint32(0o640)
	if _, err := d.SetUserAttrs("Series/e01", &UserAttrs{Mode: &mode}, c); err != nil {
		t.Errorf("the file written since: %v", err)
	}
	c = tr.pin("Series", "Series/e01", "Series/S01", "Series/latest", "Films", "Music")
	if _, err := d.LinkUser("Series/e01", "Films/e02", tr.key("Series/e01"), like, c); err != nil {
		t.Errorf("a hard link: %v", err)
	}
	if err := d.SetUserXattr("Series/e01", "user.a", []byte("1"), 0, c); err != nil {
		t.Errorf("the file linked since: %v", err)
	}
	if err := d.SetUserXattr("Series/S01", "user.a", []byte("1"), 0, c); err != nil {
		t.Errorf("a folder's attribute: %v", err)
	}
	if _, err := d.SetUserAttrs("Series/latest", &UserAttrs{GID: &gid}, c); err != nil {
		t.Errorf("a symbolic link's group: %v", err)
	}
	w, _, err := d.CreateUserFile("Music/Album/new", 0o644, uid, gid, like, c)
	if err != nil {
		t.Fatalf("a file in folders the walk makes: %v", err)
	}
	_ = w.Close()
	if err := d.RenameUser("Series/S01", "Films/S01", true, tr.key("Series/S01"), like, c); err != nil {
		t.Errorf("a folder renamed: %v", err)
	}
	if err := d.RemoveUser("Series/latest", false, c); err != nil {
		t.Errorf("a symbolic link removed: %v", err)
	}
	tr.present(t, "Films/e02", "Music/Album/new", "Films/S01")
	tr.absent(t, "Series/latest", "Series/S01")
}

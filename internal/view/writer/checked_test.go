package writer

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/ops"
)

// plantedText is what a file of the account that runs the tests holds, 0600, that another account puts at a name of a
// folder it may write: no file the view's check looked at.
const plantedText = "not theirs"

// theirs makes Films/a.mkv and Films another's, as the catalog presents them and as both disks hold them: what another
// may change, write, link, remove and rename, the folder 0777.
func (b *bench) theirs() {
	b.t.Helper()
	b.presentAs(0o644, 0o777, another.UID, another.GID)
	for _, disk := range []string{"t1", "t2"} {
		for _, p := range []struct {
			path string
			mode os.FileMode
		}{{"Films/a.mkv", 0o644}, {"Films", 0o777}} {
			full := filepath.Join(b.mount[disk], "media", p.path)
			if err := os.Lchown(full, int(another.UID), int(another.GID)); err != nil {
				b.t.Fatal(err)
			}
			if err := os.Chmod(full, p.mode); err != nil {
				b.t.Fatal(err)
			}
		}
	}
}

// swapAt runs put once, at the n-th call of fsx on a disk that names name, of the kind kind, or of any with "", before
// that call runs: what another account does on that disk between the view's check of an operation and the operation.
// It gives the calls that named name, of any kind.
func (b *bench) swapAt(disk, kind, name string, n int, put func()) func() []string {
	var mu sync.Mutex
	var calls []string
	counted := 0
	b.machine.setFail(b.mount[disk], func(call, called string) error {
		if called != name {
			return nil
		}
		mu.Lock()
		calls = append(calls, call)
		if kind == "" || call == kind {
			counted++
		}
		now := counted
		mu.Unlock()
		if now == n && (kind == "" || call == kind) {
			put()
		}
		return nil
	})
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), calls...)
	}
}

// An operation of the view acts on what its check looked at, and on nothing another account put at that name since:
// a file of another account, 0600, that it renamed onto the name of a file the caller may change, write, link, remove
// or rename, between the check and the operation, or as the operation opens it, is never changed, written, linked,
// moved or sent to the trash, and the operation fails (specs.md §21.2; scrutineer's finding 9, 2026-12-09). Films/a.mkv
// is presented from t2, its original; at is the call, counted from 1 among those of fsx on t2 that name a.mkv, the
// first of which is the check's look, before which the other file takes the name; with linking, the call that links
// it, which names the new name.
func TestWriterActsOnlyOnWhatItChecked(t *testing.T) {
	for _, tc := range []struct {
		name    string
		at      int
		linking bool
		do      func(b *bench) error
	}{
		{"a mode, at the look before it", 2, false, func(b *bench) error {
			return setattr(b, &ops.UserAttrs{Mode: ptr(uint32(0o4755))}, Asked{Caller: another})
		}},
		{"a mode, as it opens it", 3, false, func(b *bench) error {
			return setattr(b, &ops.UserAttrs{Mode: ptr(uint32(0o4755))}, Asked{Caller: another})
		}},
		{"a size, as it opens it", 3, false, func(b *bench) error {
			return setattr(b, &ops.UserAttrs{Size: ptr(int64(0))}, Asked{Caller: another})
		}},
		{"a group, as it opens it", 3, false, func(b *bench) error {
			return setattr(b, &ops.UserAttrs{GID: ptr(another.GID)}, Asked{Caller: another})
		}},
		{"opened to write", 2, false, func(b *bench) error {
			return closed(b.w.Open(b.t.Context(), "Films/a.mkv", b.lookup("Films/a.mkv"), another))
		}},
		{"an extended attribute, at the look before it", 2, false, func(b *bench) error {
			return b.w.SetXattr(b.t.Context(), "Films/a.mkv", b.lookup("Films/a.mkv"), "user.a", []byte("1"), 0, another)
		}},
		{"an extended attribute, at the look of its disk", 3, false, func(b *bench) error {
			return b.w.SetXattr(b.t.Context(), "Films/a.mkv", b.lookup("Films/a.mkv"), "user.a", []byte("1"), 0, another)
		}},
		{"an extended attribute, as it opens it", 4, false, func(b *bench) error {
			return b.w.SetXattr(b.t.Context(), "Films/a.mkv", b.lookup("Films/a.mkv"), "user.a", []byte("1"), 0, another)
		}},
		{"a hard link, at the look before it", 2, false, func(b *bench) error {
			_, err := b.w.Link(b.t.Context(), "Films/a.mkv", "Films/b.mkv", another)
			return err
		}},
		{"a hard link, as it links it", 1, true, func(b *bench) error {
			_, err := b.w.Link(b.t.Context(), "Films/a.mkv", "Films/b.mkv", another)
			return err
		}},
		{"deleted", 2, false, func(b *bench) error { return b.w.Unlink(b.t.Context(), "Films/a.mkv", another) }},
		{"renamed", 2, false, func(b *bench) error {
			return b.w.Rename(b.t.Context(), "Films/a.mkv", "Films/b.mkv", false, another)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			b.theirs()
			films := filepath.Join(b.mount["t2"], "media", "Films")
			planted, name := filepath.Join(films, "planted.mkv"), filepath.Join(films, "a.mkv")
			mustWrite(t, planted, plantedText)
			if err := os.Chmod(planted, 0o600); err != nil {
				t.Fatal(err)
			}
			kind, at := "", "a.mkv"
			if tc.linking {
				kind, at = "link", "b.mkv"
			}
			calls := b.swapAt("t2", kind, at, tc.at, func() {
				if err := os.Rename(planted, name); err != nil {
					t.Error(err)
				}
			})
			err := tc.do(b)
			if err == nil {
				t.Errorf("done, at the calls %v", calls())
			}
			if !errors.Is(err, ops.ErrChanged) {
				t.Errorf("%v, want ops.ErrChanged, at the calls %v", err, calls())
			}
			untouched(t, name)
			if _, err := os.Lstat(filepath.Join(films, "b.mkv")); err == nil {
				t.Errorf("Films/b.mkv was made, at the calls %v", calls())
			}
			entries, err := catalog.TrashEntries(t.Context(), b.w.db)
			if err != nil || len(entries) != 0 {
				t.Errorf("the trash: %+v, %v", entries, err)
			}
		})
	}
}

// untouched checks that the file at a path is the planted one, as it was planted.
func untouched(t *testing.T, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("the planted file: %v", err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("no stat")
	}
	if info.Mode() != 0o600 || st.Uid != me || st.Gid != myGroup || st.Nlink != 1 {
		t.Errorf("the planted file: %v, owner %d:%d, %d names", info.Mode(), st.Uid, st.Gid, st.Nlink)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != plantedText {
		t.Errorf("the planted file holds %q, %v", data, err)
	}
	if size, err := syscall.Getxattr(path, "user.a", nil); err == nil || size > 0 {
		t.Errorf("the planted file has user.a: %d, %v", size, err)
	}
}

// A name is removed from the folder the check looked at, and from no folder another account put at its name since, its
// own or one it may rename there, that holds a name of the same file: the file, sent to the trash or renamed onto, keeps
// both names, nothing goes to the trash, and the operation fails (specs.md §21.2; scrutineer's finding 9, 2026-12-09).
// The operation acts on the disk setup gives; at is the call, counted from 1 among the folders opened on it that name
// Films, the check's looks first, right before the operation's own look at the name removed.
func TestWriterRemovesOnlyFromTheFolderItChecked(t *testing.T) {
	for _, tc := range []struct {
		name  string
		at    int
		setup func(b *bench) string
		do    func(b *bench) error
	}{
		{"deleted", 2, func(*bench) string { return "t2" }, func(b *bench) error {
			return b.w.Unlink(b.t.Context(), "Films/a.mkv", another)
		}},
		{"renamed onto", 4, func(b *bench) string {
			b.create("Films/b.mkv", "other")
			return b.lookup("Films/b.mkv").Disk
		}, func(b *bench) error {
			return b.w.Rename(b.t.Context(), "Films/b.mkv", "Films/a.mkv", false, another)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// t2 has the most room, so that a new file goes there, where a.mkv is presented from.
			b := newBenchWith(t, "ext4", "", 50, 500)
			b.theirs()
			disk := tc.setup(b)
			media := filepath.Join(b.mount[disk], "media")
			planted := filepath.Join(media, "Planted")
			if err := os.Mkdir(planted, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(filepath.Join(media, "Films", "a.mkv"), filepath.Join(planted, "a.mkv")); err != nil {
				t.Fatal(err)
			}
			calls := b.swapAt(disk, "opendir", "Films", tc.at, func() {
				if err := os.Rename(filepath.Join(media, "Films"), filepath.Join(media, "Films.old")); err != nil {
					t.Error(err)
				}
				if err := os.Rename(planted, filepath.Join(media, "Films")); err != nil {
					t.Error(err)
				}
			})
			err := tc.do(b)
			if !errors.Is(err, ops.ErrChanged) {
				t.Errorf("%v, want ops.ErrChanged, at the calls %v", err, calls())
			}
			for _, folder := range []string{"Films", "Films.old"} {
				if _, err := os.Lstat(filepath.Join(media, folder, "a.mkv")); err != nil {
					t.Errorf("%s/a.mkv: %v, at the calls %v", folder, err, calls())
				}
			}
			entries, err := catalog.TrashEntries(t.Context(), b.w.db)
			if err != nil || len(entries) != 0 {
				t.Errorf("the trash: %+v, %v", entries, err)
			}
		})
	}
}

// A name is made in the folder the check looked at, and in no folder another account put at its name since, its own or
// one it may rename there: the name made in it, a file, a folder or a symbolic link, is never made, and the operation
// fails (specs.md §21.2; scrutineer's finding 9, 2026-12-09). The name is made on t1, where placement.new_files puts
// it; at is the call, counted from 1 among those of fsx on t1 that name Films, the first of which is the check's
// look, before which the other folder takes the name.
func TestWriterMakesOnlyInTheFolderItChecked(t *testing.T) {
	for _, tc := range []struct {
		name string
		at   int
		do   func(b *bench) error
	}{
		{"a file", 2, func(b *bench) error {
			f, _, err := b.w.Create(b.t.Context(), "Films/new", 0o644, another)
			return closed(f, err)
		}},
		{"a folder", 2, func(b *bench) error {
			_, err := b.w.Mkdir(b.t.Context(), "Films/new", 0o755, another)
			return err
		}},
		{"a symbolic link", 2, func(b *bench) error {
			_, err := b.w.Symlink(b.t.Context(), "Films/new", "a.mkv", another)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			b.theirs()
			media := filepath.Join(b.mount["t1"], "media")
			planted := filepath.Join(media, "Planted")
			if err := os.Mkdir(planted, 0o755); err != nil {
				t.Fatal(err)
			}
			calls := b.swapAt("t1", "", "Films", tc.at, func() {
				if err := os.Rename(filepath.Join(media, "Films"), filepath.Join(media, "Films.old")); err != nil {
					t.Error(err)
				}
				if err := os.Rename(planted, filepath.Join(media, "Films")); err != nil {
					t.Error(err)
				}
			})
			err := tc.do(b)
			if !errors.Is(err, ops.ErrChanged) {
				t.Errorf("%v, want ops.ErrChanged, at the calls %v", err, calls())
			}
			for _, folder := range []string{"Films", "Films.old"} {
				if _, err := os.Lstat(filepath.Join(media, folder, "new")); err == nil {
					t.Errorf("%s/new was made, at the calls %v", folder, calls())
				}
			}
			if got := b.journaled(); got != 0 {
				t.Errorf("%d operations of the view left open", got)
			}
		})
	}
}

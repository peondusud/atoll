package fsx

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func put(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func folder(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func within(t *testing.T, what string, do func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- do() }()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: no answer after 10 s", what)
		return nil
	}
}

func TestOnlyAFolderOpensAsOne(t *testing.T) {
	top := t.TempDir()
	put(t, filepath.Join(top, "file"), 1)
	folder(t, filepath.Join(top, "folder"))
	link(t, "folder", filepath.Join(top, "link"))
	if err := unix.Mkfifo(filepath.Join(top, "fifo"), 0o666); err != nil {
		t.Fatal(err)
	}
	dir, err := OpenDir(top)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	for name, opens := range map[string]bool{"folder": true, "file": false, "link": false, "fifo": false, "absent": false} {
		for how, open := range map[string]func() (Dir, error){
			"by its path":   func() (Dir, error) { return OpenDir(filepath.Join(top, name)) },
			"in its folder": func() (Dir, error) { return dir.OpenDir(name) },
		} {
			err := within(t, name, func() error {
				d, err := open()
				if (d != nil) != (err == nil) {
					return fmt.Errorf("a folder %v with the error %w", d, err)
				}
				if err != nil {
					return err
				}
				fd, err := Descriptor(d)
				if err != nil {
					return err
				}
				flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
				if err != nil || flags&unix.FD_CLOEXEC == 0 {
					t.Errorf("%s, %s: open in a program run from here (%v)", name, how, err)
				}
				return d.Close()
			})
			if (err == nil) != opens {
				t.Errorf("%s, %s: %v", name, how, err)
			}
		}
	}
}

func TestADescriptorIsAFoldersOfADisk(t *testing.T) {
	if fd, err := Descriptor(nil); fd != -1 || err == nil {
		t.Errorf("%d, %v", fd, err)
	}
}

func TestACreationTimeIsReadWhereStatxGivesNone(t *testing.T) {
	raw := binary.LittleEndian.AppendUint64(nil, 116444736000000000+15)
	for _, c := range []struct {
		name  string
		st    Stat
		value []byte
		err   error
		birth bool
		fails bool
		asked bool
	}{
		{name: "none by statx, one in the attribute", st: Stat{Ino: 7, Kind: KindFile}, value: raw, birth: true, asked: true},
		{name: "a folder", st: Stat{Ino: 7, Kind: KindDir}, value: raw, birth: true, asked: true},
		{name: "one by statx", st: Stat{Ino: 7, Kind: KindFile, HasBirth: true}, value: raw, birth: true},
		{name: "a symbolic link", st: Stat{Ino: 7, Kind: KindSymlink}, value: raw},
		{name: "no such attribute", st: Stat{Ino: 7, Kind: KindFile}, err: unix.ENODATA, asked: true},
		{name: "a filesystem with none", st: Stat{Ino: 7, Kind: KindFile}, err: unix.ENOTSUP, asked: true},
		{name: "a value of another length", st: Stat{Ino: 7, Kind: KindFile}, value: raw[:4], asked: true},
		{name: "a disk that fails", st: Stat{Ino: 7, Kind: KindFile}, err: unix.EIO, fails: true, asked: true},
	} {
		asked := false
		got, err := withCreation(&c.st, "x", func(attr string, value []byte) (int, error) {
			asked = attr == "system.ntfs_crtime"
			return copy(value, c.value), c.err
		})
		if (err != nil) != c.fails || c.fails && !errors.Is(err, c.err) || asked != c.asked {
			t.Errorf("%s: %v, asked %v", c.name, err, asked)
		}
		if err == nil && (got.HasBirth != c.birth || got.Ino != 7 || c.asked && c.birth && got.Birth != Time{Nsec: 1500}) {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
	proc, err := OpenDir("/proc")
	if err != nil {
		t.Skip(err)
	}
	defer func() { _ = proc.Close() }()
	if st, err := proc.Stat("version"); err != nil || st.Kind != KindFile || st.Ino == 0 {
		t.Errorf("a file of a filesystem with no creation time: %+v, %v", st, err)
	}
}

func TestATargetLongerThanTheFirstReadIsReadWhole(t *testing.T) {
	for _, size := range []int{0, 1, 4095, 4096, 4097, 8192, 20000} {
		target := bytes.Repeat([]byte("ab"), size)[:size]
		reads := 0
		got, err := readWhole(func(buf []byte) (int, error) {
			if reads++; reads > 9 {
				return 0, errors.New("read for good")
			}
			return copy(buf, target), nil
		})
		if err != nil || !bytes.Equal(got, target) {
			t.Errorf("%d bytes: %d read, %v", size, len(got), err)
		}
	}
	if _, err := readWhole(func([]byte) (int, error) { return 0, unix.EIO }); !errors.Is(err, unix.EIO) {
		t.Errorf("a disk that fails: %v", err)
	}
}

func TestSpaceIsInBytes(t *testing.T) {
	var st unix.Statfs_t
	top := t.TempDir()
	if err := unix.Statfs(top, &st); err != nil {
		t.Fatal(err)
	}
	capacity, free, err := Space(top)
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(st.Blocks) * st.Bsize; capacity != want {
		t.Errorf("%d bytes, want %d", capacity, want)
	}
	if want := int64(st.Bavail) * st.Bsize; want > 0 && (free < want/2 || free > want*2) {
		t.Errorf("%d bytes free, want about %d", free, want)
	}
}

func TestSizesAddUpOnceAFile(t *testing.T) {
	top := t.TempDir()
	put(t, filepath.Join(top, "a"), 3)
	put(t, filepath.Join(top, "b"), 5)
	put(t, filepath.Join(folder(t, filepath.Join(top, "below")), "c"), 7)
	if err := os.Link(filepath.Join(top, "b"), filepath.Join(top, "below", "b too")); err != nil {
		t.Fatal(err)
	}
	dir, err := OpenDir(top)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	if got, err := SumSizes(dir); err != nil || got != 15 {
		t.Errorf("%d bytes, %v", got, err)
	}
}

func TestAUniqueMountIDIsTheKernelsOwn(t *testing.T) {
	var st unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, "/", unix.AT_SYMLINK_NOFOLLOW, unix.STATX_MNT_ID_UNIQUE, &st); err != nil {
		t.Fatal(err)
	}
	has := st.Mask&unix.STATX_MNT_ID_UNIQUE != 0
	if id, ok, err := UniqueMountID("/"); err != nil || ok != has || has && id != st.Mnt_id || !has && id != 0 {
		t.Errorf("%d, %v, %v; the kernel has one: %v", id, ok, err, has)
	}
}

func TestOnlyABlockDeviceIsOne(t *testing.T) {
	for mode, want := range map[uint32]bool{unix.S_IFBLK | 0o660: true, unix.S_IFCHR | 0o660: false, unix.S_IFREG | 0o644: false, unix.S_IFDIR: false, 0: false} {
		if isBlockDevice(mode) != want {
			t.Errorf("%o: %v", mode, !want)
		}
	}
}

func TestAWholeDiskIsNamedByOneName(t *testing.T) {
	for _, name := range []string{"", ".", "..", "a/b", "/", "../sda"} {
		if dir, err := sysBlockOf(name); err == nil {
			t.Errorf("%q: %s", name, dir)
		}
	}
	if dir, err := sysBlockOf("sda"); err != nil || dir != "/sys/block/sda" {
		t.Errorf("%s, %v", dir, err)
	}
	fifo := filepath.Join(t.TempDir(), "fifo")
	if err := unix.Mkfifo(fifo, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := within(t, "the power mode of a FIFO", func() error { _, err := CheckPowerMode(fifo, time.Second); return err }); err == nil {
		t.Error("a FIFO has a power mode")
	}
}

func TestAFolderOfSecretsIsNamedOnce(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	one, two := folder(t, filepath.Join(top, "one")), folder(t, filepath.Join(top, "two"))
	put(t, filepath.Join(two, "secret"), 1)
	link(t, filepath.Join(two, "secret"), filepath.Join(one, "b"))
	link(t, "b", filepath.Join(one, "a"))
	foldersOf := func(path string) []string {
		t.Helper()
		got, err := SecretFolders(path)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range got {
			out = append(out, f.Path)
		}
		return out
	}
	if got := foldersOf(filepath.Join(one, "a")); !slices.Equal(got, []string{one, two}) {
		t.Errorf("%q", got)
	}
	if got := foldersOf(two + "/."); !slices.Equal(got, []string{top}) {
		t.Errorf("a path that ends with a point: %q", got)
	}
	chain := folder(t, filepath.Join(top, "chain"))
	put(t, filepath.Join(chain, "0"), 1)
	for i := 1; i <= maxLinks+1; i++ {
		link(t, fmt.Sprint(i-1), filepath.Join(chain, fmt.Sprint(i)))
	}
	if got := foldersOf(filepath.Join(chain, fmt.Sprint(maxLinks))); !slices.Equal(got, []string{chain}) {
		t.Errorf("%d links: %q", maxLinks, got)
	}
	if _, err := SecretFolders(filepath.Join(chain, fmt.Sprint(maxLinks+1))); err == nil {
		t.Errorf("%d links: no error", maxLinks+1)
	}
}

func TestDevicesAreFollowedSixteenDeep(t *testing.T) {
	for depth, fails := range map[int]bool{1: false, 16: false, 17: true} {
		top := t.TempDir()
		for i := range depth {
			link(t, folder(t, filepath.Join(top, fmt.Sprint(i+1))), filepath.Join(folder(t, filepath.Join(top, fmt.Sprint(i), "slaves")), "x"))
		}
		if got, err := disksBelow(filepath.Join(top, "0"), 0); (err != nil) != fails || !fails && !slices.Equal(got, []string{fmt.Sprint(depth)}) {
			t.Errorf("%d devices below one another: %q, %v", depth, got, err)
		}
		at := folder(t, filepath.Join(top, "disk"))
		for i := range depth {
			at = folder(t, filepath.Join(at, fmt.Sprint("p", i)))
			put(t, filepath.Join(at, "partition"), 0)
		}
		if got, err := disksBelow(at, 0); (err != nil) != fails || !fails && !slices.Equal(got, []string{"disk"}) {
			t.Errorf("%d partitions of one another: %q, %v", depth, got, err)
		}
	}
}

func TestWhatADiskLivesOnSaysWhyItCannotBeTold(t *testing.T) {
	if _, err := BtrfsDisks("no-such-uuid"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no such btrfs: %v", err)
	}
	tree, want := unix.OpenTree(unix.AT_FDCWD, "/", openTreeClone|unix.O_CLOEXEC)
	if want == nil {
		_ = unix.Close(tree)
		t.Skip("this process may clone a mount")
	}
	if _, err := MountPointImmutable("/proc"); !errors.Is(err, want) || !strings.Contains(err.Error(), "a clone of /") {
		t.Errorf("a clone refused: %v, want %v", err, want)
	}
}

func TestWhatAnErrorOfAnOpenSays(t *testing.T) {
	for _, c := range []struct {
		err                error
		noFile, unreadable bool
	}{
		{unix.ELOOP, true, true},
		{ErrNotARegularFile, true, true},
		{unix.ENOTDIR, false, true},
		{unix.EIO, false, false},
	} {
		if err := fmt.Errorf("open: %w", c.err); IsNoFile(err) != c.noFile || IsUnreadableName(err) != c.unreadable {
			t.Errorf("%v: no file %v, unreadable %v", c.err, IsNoFile(err), IsUnreadableName(err))
		}
	}
	for err, want := range map[error]bool{unix.ENOTSUP: true, unix.ERANGE: true, unix.E2BIG: true, unix.EIO: false} {
		if IsXattrRefused(err) != want {
			t.Errorf("%v refused: %v", err, !want)
		}
	}
}

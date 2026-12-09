package fsx

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// TestANonRegularFileIsNeverOpened: what reads, writes or syncs a name of a disk looks at it first, without following
// it, and opens it only when that look finds no FIFO, socket or device node there: one is refused before any open, so
// that no driver's open runs on what a disk holds, and no terminal a node names becomes the controlling terminal of the
// daemon, which has none (scrutineer's finding 12, 2026-12-09). The kernel reports each open of a name to inotify; a
// device node takes CAP_MKNOD to make, and is left out without it.
func TestANonRegularFileIsNeverOpened(t *testing.T) {
	makes := []struct {
		name string
		make func(path string) error
	}{
		{"a FIFO", func(path string) error { return unix.Mkfifo(path, 0o666) }},
		{"a device node", func(path string) error { return unix.Mknod(path, unix.S_IFCHR|0o666, int(unix.Mkdev(1, 3))) }},
	}
	opens := []struct {
		name string
		open func(d Dir) error
	}{
		{"opened to read", func(d Dir) error { _, err := d.OpenFile("node"); return err }},
		{"opened to write", func(d Dir) error { _, err := d.OpenWritable("node"); return err }},
		{"synced", func(d Dir) error { return d.SyncEntry("node") }},
		{"read from its start", func(d Dir) error { _, _, err := ReadStart(d, "node", 512); return err }},
	}
	for _, m := range makes {
		for _, o := range opens {
			t.Run(m.name+" "+o.name, func(t *testing.T) {
				top := t.TempDir()
				err := m.make(filepath.Join(top, "node"))
				switch {
				case errors.Is(err, unix.EPERM):
					t.Skip("this process may not make one")
				case err != nil:
					t.Fatal(err)
				}
				dir, err := OpenDir(top)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = dir.Close() }()
				var got error
				if n := opensOf(t, top, "node", func() { got = o.open(dir) }); n != 0 {
					t.Errorf("opened %d times", n)
				}
				if !errors.Is(got, ErrNotARegularFile) {
					t.Errorf("%v, want ErrNotARegularFile", got)
				}
			})
		}
	}
}

// TestARegularFileIsOpenedOnce: the look before the open adds no open of its own, and a symbolic link or a folder at
// the name is refused by the open as before.
func TestARegularFileIsOpenedOnce(t *testing.T) {
	top := t.TempDir()
	if err := os.WriteFile(filepath.Join(top, "file"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := unix.Symlink("file", filepath.Join(top, "link")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkdir(filepath.Join(top, "folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err := OpenDir(top)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	if n := opensOf(t, top, "file", func() {
		f, err := dir.OpenFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		_ = f.Close()
	}); n != 1 {
		t.Errorf("opened %d times", n)
	}
	if _, err := dir.OpenFile("link"); !errors.Is(err, unix.ELOOP) {
		t.Errorf("a symbolic link: %v, want ELOOP", err)
	}
	if _, err := dir.OpenFile("folder"); !errors.Is(err, ErrNotARegularFile) {
		t.Errorf("a folder: %v, want ErrNotARegularFile", err)
	}
	if err := dir.SyncEntry("folder"); err != nil {
		t.Errorf("a folder synced: %v", err)
	}
	if err := dir.SyncEntry("link"); !errors.Is(err, ErrNotOpened) || !errors.Is(err, unix.ELOOP) {
		t.Errorf("a symbolic link synced: %v, want ErrNotOpened and ELOOP", err)
	}
}

// opensOf counts the opens of a name of a folder the kernel reports to inotify while do runs.
func opensOf(t *testing.T, folder, name string, do func()) int {
	t.Helper()
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(fd) }()
	if _, err := unix.InotifyAddWatch(fd, folder, unix.IN_OPEN); err != nil {
		t.Fatal(err)
	}
	do()
	opens := 0
	buf := make([]byte, 64<<10)
	for {
		n, err := unix.Read(fd, buf)
		switch {
		case errors.Is(err, unix.EAGAIN):
			return opens
		case err != nil:
			t.Fatal(err)
		}
		for off := 0; off+unix.SizeofInotifyEvent <= n; {
			mask := binary.NativeEndian.Uint32(buf[off+4:])
			size := int(binary.NativeEndian.Uint32(buf[off+12:]))
			got := strings.TrimRight(string(buf[off+unix.SizeofInotifyEvent:off+unix.SizeofInotifyEvent+size]), "\x00")
			if mask&unix.IN_OPEN != 0 && got == name {
				opens++
			}
			off += unix.SizeofInotifyEvent + size
		}
	}
}

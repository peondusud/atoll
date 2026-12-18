package view

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// mergerfs's control file is reached only through a handle on the view's mount point opened as a path, no link
// followed, that is a folder at the top of a mount the mount table gives as mergerfs's (specs.md §21.1;
// docs/threat-model.md, G19). Here the mount table says that the mount of / and that of a test's folder are mergerfs's,
// so that the checks of the handle are what tells: / is the top of its mount, the test's folder is below the top of
// its own, a link to / is a link, and a named pipe, which an open to read would wait on for a writer, is no folder.
func TestTheControlFileIsAtTheTopOfAMountOfMergerfsAlone(t *testing.T) {
	dir := t.TempDir()
	var root, below unix.Statx_t
	for path, st := range map[string]*unix.Statx_t{"/": &root, dir: &below} {
		if err := unix.Statx(unix.AT_FDCWD, path, 0, unix.STATX_TYPE|unix.STATX_MNT_ID, st); err != nil {
			t.Fatal(err)
		}
	}
	if below.Attributes_mask&unix.STATX_ATTR_MOUNT_ROOT == 0 || below.Attributes&unix.STATX_ATTR_MOUNT_ROOT != 0 {
		t.Skip("the test's folder is the top of a mount, or the kernel does not say")
	}
	lines := fmt.Sprintf("%d 1 0:50 / / rw - fuse.mergerfs pool rw\n", root.Mnt_id)
	if below.Mnt_id != root.Mnt_id {
		lines += fmt.Sprintf("%d 1 0:51 / /below rw - fuse.mergerfs pool rw\n", below.Mnt_id)
	}
	table := func() ([]byte, error) { return []byte(lines), nil }

	control, release, err := controlFileOf("/", table)
	if err != nil || !strings.HasPrefix(control, "/proc/self/fd/") || !strings.HasSuffix(control, "/.mergerfs") || release == nil {
		t.Fatalf("the top of a mount of mergerfs: %q, %v", control, err)
	}
	release()

	if err := os.Symlink("/", filepath.Join(dir, "pool")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, mount string }{
		{"a folder below the top of a mount of mergerfs", dir},
		{"a link to the top of a mount of mergerfs", filepath.Join(dir, "pool")},
		{"a named pipe", filepath.Join(dir, "pipe")},
	} {
		done := make(chan error, 1)
		go func() {
			control, release, err := controlFileOf(tc.mount, table)
			if err == nil {
				release()
				err = fmt.Errorf("the control file %q", control)
			}
			done <- err
		}()
		select {
		case err := <-done:
			if !errors.Is(err, ErrNoMergerfs) {
				t.Errorf("%s: %v, want no mergerfs", tc.name, err)
			}
		case <-time.After(10 * time.Second):
			// An open that waits on the pipe for a writer: one comes, so that it ends.
			if fd, err := unix.Open(tc.mount, unix.O_WRONLY|unix.O_NONBLOCK, 0); err == nil {
				_ = unix.Close(fd)
			}
			t.Errorf("%s: the open waited, then gave %v", tc.name, <-done)
		}
	}
}

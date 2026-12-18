package view

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// mergerfs's runtime branches are read and written only where the mount table says that the mount at the view's mount
// point is mergerfs's, and through its control file there, never a link (specs.md §21.1; docs/threat-model.md, G19).
// A folder that is no mount of mergerfs, holding a .mergerfs of its own or a link named so, is not mergerfs: nothing is
// read there and nothing written, though what it holds carries the attribute; nor is a link at the mount point.
func TestTheBranchesAreMergerfssAlone(t *testing.T) {
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(elsewhere, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(elsewhere, branchesKey, []byte("/elsewhere=RW"), 0); err != nil {
		if errors.Is(err, unix.ENOTSUP) {
			t.Skip("no user. attributes here")
		}
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		make func(mount string) string
	}{
		{"a file named .mergerfs", func(mount string) string {
			control := filepath.Join(mount, ".mergerfs")
			if err := os.WriteFile(control, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := unix.Setxattr(control, branchesKey, []byte("/here=RW"), 0); err != nil {
				t.Fatal(err)
			}
			return mount
		}},
		{"a link named .mergerfs", func(mount string) string {
			if err := os.Symlink(elsewhere, filepath.Join(mount, ".mergerfs")); err != nil {
				t.Fatal(err)
			}
			return mount
		}},
		{"a link at the mount point", func(mount string) string {
			if err := os.Symlink(filepath.Dir(elsewhere), filepath.Join(mount, "pool")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere, filepath.Join(filepath.Dir(elsewhere), ".mergerfs")); err != nil && !errors.Is(err, os.ErrExist) {
				t.Fatal(err)
			}
			return filepath.Join(mount, "pool")
		}},
	} {
		mount := tc.make(t.TempDir())
		if got, err := ReadBranches(mount); !errors.Is(err, ErrNoMergerfs) {
			t.Errorf("%s: read %q, %v, want no mergerfs", tc.name, got, err)
		}
		if err := WriteBranches(mount, "/written=RW"); !errors.Is(err, ErrNoMergerfs) {
			t.Errorf("%s: written, %v, want no mergerfs", tc.name, err)
		}
	}
	buf := make([]byte, 256)
	n, err := unix.Getxattr(elsewhere, branchesKey, buf)
	if err != nil || string(buf[:n]) != "/elsewhere=RW" {
		t.Errorf("what a link led to holds %q, %v", buf[:n], err)
	}
}

// The mount at the view's mount point is mergerfs's only as the mount table, read by that mount's id, gives it: a
// mount of another type is not, nor one the table holds no line of; a table with a line that cannot be read and none
// of that mount says nothing, and nothing is concluded (isMergerfs; specs.md §21.1; docs/threat-model.md, G19). The
// root, a mount's top wherever the test runs, stands for the mount point.
func TestTheViewsMountIsMergerfsAsTheMountTableGivesIt(t *testing.T) {
	var st unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, "/", 0, unix.STATX_MNT_ID, &st); err != nil || st.Mask&unix.STATX_MNT_ID == 0 {
		t.Skipf("no mount id here: %v", err)
	}
	line := func(id uint64, fsType string) string {
		return fmt.Sprintf("%d 1 0:42 / / rw,relatime shared:1 - %s pool rw", id, fsType)
	}
	for _, tc := range []struct {
		name  string
		table []string
		want  string
	}{
		{"mergerfs's", []string{line(st.Mnt_id+1, "ext4"), line(st.Mnt_id, mergerfsType)}, ""},
		{"another type's", []string{line(st.Mnt_id, "ext4")}, "no mergerfs"},
		{"no line of it", []string{line(st.Mnt_id+1, mergerfsType)}, "no mergerfs"},
		{"no line of it, one unread", []string{line(st.Mnt_id+1, mergerfsType), "not a line"}, "cannot be read"},
	} {
		table := func() ([]byte, error) { return []byte(strings.Join(tc.table, "\n") + "\n"), nil }
		control, release, err := controlFileOf("/", table)
		switch {
		case tc.want == "":
			if err != nil || !strings.HasPrefix(control, "/proc/self/fd/") || !strings.HasSuffix(control, "/.mergerfs") {
				t.Errorf("%s: %q, %v", tc.name, control, err)
			}
		case tc.want == "no mergerfs":
			if !errors.Is(err, ErrNoMergerfs) {
				t.Errorf("%s: %q, %v, want no mergerfs", tc.name, control, err)
			}
		case err == nil || errors.Is(err, ErrNoMergerfs) || !strings.Contains(err.Error(), tc.want):
			t.Errorf("%s: %q, %v, want %q", tc.name, control, err, tc.want)
		}
		if release != nil {
			release()
		}
	}
}

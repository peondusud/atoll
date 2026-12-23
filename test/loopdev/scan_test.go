//go:build loopdev

package loopdev

import (
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// scanBench is one real filesystem, with a catalog beside it.
type scanBench struct {
	*passBench
	v *volume
}

func newScan(t *testing.T, v *volume, at string) *scanBench {
	t.Helper()
	text := fmt.Sprintf("[view]\nmount = %q\n[[disk]]\nid = \"t1\"\nuuid = %q\nmount = %q\nfs = %q\n", filepath.Join(t.TempDir(), "pool"), v.uuid, at, v.fs)
	file, db := newCatalog(t, text)
	return &scanBench{&passBench{t: t, db: db, file: file, configText: text, catalog: filepath.Join(filepath.Dir(file), "catalog.db"), at: at}, v}
}

func (b *scanBench) scanned(full bool) scanDisk {
	b.t.Helper()
	return b.scan(full).Disks[0]
}

func (b *scanBench) one(query string, args ...any) sql.NullInt64 {
	b.t.Helper()
	var n sql.NullInt64
	if err := b.db.QueryRowContext(b.t.Context(), query, args...).Scan(&n); err != nil {
		b.t.Fatal(err)
	}
	return n
}

func mkRoot(t *testing.T, at string, files ...string) {
	t.Helper()
	for _, name := range files {
		full := filepath.Join(at, "media", name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestScanOnEachDriver: a file's times and inode, as each driver gives them (specs.md §7,
// docs/research/file-times.md).
func TestScanOnEachDriver(t *testing.T) {
	needRoot(t)
	for _, tc := range []struct {
		name   string
		fs     fsKind
		driver string
		mkfs   []string
		birth  bool
	}{
		{"ext4", fsExt4, "", nil, true},
		{"ext4, 128-byte inodes", fsExt4, "", []string{"-I", "128"}, false},
		{"xfs", fsXFS, "", nil, true},
		{"btrfs", fsBtrfs, "", nil, true},
		{"ntfs3", fsNTFS, "ntfs3", nil, true},
		{"ntfs", fsNTFS, "ntfs", nil, true},
		{"ntfs-3g", fsNTFS, "ntfs-3g", nil, true},
		{"lowntfs-3g", fsNTFS, "lowntfs-3g", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			needDriver(t, tc.driver)
			v := newVolume(t, tc.fs, tc.mkfs...)
			at := mountPoint(t)
			mountVolume(t, v, tc.driver, at, optionsFor(t, tc.driver)...)
			start := time.Now().Add(-time.Minute).UnixNano()
			mkRoot(t, at, "Films/a.mkv", "b")
			b := newScan(t, v, at)
			r := b.scanned(true)
			if !r.Walked || r.New != 2 || r.Hashed != 2 || r.Folders != 1 {
				t.Fatalf("%+v", r)
			}
			end := time.Now().Add(time.Minute).UnixNano()
			key := []byte("Films/a.mkv")
			birth := b.one("SELECT c.btime_ns FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = ?", key)
			if birth.Valid != tc.birth {
				t.Errorf("creation time: %+v, want it known: %v", birth, tc.birth)
			}
			if tc.birth && (birth.Int64 < start || birth.Int64 > end) {
				t.Errorf("creation time %d, outside %d to %d", birth.Int64, start, end)
			}
			for _, column := range []string{"mtime_ns", "ctime_ns"} {
				got := b.one("SELECT c."+column+" FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = ?", key)
				if !got.Valid || got.Int64 < start || got.Int64 > end {
					t.Errorf("%s: %+v, outside %d to %d", column, got, start, end)
				}
			}
			var st syscall.Stat_t
			if err := syscall.Lstat(filepath.Join(at, "media", "Films/a.mkv"), &st); err != nil {
				t.Fatal(err)
			}
			var fileKey string
			row := b.db.QueryRowContext(t.Context(), "SELECT c.file_key FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = ?", key)
			if err := row.Scan(&fileKey); err != nil {
				t.Fatal(err)
			}
			if fileKey != fmt.Sprintf("%d", st.Ino) {
				t.Errorf("file key %s, inode %d", fileKey, st.Ino)
			}
			if got := b.scanned(false); got.Known != 2 || len(got.Changed) != 0 || got.New != 0 {
				t.Errorf("a scan again, on a disk nothing touched, reports it changed: %+v", got)
			}
			// A touch moves the times, and only the record says so.
			when := time.Unix(1600000000, 0)
			if err := os.Chtimes(filepath.Join(at, "media", "b"), when, when); err != nil {
				t.Fatal(err)
			}
			if got := b.scanned(false); !slices.Equal(got.Changed, []string{"b"}) {
				t.Errorf("changed: %v", got.Changed)
			}
		})
	}
}

// TestCreationTimeOfNtfs3GIsWhatNtfs3Reads: the attribute and statx must agree, or the original
// would depend on the driver.
func TestCreationTimeOfNtfs3GIsWhatNtfs3Reads(t *testing.T) {
	needRoot(t)
	kind := ntfs3Type(t)
	v := newVolume(t, fsNTFS)
	at := mountPoint(t)
	mountVolume(t, v, "ntfs-3g", at)
	mkRoot(t, at, "a")
	attribute := make([]byte, 8)
	if n, err := unix.Lgetxattr(filepath.Join(at, "media", "a"), "system.ntfs_crtime", attribute); err != nil || n != len(attribute) {
		t.Fatalf("no creation time through the attribute: %d bytes, %v", n, err)
	}
	b := newScan(t, v, at)
	b.scanned(false)
	seen := b.text("SELECT c.btime_ns FROM copies c JOIN files f ON f.id = c.file_id WHERE CAST(f.lpath AS TEXT) = 'a' AND c.btime_ns IS NOT NULL")
	if want := strconv.FormatInt((int64(binary.LittleEndian.Uint64(attribute))-116444736000000000)*100, 10); seen != want {
		t.Errorf("the catalog says %s, the attribute %s", seen, want)
	}
	must(t, "umount", at)
	time.Sleep(500 * time.Millisecond)
	mount(t, at, "mount", "-t", kind, "-o", strings.Join(append(ntfs3Options(t), "ro"), ","), v.device)
	var st unix.Statx_t
	mustDo(t, unix.Statx(unix.AT_FDCWD, filepath.Join(at, "media", "a"), unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BTIME, &st))
	if again := strconv.FormatInt(st.Btime.Sec*1e9+int64(st.Btime.Nsec), 10); st.Mask&unix.STATX_BTIME == 0 || again != seen {
		t.Errorf("ntfs-3g gave %s, ntfs3 %s", seen, again)
	}
}

// TestScanStaysOnItsDisk: what is mounted under the root is not entered, and special files are
// recorded, not opened.
func TestScanStaysOnItsDisk(t *testing.T) {
	needRoot(t)
	v := newVolume(t, fsExt4)
	at := mountPoint(t)
	mountVolume(t, v, "", at)
	mkRoot(t, at, "a")
	inner := filepath.Join(at, "media", "inner")
	if err := os.Mkdir(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	mount(t, inner, "mount", "-t", "tmpfs", "tmpfs")
	if err := os.WriteFile(filepath.Join(inner, "not-ours"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(at, "media", "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	name := "\xff.mkv"
	if err := os.WriteFile(filepath.Join(at, "media", name), []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := newScan(t, v, at)
	r := b.scanned(true)
	if !slices.Equal(r.OtherMounts, []string{"inner"}) || r.Files != 2 || r.Hashed != 2 || r.Ignored != 1 {
		t.Errorf("%+v", r)
	}
	if got := b.one("SELECT count(*) FROM files WHERE lpath = ?", []byte("inner/not-ours")); got.Int64 != 0 {
		t.Error("a file of another mount was recorded")
	}
	if got := b.one("SELECT count(*) FROM files WHERE lpath = ? AND lpath_key IS NULL", []byte(name)); got.Int64 != 1 {
		t.Error("a name that is not UTF-8 is not there as it is")
	}
}

// TestScanOfAFailingDisk: dm-error, after the caches are gone. Whatever a check or a walk finds,
// the disk is missing, and no copy is said to be absent (invariant 4).
func TestScanOfAFailingDisk(t *testing.T) {
	needRoot(t)
	if _, err := exec.LookPath("dmsetup"); err != nil {
		lack(t, "no dmsetup")
	}
	for _, tc := range []struct {
		name   string
		fs     fsKind
		driver string
	}{
		{"ext4", fsExt4, ""},
		{"xfs", fsXFS, ""},
		{"ntfs3", fsNTFS, "ntfs3"},
		{"ntfs", fsNTFS, "ntfs"},
		{"ntfs-3g", fsNTFS, "ntfs-3g"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			needDriver(t, tc.driver)
			v := newVolume(t, tc.fs)
			sectors := must(t, "blockdev", "--getsz", v.device)
			name := "atoll-" + strings.NewReplacer("/", "-", " ", "-").Replace(t.Name())
			must(t, "dmsetup", "create", "--noudevsync", "--noudevrules", name, "--table", "0 "+sectors+" linear "+v.device+" 0")
			must(t, "dmsetup", "mknodes")
			t.Cleanup(func() {
				_ = exec.CommandContext(context.Background(), "dmsetup", "remove", "-f", "--noudevsync", name).Run()
			})
			mapped := &volume{fs: v.fs, device: "/dev/mapper/" + name, uuid: v.uuid}
			at := mountPoint(t)
			mountVolume(t, mapped, tc.driver, at, optionsFor(t, tc.driver)...)
			mkRoot(t, at, "a", "sub/b")
			must(t, "sync")
			b := newScan(t, mapped, at)
			if r := b.scanned(false); r.New != 2 {
				t.Fatalf("the first scan: %+v", r)
			}
			swapTable(t, name, "0 "+sectors+" error")
			_ = exec.CommandContext(context.Background(), "sync").Run()
			if err := os.WriteFile("/proc/sys/vm/drop_caches", []byte("3"), 0o644); err != nil {
				t.Fatal(err)
			}
			r := b.scanned(false)
			if r.State != stateMissing || r.Walked {
				t.Errorf("%+v", r)
			}
			if len(r.Absent) != 0 || r.Known != 0 {
				t.Errorf("concluded from a disk that does not answer: %+v", r)
			}
			if got := b.one("SELECT count(*) FROM copies"); got.Int64 != 2 {
				t.Errorf("%d copies", got.Int64)
			}
		})
	}
}

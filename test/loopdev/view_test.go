//go:build loopdev

package loopdev

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/view"
	"github.com/peondusud/atoll/internal/view/fusefs"
)

// TestViewMatchesMergerfs: on each driver, a library replicated on two disks, then mounted by mergerfs from the line
// atoll mergerfs-config prints, and by Atoll's own view from the catalog alone, read only. Both list the same names,
// with the same kind, mode, owner, size, modification time, symlink target and content (specs.md §21.2: "the
// listing matches what mergerfs would show"). Where the copies differ, the view reads the original, the user's copy,
// while mergerfs reads the first branch; and the view writes nothing.
func TestViewMatchesMergerfs(t *testing.T) {
	needRoot(t)
	needMergerfs(t)
	for _, tc := range trashDrivers {
		t.Run(tc.name, func(t *testing.T) {
			options := driverOptions(t, tc.driver)
			v := newVolume(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, v, tc.driver, at, options...)
			b := newPassBenchWith(t, v, at, "[defaults]\nsettle = \"0s\"\n[[rule]]\nlabel = \"partial\"\nfilename = \"*.part\"\naction = \"ignore\"\n")
			write(t, b.keep, "Films/A.mkv", "a film")
			write(t, b.keep, "Series/S01/e01.mkv", "e01")
			write(t, b.at, "Films/B.mkv", "the user's own")
			write(t, b.at, "Music/x.flac", "x")
			write(t, b.at, "Music/y.part", "partial")
			mustDo(t, os.MkdirAll(filepath.Join(b.keep, "media", "Empty"), 0o750))
			mustDo(t, os.Symlink("../Films/A.mkv", filepath.Join(b.at, "media", "Music", "link")))
			b.scan(false)
			catchUp(b)
			b.scan(false)

			line, merged := fstabLine(b)
			mountView(t, line, merged)
			roots := view.NewDiskRoots()
			t.Cleanup(roots.Close)
			for id, top := range map[string]string{"k": b.keep, "v": b.at} {
				dir, err := fsx.OpenDir(filepath.Join(top, "media"))
				mustDo(t, err)
				roots.Set(id, dir)
			}
			own := mountPoint(t)
			mustDo(t, os.MkdirAll(own, 0o755))
			tree := view.NewTree(b.db, roots, view.Owner{UID: uint32(os.Geteuid()), GID: uint32(os.Getegid())}, time.Now().UnixNano())
			m, err := fusefs.Mount(tree, own, nil, viewNumbers(t, b.db))
			mustDo(t, err)
			t.Cleanup(func() { _ = m.Unmount() })

			want, got := described(t, merged), described(t, own)
			if !maps.Equal(got, want) {
				for p := range maps.Keys(want) {
					if got[p] != want[p] {
						t.Errorf("%s: the view %q, mergerfs %q", p, got[p], want[p])
					}
				}
				for p := range maps.Keys(got) {
					if _, ok := want[p]; !ok {
						t.Errorf("%s: the view %q, mergerfs nothing", p, got[p])
					}
				}
			}

			// B.mkv is the user's on v, Atoll's replica on k, the first branch. The replica rots, its times kept: mergerfs
			// reads it, the view reads the original.
			rotted := filepath.Join(b.keep, "media", "Films", "B.mkv")
			info, err := os.Stat(rotted)
			mustDo(t, err)
			mustDo(t, os.WriteFile(rotted, []byte("THE USER'S OWN"), 0o644))
			mustDo(t, os.Chtimes(rotted, info.ModTime(), info.ModTime()))
			time.Sleep(1100 * time.Millisecond) // past the kernel's caches of 1 s
			if data, err := os.ReadFile(filepath.Join(own, "Films", "B.mkv")); err != nil || string(data) != "the user's own" {
				t.Errorf("the view reads %q, %v: not the original", data, err)
			}
			if data, err := os.ReadFile(filepath.Join(merged, "Films", "B.mkv")); err != nil || string(data) != "THE USER'S OWN" {
				t.Errorf("mergerfs reads %q, %v", data, err)
			}

			// Read only: nothing is written through the view.
			for _, err := range []error{
				os.WriteFile(filepath.Join(own, "Films", "C.mkv"), []byte("c"), 0o644),
				os.Remove(filepath.Join(own, "Films", "A.mkv")),
				os.Rename(filepath.Join(own, "Music"), filepath.Join(own, "Sound")),
				os.Mkdir(filepath.Join(own, "New"), 0o755),
			} {
				if !errors.Is(err, syscall.EROFS) {
					t.Errorf("a write through the view: %v, want EROFS", err)
				}
			}
			var st syscall.Statfs_t
			mustDo(t, syscall.Statfs(own, &st))
			if st.Bsize != 4096 || st.Blocks == 0 || st.Namelen != 255 {
				t.Errorf("statfs: %+v", st)
			}

			// A file whose copies a scrub found corrupt, each one, keeps its path in the view, as it does in mergerfs, whose
			// branches still hold it: listed, and read as its disk gives it (specs.md §21.2; the exception of invariant 14).
			for _, q := range []string{
				"UPDATE copies SET state = 'corrupt' WHERE file_id = (SELECT id FROM files WHERE lpath = CAST('Music/x.flac' AS BLOB))",
				"UPDATE files SET state = 'corrupt' WHERE lpath = CAST('Music/x.flac' AS BLOB)",
			} {
				_, err := b.db.ExecContext(t.Context(), q)
				mustDo(t, err)
			}
			time.Sleep(1100 * time.Millisecond) // past the kernel's caches of 1 s
			for _, top := range []string{own, merged} {
				if data, err := os.ReadFile(filepath.Join(top, "Music", "x.flac")); err != nil || string(data) != "x" {
					t.Errorf("%s: a file whose copies are all corrupt reads %q, %v", top, data, err)
				}
			}
			if want, got := described(t, merged), described(t, own); got["Music/x.flac"] == "" || got["Music/x.flac"] != want["Music/x.flac"] {
				t.Errorf("a file whose copies are all corrupt: the view %q, mergerfs %q", got["Music/x.flac"], want["Music/x.flac"])
			}
			// The inode numbers are the catalog's key's, the same at the next mount (specs.md §21.2), and two paths have two.
			numbered := func() map[string]uint64 {
				out := map[string]uint64{}
				for _, p := range []string{"Films", "Films/A.mkv", "Music/x.flac"} {
					var st syscall.Stat_t
					mustDo(t, syscall.Lstat(filepath.Join(own, p), &st))
					out[p] = st.Ino
				}
				return out
			}
			before := numbered()
			mustDo(t, m.Unmount())
			again, err := fusefs.Mount(tree, own, nil, viewNumbers(t, b.db))
			mustDo(t, err)
			t.Cleanup(func() { _ = again.Unmount() })
			if after := numbered(); !maps.Equal(after, before) || before["Films"] == before["Films/A.mkv"] || before["Films/A.mkv"] == before["Music/x.flac"] {
				t.Errorf("the inode numbers of a mount %v, of the next %v", before, after)
			}
			mustDo(t, again.Unmount())
		})
	}
}

// viewNumbers is the inode numbers of the view under the key the pool's catalog holds, as atoll mount reads it.
func viewNumbers(t *testing.T, db *sql.DB) *view.Numbers {
	t.Helper()
	key, err := catalog.ViewNumberKey(t.Context(), db)
	mustDo(t, err)
	numbers, err := view.NewNumbers(key)
	mustDo(t, err)
	return numbers
}

// TestViewBrowsesNoDisk: browsing the view reads the catalog alone (specs.md §21.2, §21.6). Once a disk's device
// answers every read with an error and the page cache is dropped, the whole library still lists, every name with its
// attributes as before; a file presented from the other disk reads; one presented from the failed disk reads from its
// copy in sync on the other, a read under way too, within the call; and one whose only copy is there fails with EIO.
func TestViewBrowsesNoDisk(t *testing.T) {
	needRoot(t)
	for _, tc := range failingDrivers {
		t.Run(tc.name, func(t *testing.T) {
			options := driverOptions(t, tc.driver)
			m := newMapped(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, m.volume, tc.driver, at, options...)
			b := newPassBenchWith(t, m.volume, at, "[defaults]\nsettle = \"0s\"\n")
			write(t, b.keep, "Films/A.mkv", "from k")
			// Past what NTFS keeps in the file's own record, which the driver may still hold once the device fails, and
			// past what the kernel reads ahead of a first byte.
			film := strings.Repeat("v", 1<<20)
			write(t, b.at, "Films/B.mkv", film)
			write(t, b.at, "Series/S01/e01.mkv", "e01")
			b.scan(false)
			catchUp(b)
			b.scan(false)
			// A file whose only copy is on the disk that will fail: found, its replica not made yet.
			write(t, b.at, "Films/C.mkv", strings.Repeat("c", 64<<10))
			b.scan(false)
			roots := view.NewDiskRoots()
			t.Cleanup(roots.Close)
			for id, top := range map[string]string{"k": b.keep, "v": b.at} {
				dir, err := fsx.OpenDir(filepath.Join(top, "media"))
				mustDo(t, err)
				roots.Set(id, dir)
			}
			own := mountPoint(t)
			mustDo(t, os.MkdirAll(own, 0o755))
			tree := view.NewTree(b.db, roots, view.Owner{UID: uint32(os.Geteuid()), GID: uint32(os.Getegid())}, time.Now().UnixNano())
			mounted, err := fusefs.Mount(tree, own, nil, viewNumbers(t, b.db))
			mustDo(t, err)
			t.Cleanup(func() { _ = mounted.Unmount() })
			before := listedOnly(t, own)
			// A program holds B.mkv open, its first byte read from the disk that will fail.
			held, err := os.Open(filepath.Join(own, "Films", "B.mkv"))
			mustDo(t, err)
			t.Cleanup(func() { _ = held.Close() })
			if _, err := held.ReadAt(make([]byte, 1), 0); err != nil {
				t.Fatal(err)
			}

			must(t, "sync")
			m.fail(t)
			mustDo(t, os.WriteFile("/proc/sys/vm/drop_caches", []byte("3"), 0o644))
			time.Sleep(1100 * time.Millisecond) // past the kernel's caches of the view
			if after := listedOnly(t, own); !maps.Equal(after, before) {
				t.Errorf("listed with a disk that fails: %v, before: %v", after, before)
			}
			if data, err := os.ReadFile(filepath.Join(own, "Films", "A.mkv")); err != nil || string(data) != "from k" {
				t.Errorf("a file presented from the disk that answers: %q, %v", data, err)
			}
			// B.mkv is presented from the disk that fails, and its replica is in sync on the other: the read under way falls
			// over to it within the call, and so does an open (specs.md §21.2, "A read that fails falls over").
			part := make([]byte, 64<<10)
			if n, err := held.ReadAt(part, 512<<10); err != nil || n != len(part) || string(part) != film[:len(part)] {
				t.Errorf("a read under way of a file presented from the disk that fails: %d bytes, %v; want its replica's, within the call", n, err)
			}
			if data, err := os.ReadFile(filepath.Join(own, "Films", "B.mkv")); err != nil || string(data) != film {
				t.Errorf("a file presented from the disk that fails, with a copy in sync on the other: %d bytes, %v", len(data), err)
			}
			if _, err := os.ReadFile(filepath.Join(own, "Films", "C.mkv")); !errors.Is(err, syscall.EIO) {
				t.Errorf("a file whose only copy is on the disk that fails: %v, want EIO", err)
			}
			mustDo(t, mounted.Unmount())
			m.heal(t)
		})
	}
}

// listedOnly gives, for each path below root, its kind, mode, owner and size, as a listing finds them, reading no
// file.
func listedOnly(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if err != nil || path == root {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		st, _ := info.Sys().(*syscall.Stat_t)
		size := info.Size()
		if info.IsDir() {
			size = 0
		}
		out[rel] = fmt.Sprintf("%v %d:%d %d %d", info.Mode(), st.Uid, st.Gid, size, info.ModTime().UnixNano())
		return nil
	})
	mustDo(t, err)
	return out
}

// described gives, for each path below root, what it is: its kind, mode and owner, and for a file or a symlink its
// size, its modification time or target, and its content. A folder's size and times are left out: each copy made in
// it moves them on its disk, between the last walk and the mount.
func described(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == root {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		st, _ := info.Sys().(*syscall.Stat_t)
		desc := fmt.Sprintf("%v %d:%d", info.Mode(), st.Uid, st.Gid)
		switch {
		case info.IsDir():
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			desc += fmt.Sprintf(" %d -> %s", info.Size(), target)
		default:
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			desc += fmt.Sprintf(" %d %d %q", info.Size(), info.ModTime().UnixNano(), data)
		}
		out[rel] = desc
		return nil
	})
	mustDo(t, err)
	return out
}

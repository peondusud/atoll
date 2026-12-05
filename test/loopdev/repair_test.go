//go:build loopdev

package loopdev

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/integrity"
	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/names"
)

// physicalAt gives where a byte of a file lies on its device, from the extents filefrag reads (FIEMAP).
func physicalAt(t *testing.T, path string, offset int64) int64 {
	t.Helper()
	must(t, "sync")
	out := must(t, "filefrag", "-v", path)
	block := regexp.MustCompile(`blocks of (\d+) bytes`).FindStringSubmatch(out)
	if block == nil {
		t.Fatalf("filefrag says:\n%s", out)
	}
	size, _ := strconv.ParseInt(block[1], 10, 64)
	want := offset / size
	extent := regexp.MustCompile(`(?m)^\s*\d+:\s+(\d+)\.\.\s*(\d+):\s+(\d+)\.\.\s*\d+:`)
	for _, m := range extent.FindAllStringSubmatch(out, -1) {
		first, _ := strconv.ParseInt(m[1], 10, 64)
		last, _ := strconv.ParseInt(m[2], 10, 64)
		physical, _ := strconv.ParseInt(m[3], 10, 64)
		if want >= first && want <= last {
			return (physical+want-first)*size + offset%size
		}
	}
	t.Fatalf("no extent holds byte %d:\n%s", offset, out)
	return 0
}

// btrfsPhysical gives where a logical address of a btrfs filesystem lies on its one device: FIEMAP gives btrfs's
// logical addresses, which its chunk tree maps to the device. A data chunk of the single profile, which mkfs gives one
// device, has one stripe: the address lies as far into it as into the chunk. btrfs-map-logical found no extent at an
// address inside the file's (btrfs-progs 6.14).
func btrfsPhysical(t *testing.T, device string, logical int64) int64 {
	t.Helper()
	out := must(t, "btrfs", "inspect-internal", "dump-tree", "-t", "chunk", device)
	chunk := regexp.MustCompile(`CHUNK_ITEM (\d+)\)[^\n]*\n\s*length (\d+) [^\n]*type DATA\|single\n(?:[^\n]*\n)*?\s*stripe 0 devid \d+ offset (\d+)`)
	for _, m := range chunk.FindAllStringSubmatch(out, -1) {
		start, _ := strconv.ParseInt(m[1], 10, 64)
		length, _ := strconv.ParseInt(m[2], 10, 64)
		offset, _ := strconv.ParseInt(m[3], 10, 64)
		if logical >= start && logical < start+length {
			return offset + logical - start
		}
	}
	t.Fatalf("no data chunk holds %d:\n%s", logical, out)
	return 0
}

// repairDrivers are the filesystems and drivers a chunk repair runs on. btrfs checks its own data, and answers a
// read of a block that rotted with EIO: on a disk that confirms, that is the chunk's fault, which a repair writes
// over, its trash keeping an empty file for it (specs.md §16, §16.1).
var repairDrivers = []struct {
	name   string
	fs     names.Filesystem
	driver string
}{
	{"ext4", names.Ext4, ""},
	{"xfs", names.XFS, ""},
	{"btrfs", names.Btrfs, ""},
	{"ntfs3", names.NTFS, "ntfs3"},
	{"ntfs", names.NTFS, "ntfs"},
	{"ntfs-3g", names.NTFS, "ntfs-3g"},
	{"lowntfs-3g", names.NTFS, "lowntfs-3g"},
}

// TestRepairOnEachDriver: a chunk that rotted on the device, below the filesystem, of a file whose name takes 255
// bytes, is repaired in place by the scrub, on each filesystem and driver: the file keeps its inode and its time, its
// other chunks are never written, and the chunk it held reaches the trash, in <op>.chunks/<name>/00000001, an empty
// file on btrfs, which cannot read it (specs.md §16.1, §17).
func TestRepairOnEachDriver(t *testing.T) {
	needRoot(t)
	for _, tc := range repairDrivers {
		t.Run(tc.name, func(t *testing.T) {
			options := driverOptions(t, tc.driver)
			v := newVolume(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, v, tc.driver, at, options...)
			b := newPassBenchWith(t, v, at, "")
			name := strings.Repeat("r", 251) + ".mkv"
			data := make([]byte, 2*integrity.ChunkSize+1000)
			for i := range data {
				data[i] = byte(i*7 + i/4096)
			}
			for _, top := range []string{b.keep, at} {
				mustDo(t, os.WriteFile(filepath.Join(top, "media", name), data, 0o644))
			}
			b.scan(true)
			path := filepath.Join(at, "media", name)
			before, err := os.Stat(path)
			mustDo(t, err)

			// The rot: the first byte of the second chunk, on the device, the volume unmounted. ntfs-3g answers no
			// FIEMAP, so ntfs3 reads where it lies.
			unmountWhenFree(t, at)
			look := tc.driver
			if tc.fs == names.NTFS {
				look = "ntfs3"
			}
			mountVolume(t, v, look, at, driverOptions(t, look)...)
			offset := physicalAt(t, path, integrity.ChunkSize)
			unmountWhenFree(t, at)
			if tc.fs == names.Btrfs {
				// Read once the volume is unmounted: its chunk tree is all on the device then.
				offset = btrfsPhysical(t, v.device, offset)
			}
			dev, err := os.OpenFile(v.device, os.O_RDWR, 0)
			mustDo(t, err)
			_, err = dev.WriteAt([]byte{data[integrity.ChunkSize] ^ 0xff}, offset)
			mustDo(t, err)
			mustDo(t, dev.Sync())
			mustDo(t, dev.Close())
			mountVolume(t, v, tc.driver, at, options...)
			dropCaches(t)
			rotten, err := os.ReadFile(path)
			switch {
			case tc.fs == names.Btrfs:
				// Its own checksum refuses the block: nothing of the chunk can be read.
				if !errors.Is(err, syscall.EIO) {
					t.Fatalf("btrfs read the rot: %v", err)
				}
			case err != nil:
				t.Fatal(err)
			case bytes.Equal(rotten, data):
				t.Fatal("the file reads as before: no rot to find")
			}

			// Due now, as a month would make them: verified long ago, by a read begun long after the copy's last change.
			// Never verified, or by a read begun within a second of that change, a copy that differs is another version
			// of its file, a conflict, and no rot (racy-conflict, specs.md §16).
			_, err = b.db.ExecContext(t.Context(), "UPDATE copies SET verified_ns = 1, verify_began_ns = ctime_ns + 3600000000000")
			mustDo(t, err)
			out, err := jobs.Scrub(t.Context(), b.db, b.config, b.machine, jobs.ScrubOptions{Apply: true, Quarantine: true})
			mustDo(t, err)
			i := slices.IndexFunc(out.Disks, func(d jobs.ScrubDisk) bool { return d.ID == "v" })
			if i < 0 || !slices.Equal(out.Disks[i].Corrupt, []string{name}) || !slices.Equal(out.Disks[i].Repaired, []string{name}) || out.Partial {
				t.Fatalf("%+v", out)
			}

			dropCaches(t)
			wantContent(t, at, name, string(data))
			after, err := os.Stat(path)
			mustDo(t, err)
			if after.Sys().(*syscall.Stat_t).Ino != before.Sys().(*syscall.Stat_t).Ino {
				t.Error("the copy is another file")
			}
			if !after.ModTime().Equal(before.ModTime()) {
				t.Errorf("the time moved: %v, was %v", after.ModTime(), before.ModTime())
			}
			entry := b.text("SELECT CAST(trash_path AS TEXT) FROM trash WHERE reason = 'repaired'")
			saved, err := os.ReadFile(filepath.Join(at, "Atoll", "trash", filepath.FromSlash(entry), "00000001"))
			mustDo(t, err)
			switch {
			case tc.fs == names.Btrfs:
				if len(saved) != 0 {
					t.Errorf("%d bytes saved of a chunk that could not be read", len(saved))
				}
			case !bytes.Equal(saved, rotten[integrity.ChunkSize:2*integrity.ChunkSize]):
				t.Error("the chunk saved is not what rotted")
			}
			if parts, err := os.ReadDir(filepath.Join(at, "Atoll", "tmp")); err == nil && len(parts) != 0 {
				t.Errorf("parts left: %v", parts)
			}
			if got := b.text("SELECT state FROM files"); got != "ok" {
				t.Errorf("the file is %s", got)
			}
		})
	}
}

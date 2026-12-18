//go:build loopdev

package loopdev

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/internal/trash"
)

// badExtent maps the 4 KiB at a byte offset of a mapped volume to dm-error, the rest of it read and written as before,
// under a mount that stays live: a disk with one bad sector, which the mount check still confirms, as its superblock
// and its root read. dmsetup takes a table of more than one line from a file.
func (m *mappedVolume) badExtent(t *testing.T, offset int64) {
	t.Helper()
	total, err := strconv.ParseInt(m.sectors, 10, 64)
	mustDo(t, err)
	const n = 8
	start := offset / 512
	if start < 1 || start+n >= total {
		t.Fatalf("no room around sector %d of %d", start, total)
	}
	table := fmt.Sprintf("0 %d linear %s 0\n%d %d error\n%d %d linear %s %d\n", start, m.real, start, n, start+n, total-start-n, m.real, start+n)
	file := filepath.Join(t.TempDir(), "table")
	mustDo(t, os.WriteFile(file, []byte(table), 0o644))
	within(t, 2*time.Minute, "dmsetup", "reload", m.name, file)
	within(t, 2*time.Minute, "dmsetup", "resume", "--noudevsync", "--nolockfs", m.name)
	dropCaches(t)
}

// failsToRead says that a file cannot be read whole, with EIO, as the bad extent makes it.
func failsToRead(t *testing.T, path string) {
	t.Helper()
	if _, err := os.ReadFile(path); !errors.Is(err, syscall.EIO) {
		t.Fatalf("%s reads: %v, want EIO", path, err)
	}
}

// badExtentDrivers are the kernel filesystems whose extents filefrag gives as places on their device: btrfs gives
// places in its own address space, which its chunk tree maps.
var badExtentDrivers = []struct {
	name string
	fs   names.Filesystem
}{
	{"ext4", names.Ext4},
	{"xfs", names.XFS},
}

// TestAScrubOfAChunkThatCannotBeReadOnEachDriver: a chunk of a copy that the device fails to read, the rest of the
// disk as before and the mount live, is the chunk's fault, never the file's absence nor the disk's (invariant 4,
// specs.md §16): the scrub finds the copy corrupt, the disk still online, and moves the copy to the trash, as the other
// copy, read whole first, is healthy; the next pass makes the copy again from that one, elsewhere on the disk. Only
// the fault layer of internal/fsx made a read fail on a disk that confirms before (TODO.md, Tests).
func TestAScrubOfAChunkThatCannotBeReadOnEachDriver(t *testing.T) {
	needRoot(t)
	for _, tc := range badExtentDrivers {
		t.Run(tc.name, func(t *testing.T) {
			m := newMapped(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, m.volume, "", at)
			b := newPassBenchWith(t, m.volume, at, "[defaults]\nsettle = \"0s\"\n[integrity]\nauto_repair = false\n")
			content := threeChunks()
			when := time.Unix(1500000000, 0)
			for _, top := range []string{b.keep, at} {
				writeBytes(t, top, "a.mkv", content, when)
			}
			b.scan(true)
			if got := b.text("SELECT count(*) FROM copies WHERE verified_ns IS NOT NULL"); got != "2" {
				t.Fatalf("verified copies: %s", got)
			}
			path := filepath.Join(at, "media", "a.mkv")
			m.badExtent(t, physicalOffset(t, path))
			failsToRead(t, path)

			// Due now, verified long ago by a read begun long after the copy's last change, as in TestScrubFindsRot.
			_, err := b.db.ExecContext(t.Context(), "UPDATE copies SET verified_ns = 1, verify_began_ns = ctime_ns + 3600000000000")
			mustDo(t, err)
			out, err := jobs.Scrub(t.Context(), b.db, b.config, b.machine, jobs.ScrubOptions{Apply: true, Quarantine: true})
			mustDo(t, err)
			var k, vd *jobs.ScrubDisk
			for i := range out.Disks {
				switch out.Disks[i].ID {
				case "k":
					k = &out.Disks[i]
				case "v":
					vd = &out.Disks[i]
				}
			}
			if k == nil || vd == nil || k.Read != 1 || !slices.Equal(vd.Corrupt, []string{"a.mkv"}) || !slices.Equal(vd.Quarantined, []string{"a.mkv"}) {
				t.Fatalf("%+v", out)
			}
			if got := b.text("SELECT state FROM disks WHERE id = 'v'"); got != "online" {
				t.Errorf("the disk is %s after a chunk failed to read", got)
			}
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Errorf("the corrupt copy is still in media/: %v", err)
			}
			if got := b.text("SELECT reason FROM trash WHERE disk_id = 'v'"); got != "quarantined" {
				t.Errorf("in the trash for %q", got)
			}
			b.settle()
			dropCaches(t)
			again, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(again, content) {
				t.Errorf("made again: %d bytes, %v", len(again), err)
			}
		})
	}
}

// TestACopyFromAChunkThatCannotBeReadOnEachDriver: a copy job whose source has a chunk the device fails to read, the
// rest of the disk as before and the mount live, reads it again past the page cache and, failing again on a disk that
// confirms, takes it for the source's fault (specs.md §14.2, §16; the maintainer, 2026-12-09 and 2026-12-10): the job
// ends as an I/O error, its part gone and nothing at the file's path on the target; the source, of a file with no hash
// yet, is corrupt, and its file with it; its disk stays online.
func TestACopyFromAChunkThatCannotBeReadOnEachDriver(t *testing.T) {
	needRoot(t)
	for _, tc := range badExtentDrivers {
		t.Run(tc.name, func(t *testing.T) {
			m := newMapped(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, m.volume, "", at)
			b := newPassBench(t, m.volume, at)
			data := threeChunks()
			writeBytes(t, at, "big", data, time.Unix(1500000000, 0))
			b.scan(false)
			path := filepath.Join(at, "media", "big")
			m.badExtent(t, physicalOffset(t, path))
			failsToRead(t, path)

			items := b.replicate("big")
			if len(items) != 1 || items[0].Outcome != trash.OutcomeIOError || items[0].Source != "v" {
				t.Fatalf("from a source a chunk of which cannot be read: %+v", items)
			}
			if _, err := os.Lstat(filepath.Join(b.keep, "media", "big")); !os.IsNotExist(err) {
				t.Errorf("a copy at the file's path on the target: %v", err)
			}
			if got := b.text("SELECT c.state || ' ' || f.state FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = 'v'"); got != "corrupt corrupt" {
				t.Errorf("the source and its file: %s, want corrupt corrupt", got)
			}
			if got := b.text("SELECT count(*) FROM copies WHERE disk_id = 'k'"); got != "0" {
				t.Errorf("%s rows on the target", got)
			}
			if got := b.text("SELECT count(*) FROM ops WHERE state = 'planned'"); got != "0" {
				t.Errorf("%s operations left planned", got)
			}
			if got := b.text("SELECT state FROM disks WHERE id = 'v'"); got != "online" {
				t.Errorf("the disk is %s after a chunk failed to read", got)
			}
			parts, err := os.ReadDir(filepath.Join(b.keep, "Atoll", "tmp"))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if len(parts) != 0 {
				t.Errorf("parts left in the target's tmp/: %v", parts)
			}
		})
	}
}

// TestAChangedCopyThatCannotBeReadOnEachDriver: a copy a user changed, to the same size, a chunk of which the device
// then fails to read, the rest of the disk as before and the mount live: nothing can hash it, so it is no modification,
// and its times moved, so it is not corrupt (specs.md §15.4, §16; the maintainer, 2026-12-10). The pass reads the chunk
// once more past the page cache and, failing again on a disk that confirms, calls the file a conflict, every version
// kept: the disk stays online, nothing goes to the trash, the other copy keeps its content, and the next pass reads
// nothing again. Only the fault layer of internal/fsx made the read of a changed copy fail on a disk that confirms
// (TestAChangedCopyThatCannotBeReadIsAConflict, internal/jobs).
func TestAChangedCopyThatCannotBeReadOnEachDriver(t *testing.T) {
	needRoot(t)
	for _, tc := range badExtentDrivers {
		t.Run(tc.name, func(t *testing.T) {
			m := newMapped(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, m.volume, "", at)
			b := newPassBench(t, m.volume, at)
			content := threeChunks()
			when := time.Unix(1500000000, 0)
			for _, top := range []string{b.keep, at} {
				writeBytes(t, top, "a.mkv", content, when)
			}
			b.scan(true)
			edit := slices.Clone(content)
			for i := range edit {
				edit[i] ^= 0xff
			}
			writeBytes(t, at, "a.mkv", edit, when.Add(time.Hour))
			path := filepath.Join(at, "media", "a.mkv")
			m.badExtent(t, physicalOffset(t, path))
			failsToRead(t, path)

			b.machine = &later{Machine: b.machine, by: 11 * time.Minute}
			out := b.pass()
			if !slices.Equal(out.Decisions, []jobs.Decision{{Path: "a.mkv", Kind: "conflict"}}) || len(out.Operations) != 0 || out.Partial || out.FoundCorrupt {
				t.Fatalf("%+v", out)
			}
			if got := b.text("SELECT state FROM disks WHERE id = 'v'"); got != "online" {
				t.Errorf("the disk is %s after a chunk of a changed copy failed to read", got)
			}
			if got := b.text("SELECT state FROM files"); got != "conflict" {
				t.Errorf("the file is %s", got)
			}
			if got := b.text("SELECT group_concat(x, ', ') FROM (SELECT disk_id || ' ' || state || ' ' || (verified_ns IS NOT NULL) AS x FROM copies ORDER BY disk_id)"); got != "k ok 1, v ok 0" {
				t.Errorf("the copies: %s", got)
			}
			if got := b.text("SELECT (SELECT count(*) FROM trash) + (SELECT count(*) FROM events WHERE kind = 'corrupt') + (SELECT count(*) FROM jobs)"); got != "0" {
				t.Errorf("%s entries of the trash, corrupt events and jobs", got)
			}
			if _, err := os.Lstat(path); err != nil {
				t.Errorf("the changed copy: %v", err)
			}
			wantCopy(t, b.keep, "a.mkv", content, when)
			if out := b.pass(); len(out.Decisions)+len(out.Operations) != 0 || out.Partial {
				t.Errorf("then %+v", out)
			}
			if got := b.text("SELECT state FROM disks WHERE id = 'v'"); got != "online" {
				t.Errorf("the disk is %s after the next pass", got)
			}
		})
	}
}

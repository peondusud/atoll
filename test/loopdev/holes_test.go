//go:build loopdev

package loopdev

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/peondusud/atoll/internal/integrity"
	"github.com/peondusud/atoll/internal/jobs"
	"github.com/peondusud/atoll/internal/names"
)

// holeChunk is a chunk of the copy pipeline, as an offset.
const holeChunk = int64(integrity.ChunkSize)

// writeSparse writes a file of size bytes, the pattern of i mod 251 but for its holes, each an offset and a length,
// left unwritten, the file given its size by ftruncate, as a program that seeks past them writes it. It gives the
// content.
func writeSparse(t *testing.T, top, logical string, size int64, holes [][2]int64, when time.Time) []byte {
	t.Helper()
	content := make([]byte, size)
	for i := range content {
		content[i] = byte(i % 251)
	}
	for _, h := range holes {
		clear(content[h[0] : h[0]+h[1]])
	}
	full := filepath.Join(top, "media", logical)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(full, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o640)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var at int64
	for _, h := range holes {
		if _, err := f.WriteAt(content[at:h[0]], at); err != nil {
			t.Fatal(err)
		}
		at = h[0] + h[1]
	}
	if _, err := f.WriteAt(content[at:], at); err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(full, when, when); err != nil {
		t.Fatal(err)
	}
	return content
}

// dataRanges gives the ranges of a file its filesystem holds as data, as lseek's SEEK_DATA and SEEK_HOLE say them.
func dataRanges(t *testing.T, full string) [][2]int64 {
	t.Helper()
	f, err := os.Open(full)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	var out [][2]int64
	for off := int64(0); off < info.Size(); {
		start, err := unix.Seek(int(f.Fd()), off, unix.SEEK_DATA)
		if errors.Is(err, unix.ENXIO) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		end, err := unix.Seek(int(f.Fd()), start, unix.SEEK_HOLE)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, [2]int64{start, end})
		off = end
	}
	return out
}

// noDataIn says whether no range held as data reaches into any of the holes.
func noDataIn(data, holes [][2]int64) bool {
	for _, h := range holes {
		for _, d := range data {
			if d[0] < h[0]+h[1] && d[1] > h[0] {
				return false
			}
		}
	}
	return true
}

// blocksOf gives the bytes a file's blocks take on its disk.
func blocksOf(t *testing.T, full string) int64 {
	t.Helper()
	var st unix.Stat_t
	if err := unix.Stat(full, &st); err != nil {
		t.Fatal(err)
	}
	return st.Blocks * 512
}

// TestACopyKeepsItsHolesOnEachDriver: a file with holes, its second chunk and its last ones, is copied from ext4 to the
// driver's disk, and another from it to ext4, each read back through a cold cache: the same bytes and the same date on
// every driver. The holes are kept on ext4, XFS and btrfs, both ways: the copy to the driver's disk writes none of them,
// and its source there says where its data is, which the copy back to ext4 keeps. NTFS keeps what its driver makes of a
// part written past a hole and given its size by ftruncate, as of the test's own file written past the same holes
// there: the copy takes no more blocks than that file, it holds the holes where that file does, and the copy of that
// file on ext4 keeps each hole its driver reports. Measured on 2026-12-09: ntfs, of Linux 7.1 and later, keeps them
// both ways; ntfs-3g and lowntfs-3g keep them unallocated but report none to SEEK_DATA, so that a copy from them writes
// zeros; ntfs3 allocates them, zeros, in a file it does not hold as sparse (specs.md §14, step 3; scrutineer's finding
// 14, the maintainer's remedy).
func TestACopyKeepsItsHolesOnEachDriver(t *testing.T) {
	needRoot(t)
	for _, tc := range trashDrivers {
		t.Run(tc.name, func(t *testing.T) {
			options := driverOptions(t, tc.driver)
			v := newVolume(t, tc.fs)
			at := mountPoint(t)
			mountVolume(t, v, tc.driver, at, options...)
			b := newPassBench(t, v, at)
			when := time.Unix(1500000000, 0)
			size := 4*holeChunk + 1000
			holes := [][2]int64{{holeChunk, holeChunk}, {3 * holeChunk, holeChunk + 1000}}
			out := writeSparse(t, b.keep, "out.mkv", size, holes, when)
			in := writeSparse(t, at, "in.mkv", size, holes, when)
			b.scan(false)
			items := b.replicate("")
			if len(items) != 2 {
				t.Fatalf("%+v", items)
			}
			for _, item := range items {
				if item.Outcome != jobs.OutcomeReplicated {
					t.Errorf("%+v", item)
				}
			}
			dropCaches(t)
			wantCopy(t, at, "out.mkv", out, when)
			wantCopy(t, b.keep, "in.mkv", in, when)
			emptyTmp(t, at)
			emptyTmp(t, b.keep)
			copied, source, back := filepath.Join(at, "media", "out.mkv"), filepath.Join(at, "media", "in.mkv"), filepath.Join(b.keep, "media", "in.mkv")
			sourceData := dataRanges(t, source)
			kept := noDataIn(sourceData, holes)
			t.Logf("%s: the copy holds %v as data in %d bytes of blocks; its source there %v in %d; the copy of that on ext4 %v in %d",
				tc.name, dataRanges(t, copied), blocksOf(t, copied), sourceData, blocksOf(t, source), dataRanges(t, back), blocksOf(t, back))
			if !kept && tc.fs != names.NTFS {
				t.Fatalf("the source %s holds %v as data: the test writes no holes there", tc.name, sourceData)
			}
			if held := dataRanges(t, copied); kept && !noDataIn(held, holes) {
				t.Errorf("the copy on %s holds %v as data, want holes at %v, as its source there", tc.name, held, holes)
			}
			if held := dataRanges(t, back); kept && !noDataIn(held, holes) {
				t.Errorf("the copy on ext4 of the source on %s holds %v as data, want holes at %v", tc.name, held, holes)
			}
			// The blocks: the copy on the driver's disk takes no more than the test's own file there, the copy on ext4
			// no more than the data its source reports. XFS's speculative preallocation may keep blocks past a write,
			// unwritten, that the ftruncate then takes inside the file, a hole as SEEK_DATA says it: logged there.
			var data int64
			for _, d := range sourceData {
				data += d[1] - d[0]
			}
			for _, f := range []struct {
				full  string
				fs    names.Filesystem
				bound int64
			}{{copied, tc.fs, blocksOf(t, source)}, {back, names.Ext4, data}} {
				got := blocksOf(t, f.full)
				if f.fs == names.XFS {
					t.Logf("%s takes %d bytes of blocks, %d allowed", f.full, got, f.bound)
				} else if got > f.bound+(1<<20) {
					t.Errorf("%s takes %d bytes of blocks, want at most %d", f.full, got, f.bound)
				}
			}
		})
	}
}

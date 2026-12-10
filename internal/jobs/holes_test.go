package jobs

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/peondusud/atoll/internal/integrity"
)

// holeChunk is the size of a chunk of the copy pipeline, as an offset.
const holeChunk = int64(integrity.ChunkSize)

// extent is a range of a file: its offset and its length.
type extent struct{ off, n int64 }

// writeSparse writes a file of size bytes on a disk, the conformance suite's pattern of i mod 251 but for its holes,
// left unwritten so that the filesystem holds them as holes, and for its zeros, written as data. It gives the content.
func (b *bench) writeSparse(id, path string, size int64, holes, zeros []extent) []byte {
	b.t.Helper()
	content := make([]byte, size)
	for i := range content {
		content[i] = byte(i % 251)
	}
	for _, s := range append(append([]extent(nil), holes...), zeros...) {
		clear(content[s.off : s.off+s.n])
	}
	full := filepath.Join(b.dirs[id], "media", path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		b.t.Fatal(err)
	}
	f, err := os.Create(full)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var at int64
	for _, h := range holes {
		if _, err := f.WriteAt(content[at:h.off], at); err != nil {
			b.t.Fatal(err)
		}
		at = h.off + h.n
	}
	if _, err := f.WriteAt(content[at:], at); err != nil {
		b.t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		b.t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		b.t.Fatal(err)
	}
	// A filesystem that keeps no hole, or that makes one of written zeros, would leave the test showing nothing.
	held := dataOf(b.t, full)
	if !holesIn(held, holes) || !dataIn(held, zeros) {
		b.t.Skipf("the test's filesystem holds the file as %v, not with the holes %v and the zeros %v as written", held, holes, zeros)
	}
	return content
}

// dataOf gives the ranges a file holds as data, as lseek's SEEK_DATA and SEEK_HOLE say them.
func dataOf(t *testing.T, full string) []extent {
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
	var out []extent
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
		out = append(out, extent{start, end - start})
		off = end
	}
	return out
}

// holesIn says whether no range held as data reaches into any of the holes.
func holesIn(data, holes []extent) bool {
	for _, h := range holes {
		for _, d := range data {
			if d.off < h.off+h.n && d.off+d.n > h.off {
				return false
			}
		}
	}
	return true
}

// dataIn says whether the ranges held as data cover each of the spans whole.
func dataIn(data, spans []extent) bool {
	for _, s := range spans {
		covered := false
		for _, d := range data {
			covered = covered || (d.off <= s.off && d.off+d.n >= s.off+s.n)
		}
		if !covered {
			return false
		}
	}
	return true
}

// sparsePool is a pool whose t1 holds a file of five chunks and a thousand bytes: chunk 0 data, chunks 1 and 2 a hole,
// chunk 3 zeros written as data, chunk 4 data its first half and a hole its second, and the last thousand bytes a hole,
// which runs on from the one before.
func sparsePool(t *testing.T) (*bench, []byte) {
	t.Helper()
	b := newBench(t, "t1", "t2")
	content := b.writeSparse("t1", "a", 5*holeChunk+1000, []extent{{holeChunk, 2 * holeChunk}, {4*holeChunk + holeChunk/2, holeChunk/2 + 1000}}, []extent{{3 * holeChunk, holeChunk}})
	b.scan(false)
	return b, content
}

// copyHolds checks that t2's copy of a is the content, with each chunk the source holds as a hole whole a hole too,
// and every other chunk data, the zeros written in it among them: a hole only part of a chunk is written as zeros.
func copyHolds(t *testing.T, b *bench, content []byte) {
	t.Helper()
	full := filepath.Join(b.dirs["t2"], "media", "a")
	data, err := os.ReadFile(full)
	if err != nil || !bytes.Equal(data, content) {
		t.Fatalf("the copy differs: %d bytes, %v", len(data), err)
	}
	held := dataOf(t, full)
	if !holesIn(held, []extent{{holeChunk, 2 * holeChunk}, {5 * holeChunk, 1000}}) {
		t.Errorf("the copy holds %v as data: a hole of its source is gone", held)
	}
	if !dataIn(held, []extent{{0, holeChunk}, {3 * holeChunk, 2 * holeChunk}}) {
		t.Errorf("the copy holds only %v as data: a holeChunk of zeros its source holds as data is a hole", held)
	}
}

// A copy keeps the holes of its source, each chunk the source holds as one whole, so that a file of a large size and
// few blocks takes no more room on its replicas than on its own disk, and writes no zeros there: its content is the
// source's all the same, its zeros read back through the hashes as any chunk's (specs.md §14; scrutineer's finding 14,
// the maintainer's remedy of 2026-12-09). It once wrote every hole as zeros, until its disk's min_free.
func TestACopyKeepsTheHolesOfItsSource(t *testing.T) {
	b, content := sparsePool(t)
	// The copy looks where the source's data goes on once past the last look: at chunks 0 and 1, which finds the data
	// of chunk 3, and at chunks 4 and 5. A hole of many chunks takes one look.
	looks := 0
	b.fail[b.dirs["t1"]] = func(call, _ string) error {
		if call == "nextdata" {
			looks++
		}
		return nil
	}
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, OutcomeReplicated)
	copyHolds(t, b, content)
	if looks != 4 {
		t.Errorf("the copy looked for the source's data %d times, want 4", looks)
	}
	want, _ := integrity.NewHasher(integrity.ChunkSize)
	_, _ = want.Write(content)
	sum, _ := want.Sum()
	if got := b.text("SELECT lower(hex(blake3)) FROM files"); got != hexOf(sum[:]) {
		t.Errorf("the file's hash is %s, want %s", got, hexOf(sum[:]))
	}
}

// A file that begins with a hole keeps it too: the copy looks for its data from its first chunk.
func TestACopyKeepsAHoleAtTheStartOfItsSource(t *testing.T) {
	b := newBench(t, "t1", "t2")
	content := b.writeSparse("t1", "a", 2*holeChunk+10, []extent{{0, holeChunk}}, nil)
	b.scan(false)
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, OutcomeReplicated)
	full := filepath.Join(b.dirs["t2"], "media", "a")
	if data, err := os.ReadFile(full); err != nil || !bytes.Equal(data, content) {
		t.Fatalf("the copy differs: %d bytes, %v", len(data), err)
	}
	if held := dataOf(t, full); !holesIn(held, []extent{{0, holeChunk}}) || !dataIn(held, []extent{{holeChunk, holeChunk + 10}}) {
		t.Errorf("the copy holds %v as data, want its first chunk a hole", held)
	}
}

func hexOf(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, 2*len(b))
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&15])
	}
	return string(out)
}

// A part that a crash leaves once copied keeps its holes, which a resume reads back as zeros against the hashes
// recorded, and keeps (specs.md §14).
func TestAResumedPartKeepsItsHoles(t *testing.T) {
	b, content := sparsePool(t)
	b.replicateStopping("a", "copied")
	part := filepath.Join(b.dirs["t2"], "Atoll", "tmp", "1.part")
	if held := dataOf(t, part); !holesIn(held, []extent{{holeChunk, 2 * holeChunk}, {5 * holeChunk, 1000}}) {
		t.Errorf("the part holds %v as data", held)
	}
	reads := 0
	b.fail[b.dirs["t1"]] = func(call, _ string) error {
		if call == "read" {
			reads++
		}
		return nil
	}
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, OutcomeReplicated)
	if reads != 0 {
		t.Errorf("the source was read %d times: the part's holes were not kept as recorded", reads)
	}
	copyHolds(t, b, content)
}

// A part resumed that holds other bytes where its source holds a hole, as one an earlier try or the view left, gets
// zeros written there, the rest of the hole kept; one cut short in a hole gets the rest of it from ftruncate (specs.md
// §14).
func TestAResumedPartGetsZerosWhereItsSourceHasAHole(t *testing.T) {
	for _, cut := range []bool{false, true} {
		b, content := sparsePool(t)
		b.replicateStopping("a", "copied")
		part := filepath.Join(b.dirs["t2"], "Atoll", "tmp", "1.part")
		f, err := os.OpenFile(part, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if cut {
			// Cut short a hundred bytes into the hole of chunks 1 and 2: the hashes of chunk 1 no longer match.
			err = f.Truncate(holeChunk + 100)
		} else {
			_, err = f.WriteAt([]byte("WRONG"), holeChunk+10)
		}
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
		// The part is written only where it differs from the source: the zeros over the other bytes; cut short, the
		// chunks 3 and 4 past its end, its holes before them kept.
		writes := 0
		b.fail[b.dirs["t2"]] = func(call, name string) error {
			if call == "write" && strings.HasSuffix(name, ".part") {
				writes++
			}
			return nil
		}
		items, _ := b.replicate("a", ReplicateOptions{Now: true})
		only(t, items, OutcomeReplicated)
		if want := map[bool]int{false: 1, true: 2}[cut]; writes != want {
			t.Errorf("cut %v: the part was written %d times, want %d", cut, writes, want)
		}
		full := filepath.Join(b.dirs["t2"], "media", "a")
		data, err := os.ReadFile(full)
		if err != nil || !bytes.Equal(data, content) {
			t.Fatalf("cut %v: the copy differs: %d bytes, %v", cut, len(data), err)
		}
		held := dataOf(t, full)
		kept := []extent{{2 * holeChunk, holeChunk}, {5 * holeChunk, 1000}}
		if cut {
			kept = []extent{{holeChunk, 2 * holeChunk}, {5 * holeChunk, 1000}}
		}
		if !holesIn(held, kept) {
			t.Errorf("cut %v: the copy holds %v as data, want holes at %v", cut, held, kept)
		}
		if !cut && !dataIn(held, []extent{{holeChunk, holeChunk}}) {
			t.Errorf("the copy holds %v as data: the other bytes there were not written over", held)
		}
	}
}

// A hole the copy keeps counts as written for min_free, as a filesystem may write its zeros, NTFS for a file it does
// not hold as sparse, and as the copy's placement counted the file's whole size: a file of three chunks, a hole past
// its first, with room for one and a half past min_free, stops before its ftruncate, no-room, its part gone; with
// room for its whole size and a MiB, it is made (specs.md §14; conformance/models/README.md, flaw 12).
func TestTheHoleAtTheEndOfACopyCountsForMinFree(t *testing.T) {
	b := newBench(t, "t1", "t2")
	content := b.writeSparse("t1", "a", 3*holeChunk, []extent{{holeChunk, 2 * holeChunk}}, nil)
	b.scan(false)
	b.spaces = map[string][2]int64{}
	mount := b.dirs["t2"]
	b.at["journaled"] = func() { b.spaces[mount] = [2]int64{100 << 20, 5<<20 + 6<<20} }
	truncates := 0
	b.fail[mount] = func(call, _ string) error {
		if call == "truncate" {
			truncates++
		}
		return nil
	}
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, OutcomeNoRoom)
	if truncates != 0 || b.exists("t2", "media/a") || b.partsOf("t2") != 0 {
		t.Errorf("%d truncates, the copy there %v, %d parts", truncates, b.exists("t2", "media/a"), b.partsOf("t2"))
	}
	// 13 MiB past min_free, as the disk says it all the copy long: the 4 MiB written, then the 8 MiB of the hole.
	b.spaces[mount] = [2]int64{100 << 20, 5<<20 + 13<<20}
	items, _ = b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, OutcomeReplicated)
	full := filepath.Join(mount, "media", "a")
	if data, err := os.ReadFile(full); err != nil || !bytes.Equal(data, content) {
		t.Fatalf("the copy differs: %d bytes, %v", len(data), err)
	}
	if held := dataOf(t, full); !holesIn(held, []extent{{holeChunk, 2 * holeChunk}}) {
		t.Errorf("the copy holds %v as data", held)
	}
}

// A part resumed that holds the whole file already takes no room more: its ftruncate grows nothing, and the copy is
// made on a disk a user's own file took past min_free since (specs.md §14).
func TestAResumedPartThatHoldsItAllNeedsNoRoom(t *testing.T) {
	b, content := sparsePool(t)
	b.replicateStopping("a", "copied")
	b.spaces = map[string][2]int64{}
	mount := b.dirs["t2"]
	b.at["journaled"] = func() { b.spaces[mount] = [2]int64{100 << 20, 1 << 20} }
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, OutcomeReplicated)
	copyHolds(t, b, content)
}

// The ftruncate that gives a part its size past a hole at its end is a write: ENOSPC there is no room, the part gone
// and the job queued again, and any other failure the disk's (specs.md §14, invariant 4).
func TestTheFtruncatePastAHoleFails(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.writeSparse("t1", "a", 3*holeChunk, []extent{{holeChunk, 2 * holeChunk}}, nil)
	b.scan(false)
	b.fail[b.dirs["t2"]] = func(call, _ string) error {
		if call == "truncate" {
			return syscall.ENOSPC
		}
		return nil
	}
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, OutcomeNoRoom)
	if b.exists("t2", "media/a") || b.partsOf("t2") != 0 {
		t.Errorf("the copy there %v, %d parts", b.exists("t2", "media/a"), b.partsOf("t2"))
	}
	if n := b.count("SELECT count(*) FROM jobs WHERE dst_disk = 't2'"); n != 1 {
		t.Errorf("%d jobs queued again", n)
	}
}

// A copy of a file whose last chunk holds data gives its part no ftruncate: its writes gave it its size.
func TestACopyWithNoHoleAtItsEndTakesNoFtruncate(t *testing.T) {
	b := replicatePool(t)
	b.fail[b.dirs["t2"]] = func(call, _ string) error {
		if call == "truncate" {
			return syscall.EIO
		}
		return nil
	}
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, OutcomeReplicated)
}

// A source whose holes cannot be looked for fails as one that cannot be read, when its disk does not confirm then: the
// copy waits, and its disk is the one lost (specs.md §14, invariant 4).
func TestASourceWhoseDataCannotBeFoundFailsAsARead(t *testing.T) {
	results := map[string][4]string{}
	for _, call := range []string{"read", "nextdata"} {
		b := replicatePool(t)
		b.fail[b.dirs["t1"]] = func(c, name string) error {
			if c == call && name == "a" {
				b.unread[b.dirs["t1"]] = true
				return syscall.EIO
			}
			return nil
		}
		items, _ := b.replicate("a", ReplicateOptions{Now: true})
		if len(items) != 1 {
			t.Fatalf("%s: %+v", call, items)
		}
		results[call] = [4]string{items[0].Outcome, b.text("SELECT state FROM disks WHERE id = 't1'"),
			b.text("SELECT count(*) FROM copies WHERE disk_id = 't2' AND state = 'ok'"), b.text("SELECT coalesce(group_concat(state), '') FROM jobs")}
	}
	if want := [4]string{"io-error", "missing", "0", "queued"}; results["nextdata"] != want || results["read"] != want {
		t.Errorf("a failed look for data gives %v, a failed read %v, want %v", results["nextdata"], results["read"], want)
	}
}

// On a disk that still confirms, a look for the source's holes that fails concludes nothing: the source is read as
// data from there, and the copy is made (specs.md §14.2; the maintainer, 2026-12-09). It lost the disk at each run.
func TestASourceWhoseHolesCannotBeLookedForIsReadAsData(t *testing.T) {
	b := replicatePool(t)
	looks := 0
	b.fail[b.dirs["t1"]] = func(c, name string) error {
		if c == "nextdata" && name == "a" {
			looks++
			return syscall.EIO
		}
		return nil
	}
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, OutcomeReplicated)
	if got := b.text("SELECT state FROM disks WHERE id = 't1'"); got != "online" {
		t.Errorf("the source's disk is %s", got)
	}
	if got := b.read("t2", "a"); got != "content" {
		t.Errorf("the copy holds %q", got)
	}
	if looks != 1 {
		t.Errorf("the holes were looked for %d times, want once", looks)
	}
}

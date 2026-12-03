package jobs

import (
	"errors"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/integrity"
)

// roomFor gives a pool whose copy of a, of size bytes, to t2 finds, once journaled, the free space given there, the
// disk's word all the copy long, on a disk of capacity bytes whose min_free is 5 % of it.
func roomFor(t *testing.T, size int, capacity, free int64) *bench {
	t.Helper()
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", strings.Repeat("x", size))
	b.scan(false)
	b.now += settleNS
	if b.spaces == nil {
		b.spaces = map[string][2]int64{}
	}
	mount := b.dirs["t2"]
	b.at["journaled"] = func() { b.spaces[mount] = [2]int64{capacity, free} }
	return b
}

// A copy that leaves its disk exactly at min_free is made; one byte more, and it stops, no-room (specs.md §14).
func TestACopyKeepsMinFreeToTheByte(t *testing.T) {
	// min_free is 50 of 1000: 57 free takes the 7 bytes of a, 56 does not.
	b := roomFor(t, 7, 1000, 57)
	if got := outcomeOf(b.pass(), KindReplicate, "a"); got != OutcomeReplicated {
		t.Errorf("to the byte: %q", got)
	}
	if n := b.count("SELECT count(*) FROM events WHERE kind = 'xattr-kept'"); n != 0 {
		t.Errorf("%d events of attributes kept, for a copy that has none", n)
	}
	b = roomFor(t, 7, 1000, 56)
	if got := outcomeOf(b.pass(), KindReplicate, "a"); got != OutcomeNoRoom {
		t.Errorf("a byte short: %q", got)
	}
}

// A copy counts each chunk it wrote on a disk that does not count them yet, chunk after chunk: two chunks into room for
// two are made, three are not (specs.md §14; conformance/models/README.md, flaw 12).
func TestACopyCountsEachChunkItWrote(t *testing.T) {
	const mib = int64(1) << 20
	free := 5*mib + 2*integrity.ChunkSize
	b := roomFor(t, 2*integrity.ChunkSize, 100*mib, free)
	if got := outcomeOf(b.pass(), KindReplicate, "a"); got != OutcomeReplicated {
		t.Errorf("two chunks: %q", got)
	}
	b = roomFor(t, 3*integrity.ChunkSize, 100*mib, free)
	if got := outcomeOf(b.pass(), KindReplicate, "a"); got != OutcomeNoRoom {
		t.Errorf("three chunks: %q", got)
	}
}

// A part of the view resumed below min_free is still compared and rewritten where it differs: a write within what the
// part holds takes no room (specs.md §14).
func TestAPartRewrittenWithinItselfTakesNoRoom(t *testing.T) {
	b, w := parallelPool(t, "")
	writeThroughView(b, w, "new.mkv", "a new film")
	b.write("t1", "new.mkv", "A new film")
	mount := b.dirs["t2"]
	b.at["journaled"] = func() { b.spaces[mount] = [2]int64{1 << 30, 1 << 20} }
	out := b.pass()
	if got := outcomeOf(out, KindReplicate, "new.mkv"); got != OutcomeReplicated {
		t.Fatalf("the copy: %q, %+v", got, out.Operations)
	}
	if got := b.read("t2", "new.mkv"); got != "A new film" {
		t.Errorf("the replica holds %q", got)
	}
}

// A copy longer than two commits of chunk hashes records each chunk at its index: the file takes them all, and the
// copy reads back as written (specs.md §14, §16).
func TestALongCopyRecordsEachChunkAtItsIndex(t *testing.T) {
	b := newBench(t, "t1", "t2")
	chunks := 2*chunksPerCommit + 1
	data := strings.Repeat("y", chunks*integrity.ChunkSize)
	b.write("t1", "a", data)
	b.scan(false)
	b.now += settleNS
	if got := outcomeOf(b.pass(), KindReplicate, "a"); got != OutcomeReplicated {
		t.Fatalf("the copy: %q", got)
	}
	if got := b.count("SELECT length(chunks) FROM file_chunks"); got != chunks*integrity.HashSize {
		t.Errorf("the file's chunks take %d bytes", got)
	}
	if b.read("t2", "a") != data {
		t.Error("the copy does not hold the file")
	}
}

// A long copy stopped past its first commit of chunk hashes, as by kill -9, with a chunk written that no hash records
// yet, resumes from what its hashes record: the next pass makes the copy (specs.md §14.2).
func TestALongCopyStoppedPastItsFirstCommitResumes(t *testing.T) {
	b := newBench(t, "t1", "t2")
	data := strings.Repeat("z", (chunksPerCommit+2)*integrity.ChunkSize)
	b.write("t1", "a", data)
	b.scan(false)
	b.now += settleNS
	stop := errors.New("stopped")
	writes := 0
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call == "write" && strings.HasSuffix(name, ".part") {
			if writes++; writes == chunksPerCommit+2 {
				panic(stop) //nolint:forbidigo // what stands for kill -9
			}
		}
		return nil
	}
	func() {
		defer func() {
			if err, ok := recover().(error); !ok || !errors.Is(err, stop) {
				t.Fatalf("it did not stop: %v", err)
			}
		}()
		b.pass()
	}()
	b.fail[b.dirs["t2"]] = nil
	if got := b.count("SELECT count(*) FROM job_chunks"); got != chunksPerCommit {
		t.Fatalf("%d chunks recorded, want the first commit's", got)
	}
	b.now += settleNS
	if got := outcomeOf(b.pass(), KindReplicate, "a"); got != OutcomeReplicated {
		t.Fatalf("resumed: %q", got)
	}
	if b.read("t2", "a") != data {
		t.Error("the copy does not hold the file")
	}
}

// A copy of a whole number of chunks records that many: none for the end of the file (specs.md §16).
func TestACopyOfWholeChunksRecordsNoMore(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", strings.Repeat("w", integrity.ChunkSize))
	b.scan(false)
	b.now += settleNS
	if got := outcomeOf(b.pass(), KindReplicate, "a"); got != OutcomeReplicated {
		t.Fatalf("the copy: %q", got)
	}
	if got := b.count("SELECT length(chunks) FROM file_chunks"); got != integrity.HashSize {
		t.Errorf("the file's chunks take %d bytes, want one chunk's", got)
	}
}

package jobs

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/trash"
)

// A file that is one hole, its size and no data, is copied as one: the copy holds no data either, its size from the
// ftruncate at the end, and reads as the same zeros, its chunks' hashes those of zeros (specs.md §14; scrutineer's
// finding 14, the maintainer's remedy of 2026-12-09).
func TestAFileThatIsOneHoleIsCopiedAsOne(t *testing.T) {
	b := newBench(t, "t1", "t2")
	size := 2*holeChunk + 1000
	content := b.writeSparse("t1", "a", size, []extent{{0, size}}, nil)
	b.scan(false)
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, OutcomeReplicated)
	full := filepath.Join(b.dirs["t2"], "media", "a")
	data, err := os.ReadFile(full)
	if err != nil || !bytes.Equal(data, content) {
		t.Fatalf("the copy differs: %d bytes, %v", len(data), err)
	}
	if held := dataOf(t, full); !holesIn(held, []extent{{0, size}}) {
		t.Errorf("the copy holds %v as data, where its source holds none", held)
	}
}

// A chunk the source's filesystem calls a hole is one only if it reads as zeros: one that calls its data a hole, as
// OpenZFS did for data not yet written out (2023), has that data copied all the same, never zeros in its place.
func TestAHoleThatReadsAsDataIsCopiedAsData(t *testing.T) {
	b, content := copyPool(t)
	looks := 0
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		if call == "nextdata" && name == "a" {
			looks++
			return fsx.ErrNoDataClaimed
		}
		return nil
	}
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, OutcomeReplicated)
	if looks == 0 {
		t.Fatal("the copy never looked for the source's data")
	}
	full := filepath.Join(b.dirs["t2"], "media", "a")
	data, err := os.ReadFile(full)
	if err != nil || !bytes.Equal(data, content) {
		t.Fatalf("the copy differs: %d bytes, %v", len(data), err)
	}
	if held := dataOf(t, full); !dataIn(held, []extent{{0, int64(len(content))}}) {
		t.Errorf("the copy holds only %v as data", held)
	}
}

// A source written into one of its holes while it is copied, past the look that found the hole, changed meanwhile:
// the copy ends as changed, makes no copy at its path, neither with the zeros the hole held nor with what was written
// since, and its job waits to copy the source as it is then.
func TestASourceWrittenIntoAHoleWhileItIsCopiedEndsChanged(t *testing.T) {
	b, _ := sparsePool(t)
	reads := 0
	src := filepath.Join(b.dirs["t1"], "media", "a")
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		if call == "read" && name == "a" {
			reads++
			if reads == 2 { // chunk 1, a hole the look found
				f, err := os.OpenFile(src, os.O_WRONLY, 0)
				if err != nil {
					t.Error(err)
					return nil
				}
				if _, err := f.WriteAt(bytes.Repeat([]byte("written"), 100), holeChunk+10); err != nil {
					t.Error(err)
				}
				_ = f.Close()
			}
		}
		return nil
	}
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, trash.OutcomeChanged)
	if b.exists("t2", "media/a") {
		t.Errorf("t2 holds a copy at a: %q", b.read("t2", "a")[:16])
	}
	if got := b.rows("SELECT state AS x FROM jobs"); got != "queued" {
		t.Errorf("the job: %s", got)
	}
}

package jobs

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/integrity"
	"github.com/peondusud/atoll/internal/trash"
)

// badChunks gives a disk sectors that cannot be read: the chunks given of the files of one name.
func (b *bench) badChunks(id, name string, chunks ...int64) *sectors {
	b.t.Helper()
	sec := &sectors{bad: map[string]map[int64]bool{name: {}}}
	for _, i := range chunks {
		sec.bad[name][i] = true
	}
	b.tops[b.dirs[id]] = func(top fsx.Dir) fsx.Dir { return &badSectors{Dir: top, s: sec} }
	return sec
}

// copyPool is a file of three chunks on t1, in the catalog with no hash yet, for a copy to t2.
func copyPool(t *testing.T) (*bench, []byte) {
	t.Helper()
	b := newBench(t, "t1", "t2")
	content := bytes.Repeat([]byte("0123456789abcdef"), (2*integrity.ChunkSize+100)/16)
	if err := os.WriteFile(filepath.Join(b.dirs["t1"], "media", "a"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	b.scan(false)
	return b, content
}

func (b *bench) rows(query string) string {
	b.t.Helper()
	return b.text("SELECT coalesce(group_concat(x, ', '), '') FROM (" + query + ")")
}

// A chunk of a source that cannot be read is its copy's fault when its disk still confirms, as the scrub finds it
// (specs.md §14.2, §16; the maintainer, 2026-12-09 and 2026-12-10): the chunk is read again past the cache, and the
// copy is corrupt, its file with it, with the event first; the copy to make is dropped with its part, and its job
// goes, for the next plan to choose another source. The copy pipeline took any read error for the disk's: the disk
// was lost for the run with every job left from it or to it, came back at the next mount check, and the same job,
// first in the queue, lost it again, the copy never named.
func TestASourceChunkThatCannotBeReadIsItsCopysFault(t *testing.T) {
	b, _ := copyPool(t)
	sec := b.badChunks("t1", "a", 1)
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, trash.OutcomeIOError)
	if got := b.text("SELECT state FROM disks WHERE id = 't1'"); got != "online" {
		t.Errorf("the source's disk is %s", got)
	}
	if got := b.rows("SELECT disk_id || ' ' || state AS x FROM copies ORDER BY disk_id"); got != "t1 corrupt" {
		t.Errorf("the copies: %s", got)
	}
	if got := b.text("SELECT state FROM files"); got != "corrupt" {
		t.Errorf("the file is %s", got)
	}
	if got := b.rows("SELECT kind || ' ' || level || ' ' || json_extract(data, '$.disk') AS x FROM events WHERE kind IN ('corrupt', 'op-undone') ORDER BY id"); got != "corrupt warning t1" {
		t.Errorf("the events: %s", got)
	}
	if got := b.rows("SELECT kind || ' ' || state AS x FROM ops ORDER BY id"); got != "create undone" {
		t.Errorf("the operations: %s", got)
	}
	if got := b.count("SELECT count(*) FROM jobs"); got != 0 {
		t.Errorf("%d jobs left", got)
	}
	if parts := b.parts("t2"); len(parts) != 0 {
		t.Errorf("tmp/ holds %v", parts)
	}
	if sec.fails != 2 {
		t.Errorf("%d reads failed, want the read and one more past the cache", sec.fails)
	}
	// Nothing reads it again for a copy: a corrupt copy is no source.
	b.replicate("a", ReplicateOptions{Now: true})
	if sec.fails != 2 {
		t.Errorf("the corrupt copy was read again for a copy: %d reads failed", sec.fails)
	}
	if got := b.text("SELECT state FROM disks WHERE id = 't1'"); got != "online" {
		t.Errorf("the source's disk is %s after the next run", got)
	}
}

// A read that fails once and gives the chunk the second time, past the cache, was a bad read, of a cable or a
// controller: the copy is made.
func TestASourceReadThatFailsOnceIsNoCorruption(t *testing.T) {
	b, content := copyPool(t)
	sec := b.badChunks("t1", "a", 1)
	sec.once = true
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, OutcomeReplicated)
	if sec.fails != 1 {
		t.Errorf("%d reads failed", sec.fails)
	}
	if got := b.read("t2", "a"); got != string(content) {
		t.Errorf("the copy holds %d bytes, want the source's %d", len(got), len(content))
	}
	if got := b.rows("SELECT disk_id || ' ' || state AS x FROM copies ORDER BY disk_id"); got != "t1 ok, t2 ok" {
		t.Errorf("the copies: %s", got)
	}
}

// A source's disk that does not confirm after a read failed is lost, as before: nothing is concluded of its copy, and
// the job waits with its part.
func TestASourceReadThatFailsOnADiskThatDoesNotConfirmLosesIt(t *testing.T) {
	b, _ := copyPool(t)
	sec := b.badChunks("t1", "a", 1)
	sec.failed = func() { b.unread[b.dirs["t1"]] = true }
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, trash.OutcomeIOError)
	if got := b.text("SELECT state FROM disks WHERE id = 't1'"); got != "missing" {
		t.Errorf("the source's disk is %s", got)
	}
	if got := b.rows("SELECT disk_id || ' ' || state AS x FROM copies ORDER BY disk_id"); got != "t1 ok, t2 pending" {
		t.Errorf("the copies: %s", got)
	}
	if got := b.count("SELECT count(*) FROM events WHERE kind = 'corrupt'"); got != 0 {
		t.Errorf("%d corrupt events", got)
	}
	if got := b.rows("SELECT state || ' ' || attempts AS x FROM jobs"); got != "queued 1" {
		t.Errorf("the job: %s", got)
	}
	if parts := b.parts("t2"); len(parts) != 1 {
		t.Errorf("tmp/ holds %v, want the part kept", parts)
	}
	if sec.fails != 1 {
		t.Errorf("%d reads failed", sec.fails)
	}
}

// A source that changed since the read that failed is a change, as one found changed once read: the copy is dropped,
// and nothing is said of the copy's content.
func TestASourceThatChangedSinceAReadThatFailedIsAChange(t *testing.T) {
	b, _ := copyPool(t)
	sec := b.badChunks("t1", "a", 1)
	sec.failed = func() { b.write("t1", "a", "saved again") }
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, trash.OutcomeChanged)
	if got := b.rows("SELECT disk_id || ' ' || state AS x FROM copies ORDER BY disk_id"); got != "t1 ok, t2 pending" {
		t.Errorf("the copies: %s", got)
	}
	if got := b.count("SELECT count(*) FROM events WHERE kind = 'corrupt'"); got != 0 {
		t.Errorf("%d corrupt events", got)
	}
	if got := b.text("SELECT state FROM disks WHERE id = 't1'"); got != "online" {
		t.Errorf("the source's disk is %s", got)
	}
}

// A file that has a hash follows the scrub's rule (specs.md §16): a source never verified whose chunk cannot be read
// makes the file a conflict, as nothing says that copy ever held the file's content, and one verified long after its
// last change is corrupt.
func TestASourceChunkThatCannotBeReadOfAFileWithAHash(t *testing.T) {
	for _, tc := range []struct {
		name   string
		arm    string
		file   string
		copies string
		events int
	}{
		{"never verified", "UPDATE copies SET verified_ns = NULL, verify_began_ns = NULL", "conflict", "t1 ok", 0},
		{"verified within a second of its last change", "UPDATE copies SET verify_began_ns = ctime_ns", "conflict", "t1 ok", 0},
		{"verified long after its last change", "UPDATE copies SET verify_began_ns = ctime_ns + 3600000000000", "corrupt", "t1 corrupt", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, _ := copyPool(t)
			b.scan(true)
			b.exec(tc.arm)
			b.badChunks("t1", "a", 2)
			items, _ := b.replicate("a", ReplicateOptions{Now: true})
			only(t, items, trash.OutcomeIOError)
			if got := b.text("SELECT state FROM files"); got != tc.file {
				t.Errorf("the file is %s, want %s", got, tc.file)
			}
			if got := b.rows("SELECT disk_id || ' ' || state AS x FROM copies ORDER BY disk_id"); got != tc.copies {
				t.Errorf("the copies: %s, want %s", got, tc.copies)
			}
			if got := b.count("SELECT count(*) FROM events WHERE kind = 'corrupt'"); got != tc.events {
				t.Errorf("%d corrupt events, want %d", got, tc.events)
			}
			if got := b.text("SELECT state FROM disks WHERE id = 't1'"); got != "online" {
				t.Errorf("the source's disk is %s", got)
			}
			if got := b.count("SELECT count(*) FROM jobs"); got != 0 {
				t.Errorf("%d jobs left", got)
			}
			if parts := b.parts("t2"); len(parts) != 0 {
				t.Errorf("tmp/ holds %v", parts)
			}
		})
	}
}

// A part that cannot be read back, on a target that still confirms, is removed and made again by the next run (specs.md
// §14.2; the maintainer, 2026-12-10): the operation is undone with an event that names the disk, the job stays queued,
// and the disk stays in the run. It was lost, with every job left for it.
func TestAPartThatCannotBeReadBackIsMadeAgain(t *testing.T) {
	b, content := copyPool(t)
	failOn("t2", "readback", syscall.EIO)(b)
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, trash.OutcomeIOError)
	if got := b.text("SELECT state FROM disks WHERE id = 't2'"); got != "online" {
		t.Errorf("the target is %s", got)
	}
	if got := b.rows("SELECT kind || ' ' || state AS x FROM ops ORDER BY id"); got != "create undone" {
		t.Errorf("the operations: %s", got)
	}
	if got := b.rows("SELECT kind || ' ' || level || ' ' || json_extract(data, '$.disk') AS x FROM events WHERE kind IN ('corrupt', 'op-undone') ORDER BY id"); got != "op-undone warning t2" {
		t.Errorf("the events: %s", got)
	}
	if parts := b.parts("t2"); len(parts) != 0 {
		t.Errorf("tmp/ holds %v", parts)
	}
	if got := b.rows("SELECT state || ' ' || attempts AS x FROM jobs"); got != "queued 1" {
		t.Errorf("the job: %s", got)
	}
	if got := b.rows("SELECT disk_id || ' ' || state AS x FROM copies ORDER BY disk_id"); got != "t1 ok, t2 pending" {
		t.Errorf("the copies: %s", got)
	}
	delete(b.fail, b.dirs["t2"])
	items, _ = b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, OutcomeReplicated)
	if got := b.read("t2", "a"); got != string(content) {
		t.Errorf("the copy holds %d bytes, want the source's %d", len(got), len(content))
	}
}

// A target that does not confirm after a read of the part failed is lost, as before: the operation stays planned, for
// the reprise, and the part is kept.
func TestAPartReadThatFailsOnADiskThatDoesNotConfirmLosesIt(t *testing.T) {
	b, _ := copyPool(t)
	b.fail[b.dirs["t2"]] = func(call, _ string) error {
		if call == "readback" {
			b.unread[b.dirs["t2"]] = true
			return syscall.EIO
		}
		return nil
	}
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, trash.OutcomeIOError)
	if got := b.text("SELECT state FROM disks WHERE id = 't2'"); got != "missing" {
		t.Errorf("the target is %s", got)
	}
	if got := b.rows("SELECT kind || ' ' || state AS x FROM ops ORDER BY id"); got != "create planned" {
		t.Errorf("the operations: %s", got)
	}
	if got := b.count("SELECT count(*) FROM events WHERE kind = 'op-undone'"); got != 0 {
		t.Errorf("%d op-undone events", got)
	}
	if parts := b.parts("t2"); len(parts) != 1 {
		t.Errorf("tmp/ holds %v, want the part kept", parts)
	}
}

// A part to resume that cannot be read, on a target that still confirms, is made again too: at the re-read of what it
// holds against the hashes recorded, and where a chunk past them is compared with the source's.
func TestAPartToResumeThatCannotBeReadIsMadeAgain(t *testing.T) {
	for _, tc := range []struct {
		name string
		// keep says how many chunks' hashes the job keeps of those it recorded, so that the read that fails is the
		// re-read of a chunk recorded, or the compare of one that is not.
		keep int
	}{
		{"at the re-read of the chunks recorded", 3},
		{"at the compare with the source", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, content := copyPool(t)
			b.replicateStopping("a", "copied")
			b.exec("DELETE FROM job_chunks WHERE idx >= ?", tc.keep)
			failOn("t2", "readback", syscall.EIO)(b)
			items, _ := b.replicate("a", ReplicateOptions{Now: true})
			only(t, items, trash.OutcomeIOError)
			if got := b.text("SELECT state FROM disks WHERE id = 't2'"); got != "online" {
				t.Errorf("the target is %s", got)
			}
			if parts := b.parts("t2"); len(parts) != 0 {
				t.Errorf("tmp/ holds %v", parts)
			}
			if got := b.rows("SELECT state AS x FROM jobs"); got != "queued" {
				t.Errorf("the job: %s", got)
			}
			if got := b.count("SELECT count(*) FROM events WHERE kind = 'op-undone' AND json_extract(data, '$.disk') = 't2'"); got != 1 {
				t.Errorf("%d op-undone events of the target", got)
			}
			delete(b.fail, b.dirs["t2"])
			items, _ = b.replicate("a", ReplicateOptions{Now: true})
			only(t, items, OutcomeReplicated)
			if got := b.read("t2", "a"); got != string(content) {
				t.Errorf("the copy holds %d bytes, want the source's %d", len(got), len(content))
			}
		})
	}
}

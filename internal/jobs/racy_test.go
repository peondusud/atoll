package jobs

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/integrity"
)

// What each writer of a copy's verified_ns says of when the read that verified it began, at most (copies.verify_began_ns,
// racy-conflict, specs.md §9, §14.2, §15.4, §16.1): a whole scan, its stamp, taken before it reads; a replica, the change
// time its row takes, as the read that verified it came before the rename that gave it; the source of a replica, what
// it had, or its change time when no read had verified it.
func TestEachVerificationSaysWhenItsReadBegan(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "content")
	scanned := strconv.FormatInt(b.now, 10)
	b.scan(true)
	if got := b.text("SELECT verified_ns || ' ' || verify_began_ns FROM copies WHERE disk_id = 't1'"); got != scanned+" "+scanned {
		t.Errorf("scanned: %s, the scan's stamp %s", got, scanned)
	}
	b.now += int64(time.Hour)
	if items, _ := b.replicate("a", ReplicateOptions{Now: true}); len(items) != 1 || items[0].Outcome != OutcomeReplicated {
		t.Fatalf("%+v", items)
	}
	if got := b.text("SELECT (verify_began_ns = ctime_ns) || ' ' || (verified_ns = ?) FROM copies WHERE disk_id = 't2'", b.now); got != "1 1" {
		t.Errorf("the replica: %s", got)
	}
	if got := b.text("SELECT verify_began_ns || ' ' || (verified_ns = ?) FROM copies WHERE disk_id = 't1'", b.now); got != scanned+" 1" {
		t.Errorf("the source: %s, its read began at %s", got, scanned)
	}
}

// A copy a repair wrote is verified by a read that began before the writes that gave it its change time: its row says
// that change time, and a mismatch found in it before a scrub reads it again cannot be told from an edit made within
// the kernel's tick of those writes, which carries the times they gave: a conflict, the edit kept (racy-conflict,
// specs.md §16, §16.1).
func TestARepairedCopyIsRacyUntilAScrubReadsItAgain(t *testing.T) {
	b, data := repairBench(t, "")
	b.rotChunks("t2", "a.mkv", data, 1)
	if t2 := diskOf(b.scrub(ScrubOptions{Apply: true, Quarantine: true}), "t2"); !slices.Equal(t2.Repaired, []string{"a.mkv"}) {
		t.Fatalf("%+v", *t2)
	}
	if got := b.text("SELECT (verify_began_ns = ctime_ns) || ' ' || (verified_ns = ?) FROM copies WHERE disk_id = 't2'", b.now); got != "1 1" {
		t.Fatalf("repaired: %s", got)
	}
	b.now += int64(month)
	edit := bytes.Clone(data)
	edit[2*integrity.ChunkSize] ^= 0xff
	b.write("t2", "a.mkv", string(edit))
	info, err := os.Stat(filepath.Join(b.dirs["t2"], "media", "a.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	st, _ := info.Sys().(*syscall.Stat_t)
	b.exec("UPDATE copies SET mtime_ns = ?1, ctime_ns = ?2, verify_began_ns = ?2 WHERE disk_id = 't2'", info.ModTime().UnixNano(), st.Ctim.Nano())
	if t2 := diskOf(b.scrub(ScrubOptions{Apply: true, Quarantine: true}), "t2"); !slices.Equal(t2.Conflict, []string{"a.mkv"}) || len(t2.Repaired) != 0 || len(t2.Corrupt) != 0 {
		t.Errorf("an edit within the tick of the repair: %+v", *t2)
	}
	if b.read("t2", "a.mkv") != string(edit) {
		t.Error("the edit is not kept")
	}
}

// A modification taken in reads its reference copy after the look that found its times, and verifies it: its row says
// when that read began; the copies refreshed from it are replicas, verified by reads that came before their change
// times (specs.md §15.4).
func TestAModificationSaysWhenItsReadBegan(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(true)
	b.changeAgain("t2", "a", "y")
	b.now = b.ctimeOf("t2", "a") + settleNS
	out := b.pass()
	if !slices.Equal(out.Decisions, []Decision{{Path: "a", Kind: "modified"}}) {
		t.Fatalf("%+v", out)
	}
	if got := b.text("SELECT (verify_began_ns = verified_ns) || ' ' || (verify_began_ns > ctime_ns) FROM copies WHERE disk_id = 't2'"); got != "1 1" {
		t.Errorf("the reference: %s", got)
	}
	if got := b.text("SELECT (verify_began_ns = ctime_ns) || ' ' || state FROM copies WHERE disk_id = 't1'"); got != "1 ok" {
		t.Errorf("the copy refreshed: %s", got)
	}
}

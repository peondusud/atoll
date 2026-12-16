package jobs

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/integrity"
)

// unreadChanged is a pool whose copy on t1 was edited, to the same size, its settle passed, over a sector that cannot
// be read.
func unreadChanged(t *testing.T) (*bench, *sectors) {
	t.Helper()
	b := edited(t)
	return b, b.badChunks("t1", "a", 0)
}

// unreadReference is a file no read hashed yet, on two disks, whose copy on t1 was touched, its settle passed, with a
// sector that cannot be read under its copy on t2, the one a pass compares the touched one with.
func unreadReference(t *testing.T) (*bench, *sectors) {
	t.Helper()
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(false)
	b.touch("t1", "a", touchedNS)
	b.now = b.ctimeOf("t1", "a") + settleNS
	return b, b.badChunks("t2", "a", 0)
}

// copyStates gives each copy's state, and whether a read verified it.
func (b *bench) copyStates() string {
	b.t.Helper()
	return b.rows("SELECT disk_id || ' ' || state || ' ' || (verified_ns IS NOT NULL) AS x FROM copies ORDER BY disk_id")
}

func (b *bench) diskState(id string) string {
	b.t.Helper()
	return b.text("SELECT state FROM disks WHERE id = '" + id + "'")
}

// A changed copy a part of which cannot be read, on a disk that confirms, is no modification, as nothing can hash it,
// and not corrupt, as its times moved (specs.md §15.4, §16; the maintainer, 2026-12-10): the part is read once more,
// past the cache, and its file is a conflict, every version kept. The pass took any read error for the disk's: the
// disk was missing for the pass, with every change on it left undecided, came back at the next mount check, and the
// same read lost it again at each pass, the file never named.
func TestAChangedCopyThatCannotBeReadIsAConflict(t *testing.T) {
	b, sec := unreadChanged(t)
	out := b.pass()
	if !slices.Equal(out.Decisions, []Decision{{Path: "a", Kind: "conflict"}}) || len(out.Operations) != 0 || out.Partial || out.FoundCorrupt {
		t.Fatalf("%+v", out)
	}
	if got := b.diskState("t1"); got != "online" {
		t.Errorf("t1 is %s", got)
	}
	if got := b.text("SELECT state FROM files"); got != "conflict" {
		t.Errorf("the file is %s", got)
	}
	if got := b.copyStates(); got != "t1 ok 0, t2 ok 1" {
		t.Errorf("the copies: %s", got)
	}
	if sec.fails != 2 {
		t.Errorf("%d reads failed, want the read and one more past the cache", sec.fails)
	}
	if got := b.read("t1", "a") + b.read("t2", "a"); got != "yx" {
		t.Errorf("the copies hold %q", got)
	}
	if got := b.count("SELECT count(*) FROM events WHERE kind = 'corrupt'") + b.count("SELECT count(*) FROM jobs"); got != 0 {
		t.Errorf("%d corrupt events and jobs", got)
	}
	// Nothing reads it again: a file in conflict changes nothing, and its disk stays.
	out = b.pass()
	if len(out.Decisions) != 0 || out.Partial || sec.fails != 2 || b.diskState("t1") != "online" {
		t.Errorf("then %+v, %d reads failed, t1 %s", out, sec.fails, b.diskState("t1"))
	}
}

// A read that fails once and gives the part the second time, past the cache, was a bad read, of a cable or a
// controller: the copy is read to its end and decided as any.
func TestAChangedCopyReadThatFailsOnceIsDecidedAsAny(t *testing.T) {
	b, sec := unreadChanged(t)
	sec.once = true
	dropped := 0
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		if call == "dropcache" && name == "a" {
			dropped++
		}
		return nil
	}
	out := b.pass()
	if !slices.Equal(out.Decisions, []Decision{{Path: "a", Kind: "modified"}}) || out.Partial || sec.fails != 1 {
		t.Fatalf("%+v, %d reads failed", out, sec.fails)
	}
	if dropped != 1 {
		t.Errorf("the cache was dropped %d times before the second read", dropped)
	}
	if got := b.text("SELECT state FROM files"); got == "conflict" || b.diskState("t1") != "online" {
		t.Errorf("the file is %s, t1 %s", got, b.diskState("t1"))
	}
}

// A copy of several parts whose read fails once past its first is read again there, where its read had come to, and
// on to its end: the hash its file takes is its content's.
func TestAChangedCopyReadThatFailsOnceGoesOnWhereItWas(t *testing.T) {
	b := newBench(t, "t1", "t2")
	size := (2*integrity.ChunkSize + 100) / 16
	edit := strings.Repeat("fedcba9876543210", size)
	b.write("t1", "a", strings.Repeat("0123456789abcdef", size))
	b.write("t2", "a", strings.Repeat("0123456789abcdef", size))
	b.scan(true)
	b.changeAgain("t1", "a", edit)
	b.now = b.ctimeOf("t1", "a") + settleNS
	sec := b.badChunks("t1", "a", 1)
	sec.once = true
	out := b.pass()
	if !slices.Contains(out.Decisions, Decision{Path: "a", Kind: "modified"}) || out.Partial || sec.fails != 1 {
		t.Fatalf("%+v, %d reads failed", out, sec.fails)
	}
	want, _, err := integrity.HashReader(t.Context(), strings.NewReader(edit))
	if err != nil {
		t.Fatal(err)
	}
	if got := b.text("SELECT hex(blake3) FROM files"); got != fmt.Sprintf("%X", want[:]) {
		t.Errorf("the file's hash is %s, its content's %X", got, want[:])
	}
}

// A disk that does not confirm after the read failed is lost, as before: nothing is concluded of its copy (invariant
// 4), and nothing is read once more.
func TestAChangedCopyReadThatFailsOnADiskThatDoesNotConfirmLosesIt(t *testing.T) {
	b, sec := unreadChanged(t)
	sec.failed = func() { b.unread[b.dirs["t1"]] = true }
	out := b.pass()
	if len(out.Decisions) != 0 || len(out.Operations) != 0 || !out.Partial {
		t.Fatalf("%+v", out)
	}
	if got := b.diskState("t1"); got != "missing" {
		t.Errorf("t1 is %s", got)
	}
	// Its disk away, the file is one copy short; its rows are as they were.
	if got := b.text("SELECT state FROM files") + ": " + b.copyStates(); got != "degraded: t1 ok 1, t2 ok 1" {
		t.Errorf("the file is %s", got)
	}
	if sec.fails != 1 {
		t.Errorf("%d reads failed", sec.fails)
	}
}

// A disk that confirms after the first read and no longer does after the second is lost too: the copy's fault is
// said only on a disk that confirms again.
func TestAChangedCopyReadAgainOnADiskThatNoLongerConfirmsLosesIt(t *testing.T) {
	b, sec := unreadChanged(t)
	sec.failed = func() {
		if sec.fails == 2 {
			b.unread[b.dirs["t1"]] = true
		}
	}
	out := b.pass()
	if len(out.Decisions) != 0 || !out.Partial || b.diskState("t1") != "missing" || sec.fails != 2 {
		t.Fatalf("%+v, t1 %s, %d reads failed", out, b.diskState("t1"), sec.fails)
	}
	if got := b.text("SELECT state FROM files") + ": " + b.copyStates(); got != "degraded: t1 ok 1, t2 ok 1" {
		t.Errorf("the file is %s", got)
	}
}

// A copy that changed again since its read began is still being written: it is not read once more, nothing is
// decided of it, and its disk stays. Its change time alone says so of a change of its mode.
func TestAChangedCopyThatMovedWhenItsReadFailedWaits(t *testing.T) {
	for _, tc := range []struct {
		name  string
		moves func(b *bench)
	}{
		{"written again", func(b *bench) { b.changeAgain("t1", "a", "z") }},
		{"its mode changed", func(b *bench) {
			// A change in the tick of the look taken when the read began is no change to it, as its time says nothing of
			// which came first (flaw 94, the look's time): the chmod comes a tick later.
			pastTick()
			if err := os.Chmod(filepath.Join(b.dirs["t1"], "media", "a"), 0o600); err != nil {
				b.t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, sec := unreadChanged(t)
			sec.failed = func() {
				sec.failed = nil
				tc.moves(b)
			}
			out := b.pass()
			if len(out.Decisions) != 0 || len(out.Operations) != 0 || out.Partial {
				t.Fatalf("%+v", out)
			}
			if got := b.diskState("t1") + ": " + b.text("SELECT state FROM files") + ": " + b.copyStates(); got != "online: ok: t1 ok 1, t2 ok 1" {
				t.Errorf("%s", got)
			}
			if sec.fails != 1 {
				t.Errorf("%d reads failed", sec.fails)
			}
		})
	}
}

// An error that is no I/O error, a look at the file that fails once its read did, and a cache that cannot be dropped
// stop the disk, as each did: none says that the disk is there and the copy at fault.
func TestAChangedCopyReadThatFailsOtherwiseLosesItsDisk(t *testing.T) {
	for _, tc := range []struct {
		name string
		call string
		err  error
	}{
		{"an error that is no I/O error", "read", syscall.EACCES},
		{"a look that fails", "fileinfo", syscall.EIO},
		{"a cache that cannot be dropped", "dropcache", syscall.EIO},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := edited(t)
			sec := &sectors{bad: map[string]map[int64]bool{}}
			armed := tc.call == "read"
			if !armed {
				// The look and the drop that fail are those that follow a read that failed.
				sec = b.badChunks("t1", "a", 0)
				sec.failed = func() { armed = true }
			}
			b.fail[b.dirs["t1"]] = func(call, name string) error {
				if armed && call == tc.call && name == "a" {
					return tc.err
				}
				return nil
			}
			out := b.pass()
			if len(out.Decisions) != 0 || !out.Partial || b.diskState("t1") != "missing" {
				t.Fatalf("%+v, t1 %s", out, b.diskState("t1"))
			}
			if got := b.text("SELECT state FROM files") + ": " + b.copyStates(); got != "degraded: t1 ok 1, t2 ok 1" {
				t.Errorf("the file is %s", got)
			}
			if want := len(sec.bad); sec.fails != want {
				t.Errorf("%d reads failed, want %d", sec.fails, want)
			}
		})
	}
}

// The copy a touched one is compared with, of a file no read hashed yet, a part of which cannot be read on a disk
// that confirms, is corrupt, and its file with it, its event first, as a read for the hashes records it (specs.md
// §15.4, §15.10): nothing but that read says what it holds. Nothing is decided of the touched copy, and a repair
// then finds no healthy copy beside a copy that changed: a conflict, every version kept (specs.md §16.1).
func TestTheCopyToCompareWithThatCannotBeReadIsCorrupt(t *testing.T) {
	b, sec := unreadReference(t)
	out := b.pass()
	if len(out.Decisions) != 0 || len(out.Operations) != 0 || out.Partial || !out.FoundCorrupt {
		t.Fatalf("%+v", out)
	}
	if got := b.diskState("t2"); got != "online" {
		t.Errorf("t2 is %s", got)
	}
	if got := b.text("SELECT state FROM files") + ": " + b.copyStates(); got != "corrupt: t1 ok 0, t2 corrupt 0" {
		t.Errorf("the file is %s", got)
	}
	if got := b.rows("SELECT kind || ' ' || level || ' ' || json_extract(data, '$.disk') AS x FROM events WHERE kind = 'corrupt'"); got != "corrupt warning t2" {
		t.Errorf("the events: %s", got)
	}
	if sec.fails != 2 {
		t.Errorf("%d reads failed, want the read and one more past the cache", sec.fails)
	}
	// A corrupt file changes nothing, and nothing reads its corrupt copy for it.
	out = b.pass()
	if len(out.Decisions) != 0 || out.Partial || sec.fails != 2 || b.diskState("t2") != "online" {
		t.Errorf("then %+v, %d reads failed, t2 %s", out, sec.fails, b.diskState("t2"))
	}
	if sum := b.repair(RepairOptions{Apply: true}); len(sum.Items) != 1 || sum.Items[0].Outcome != OutcomeConflict {
		t.Fatalf("the repair: %+v", sum.Items)
	}
	if got := b.text("SELECT state FROM files") + ": " + b.copyStates(); got != "conflict: t1 ok 0, t2 ok 0" {
		t.Errorf("after the repair the file is %s", got)
	}
}

// The copy to compare with that is found corrupt is its file's original no more: the file is worked out again, and the
// view presents no corrupt copy beside another (specs.md §7; invariant 14).
func TestTheCopyToCompareWithFoundCorruptIsTheOriginalNoMore(t *testing.T) {
	for _, by := range []string{"a pass", "a slice"} {
		t.Run(by, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			b.write("t1", "a", "x")
			b.write("t2", "a", "x")
			b.scan(false)
			if got := b.text("SELECT original_disk FROM files"); got != "t1" {
				t.Fatalf("the original is on %s", got)
			}
			b.touch("t2", "a", touchedNS)
			b.now = b.ctimeOf("t2", "a") + settleNS
			b.badChunks("t1", "a", 0)
			var out *Outcome
			if by == "a slice" {
				later := b.passLater()
				if len(later.ToRead) != 1 || later.FoundCorrupt {
					t.Fatalf("%+v", later)
				}
				out, _ = b.readChanged(later.ToRead, b.now+30_000_000_000)
			} else {
				out = b.pass()
			}
			if !out.FoundCorrupt {
				t.Fatalf("%+v", out)
			}
			if got := b.text("SELECT original_disk FROM files") + ": " + b.copyStates(); got != "t2: t1 corrupt 0, t2 ok 0" {
				t.Errorf("%s", got)
			}
		})
	}
}

// A changed copy that cannot be read is decided before the copy it was to be compared with is read: a conflict
// takes no reference.
func TestAChangedCopyThatCannotBeReadTakesNoReference(t *testing.T) {
	b, ref := unreadReference(t)
	sec := b.badChunks("t1", "a", 0)
	sec.bad["a"][0], ref.bad["a"][0] = true, true
	out := b.pass()
	if !slices.Equal(out.Decisions, []Decision{{Path: "a", Kind: "conflict"}}) || out.Partial {
		t.Fatalf("%+v", out)
	}
	if got := b.text("SELECT state FROM files") + ": " + b.copyStates(); got != "conflict: t1 ok 0, t2 ok 0" {
		t.Errorf("the file is %s", got)
	}
	if sec.fails != 2 || ref.fails != 0 {
		t.Errorf("%d reads of the changed copy failed, and %d of the other", sec.fails, ref.fails)
	}
}

// A slice of the daemon's reads decides the same of a file a pass left it to read (specs.md §15.13).
func TestASliceCallsAChangedCopyThatCannotBeReadAConflict(t *testing.T) {
	b, sec := unreadChanged(t)
	out := b.passLater()
	if len(out.ToRead) != 1 || len(out.Decisions) != 0 || sec.fails != 0 {
		t.Fatalf("%+v, %d reads failed", out, sec.fails)
	}
	slice, left := b.readChanged(out.ToRead, b.now+30_000_000_000)
	if !slices.Equal(slice.Decisions, []Decision{{Path: "a", Kind: "conflict"}}) || len(left) != 0 || slice.Partial || sec.fails != 2 {
		t.Fatalf("%+v, %d left, %d reads failed", slice, len(left), sec.fails)
	}
	if got := b.diskState("t1") + ": " + b.text("SELECT state FROM files"); got != "online: conflict" {
		t.Errorf("%s", got)
	}
}

// A dry run says the conflict it would record, and records nothing; of a copy to compare with that cannot be read it
// records nothing either, and says nothing of its file.
func TestADryRunRecordsNothingOfACopyThatCannotBeRead(t *testing.T) {
	b, sec := unreadChanged(t)
	out, err := Run(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(out.Decisions, []Decision{{Path: "a", Kind: "conflict"}}) || sec.fails != 2 {
		t.Errorf("%+v, %d reads failed", out, sec.fails)
	}
	if got := b.diskState("t1") + ": " + b.text("SELECT state FROM files") + ": " + b.copyStates(); got != "online: ok: t1 ok 1, t2 ok 1" {
		t.Errorf("%s", got)
	}
	b, sec = unreadReference(t)
	if out, err = Run(t.Context(), b.db, b.config, b, false); err != nil {
		t.Fatal(err)
	}
	if len(out.Decisions) != 0 || out.FoundCorrupt || sec.fails != 2 {
		t.Errorf("%+v, %d reads failed", out, sec.fails)
	}
	if got := b.diskState("t2") + ": " + b.text("SELECT state FROM files") + ": " + b.copyStates(); got != "online: ok: t1 ok 0, t2 ok 0" {
		t.Errorf("%s", got)
	}
	if got := b.count("SELECT count(*) FROM events WHERE kind = 'corrupt'"); got != 0 {
		t.Errorf("%d corrupt events", got)
	}
}

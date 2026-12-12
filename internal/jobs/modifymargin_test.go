package jobs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
)

// A modification is decided past a copy pending on a disk that comes first, which is nothing on its disk yet (specs.md
// §14.1, §15.4).
func TestAModificationIsDecidedPastAPendingCopy(t *testing.T) {
	// Its copy on t1 waits for a replication window that is closed.
	b := scheduledBench(t)
	for _, id := range []string{"t2", "t3"} {
		b.write(id, "a", "x")
	}
	b.scan(true)
	b.pass()
	if got := b.text("SELECT state FROM copies WHERE disk_id = 't1'"); got != "pending" {
		t.Fatalf("the copy on t1 is %q", got)
	}
	b.changeAgain("t2", "a", "a longer version")
	b.now = max(b.now, b.ctimeOf("t2", "a")+2_000_000)
	out := b.pass()
	if !slices.Contains(out.Decisions, Decision{Path: "a", Kind: "modified"}) {
		t.Fatalf("%+v", out)
	}
	if b.read("t3", "a") != "a longer version" {
		t.Error("the other copy was not refreshed")
	}
}

// A slice of reads that loses a disk ends partial, and reads nothing more of that disk: the next file it left to read
// there is not looked at (specs.md §15.4, §15.13).
func TestASliceThatLosesADiskEndsPartial(t *testing.T) {
	b := pool(t)
	b.write("t1", "b", "x")
	b.write("t2", "b", "x")
	b.scan(true)
	b.touch("t1", "a", touchedNS)
	b.touch("t1", "b", touchedNS)
	b.now = b.ctimeOf("t1", "b") + settleNS
	out := b.passLater()
	if len(out.ToRead) != 2 {
		t.Fatalf("%+v", out)
	}
	b.fail[b.dirs["t1"]] = func(call, _ string) error {
		if call == "read" {
			b.gone[b.dirs["t1"]] = true
			return syscall.EIO
		}
		return nil
	}
	slice, _ := b.readChanged(out.ToRead, farNS)
	if !slice.Partial || len(slice.Decisions) != 0 {
		t.Errorf("%+v", slice)
	}
}

// A copy read for a modification is read at the disk's lowest I/O priority, which nothing fails to take here (specs.md
// §15.4).
func TestAReadForAModificationTakesTheLowPriority(t *testing.T) {
	b := touched(t)
	var out *Outcome
	logged := logsOf(func() { out = b.pass() })
	if !slices.Contains(out.Decisions, Decision{Path: "a", Kind: "metadata"}) {
		t.Fatalf("%+v", out)
	}
	if strings.Contains(logged, "normal I/O priority") {
		t.Errorf("read at the normal priority:\n%s", logged)
	}
}

// A slice of reads decides nothing of a file an operation is left planned at, as a pass does not (specs.md §15.4,
// §17.2).
func TestASliceWaitsForAnOperationPlannedAtItsName(t *testing.T) {
	b := touched(t)
	out := b.passLater()
	if len(out.ToRead) != 1 {
		t.Fatalf("%+v", out)
	}
	b.exec("INSERT INTO ops(disk_id, kind, path, file_key, started_ns, state) VALUES ('t1', 'mkdir', CAST('a' AS BLOB), '', 1, 'planned')")
	b.ro[b.dirs["t1"]] = true
	slice, _ := b.readChanged(out.ToRead, farNS)
	if len(slice.Decisions)+len(slice.Operations) != 0 {
		t.Errorf("%+v", slice)
	}
	if got := b.mtimeOf("t2", "a"); got == touchedNS {
		t.Error("the other copy took the new time")
	}
}

// A dry run lists each operation a change of metadata takes to the other copy: the mode, then the time (specs.md §15.4).
func TestADryRunListsEachMetadataOperation(t *testing.T) {
	b := pool(t)
	if err := os.Chmod(filepath.Join(b.dirs["t1"], "media", "a"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.touch("t1", "a", touchedNS)
	b.now = b.ctimeOf("t1", "a") + settleNS
	out, err := Run(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, op := range out.Operations {
		if op.Disk == "t2" {
			listed = append(listed, op.Kind+":"+op.Outcome)
		}
	}
	if want := []string{KindChmod + ":" + OutcomeToApply, KindUtimens + ":" + OutcomeToApply}; !slices.Equal(listed, want) {
		t.Errorf("%q, want %q", listed, want)
	}
}

// A change of metadata that fails, its operation resolved at once, warns of the failure alone: nothing stays planned
// (specs.md §15.4).
func TestAMetadataChangeThatFailsIsResolvedAtOnce(t *testing.T) {
	b := touched(t)
	armed := true
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if armed && call == "settimes" && name == "a" {
			armed = false
			return syscall.EPERM
		}
		return nil
	}
	logged := logsOf(func() { b.pass() })
	if armed {
		t.Fatal("no time was set on t2")
	}
	if !strings.Contains(logged, "was not applied") || strings.Contains(logged, "stays planned") {
		t.Errorf("logged:\n%s", logged)
	}
	if n := b.count("SELECT count(*) FROM ops WHERE state = 'planned'"); n != 0 {
		t.Errorf("%d operations planned", n)
	}
}

// The day's guard counts the modifications of one pass as it decides them: the third of a day that lets two through
// trips it, even with the window letting many more (specs.md §15.6).
func TestTheDayCountsEachModificationOfAPass(t *testing.T) {
	b := slowGuarded(t, t.TempDir(), "a", "b", "c")
	b.rewrite("a", "b", "c")
	out := b.pass()
	if len(out.Decisions) != 2 || !out.Held {
		t.Fatalf("%+v", out)
	}
	if want := []GuardLine{{Disk: "t1", Kind: GuardModifications, Count: 2, Window: WindowDay}}; !slices.Equal(out.Guards, want) {
		t.Errorf("guards %+v", out.Guards)
	}
}

// An answer to the mass-modification guard decides, in the slices of reads, every change up to the time its guard
// tripped, that very nanosecond included, however long after the slices come; a change made after it is taken under no
// answer (specs.md §15.6, §15.13).
func TestAnAnswerCoversItsChangesToTheNanosecondAndNoLater(t *testing.T) {
	b := guarded(t, "files = 1\npercent = \"100%\"\nwindow = \"10m\"\n", "a", "b", "c", "d")
	b.rewrite("a", "b", "c")
	// The guard trips at the change time of c.
	b.now = b.ctimeOf("t1", "c")
	out := b.passLater()
	if len(out.ToRead) != 3 {
		t.Fatalf("%+v", out)
	}
	if slice, _ := b.readChanged(out.ToRead, farNS); !slice.Held {
		t.Fatalf("the guard did not trip: %+v", slice)
	}
	if _, err := catalog.AnswerModifyGuard(t.Context(), b.db, "t1", catalog.EventModifyGuardConfirm, b.now); err != nil {
		t.Fatal(err)
	}
	out = b.passLater()
	if len(out.ToRead) != 2 || out.ToRead[0].AnswerID == 0 {
		t.Fatalf("after the answer: %+v", out)
	}
	b.now += int64(11 * time.Minute)
	slice, _ := b.readChanged(out.ToRead, farNS)
	if want := []Decision{{Path: "b", Kind: "modified"}, {Path: "c", Kind: "modified"}}; !slices.Equal(decisionsOf(slice), want) || slice.Held {
		t.Fatalf("past the window: %+v", slice)
	}
	b.rewrite("d")
	out = b.passLater()
	if len(out.ToRead) != 1 || out.ToRead[0].AnswerID != 0 {
		t.Errorf("a change after the answer: %+v", out.ToRead)
	}
}

// A slice of reads goes past a copy on a disk it cannot get to, to the copies after it: a touch on t2 reaches t3, with
// t1 gone before the slice (specs.md §15.4, §15.13).
func TestASliceGoesPastACopyOnADiskItCannotGetTo(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "a", "x")
	}
	b.scan(true)
	b.touch("t2", "a", touchedNS)
	b.now = b.ctimeOf("t2", "a") + settleNS
	out := b.passLater()
	if len(out.ToRead) != 1 {
		t.Fatalf("%+v", out)
	}
	b.gone[b.dirs["t1"]] = true
	slice, _ := b.readChanged(out.ToRead, farNS)
	if got := b.mtimeOf("t3", "a"); got != touchedNS {
		t.Errorf("t3 holds %d (%+v)", got, slice)
	}
}

// lostOnRead loses a disk at the first read of one name there: its look took it, a read for a modification fails,
// and the disk does not confirm after it, where one that does leaves the fault to the copy (specs.md §15.4).
func (b *bench) lostOnRead(id, name string) {
	b.fail[b.dirs[id]] = func(call, n string) error {
		if call == "read" && n == name {
			b.unread[b.dirs[id]] = true
			return syscall.EIO
		}
		return nil
	}
}

// A change on a disk a pass lost after its look waits for a pass that has the disk: it is not looked at again there,
// once a read of another file lost it (specs.md §15.4, §15.10).
func TestAChangeOnADiskLostSinceItsLookWaits(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n", "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "0", "x")
		b.write(id, "a", "x")
	}
	b.scan(true)
	b.changeAgain("t2", "0", "z")
	b.changeAgain("t2", "a", "z")
	b.now = b.ctimeOf("t2", "a") + 2_000_000
	b.lostOnRead("t2", "0")
	out := b.pass()
	if len(out.Decisions) != 0 || !out.Partial {
		t.Errorf("%+v", out)
	}
	if b.read("t1", "a") != "x" {
		t.Error("the other copy was overwritten")
	}
}

// A change that waits for its settle is not held by the mass-modification guard of its disk, which stands: nothing of
// it is decided yet (specs.md §15.4, §15.6).
func TestAChangeThatWaitsIsNotHeld(t *testing.T) {
	b := guarded(t, "files = 0\npercent = \"100%\"\n", "a")
	b.changeAgain("t1", "a", "z")
	b.now = b.ctimeOf("t1", "a") + 2_000_000
	if out := b.pass(); !out.Held || len(out.Guards) != 1 {
		t.Fatalf("%+v", out)
	}
	time.Sleep(5 * time.Millisecond)
	b.changeAgain("t1", "a", "y")
	if b.ctimeOf("t1", "a") <= b.now {
		t.Skip("the clock did not move past the pass")
	}
	out := b.pass()
	if out.Held || len(out.Guards) != 1 || out.Waiting == 0 {
		t.Errorf("%+v", out)
	}
}

// A copy read to compare a touched one with is on a disk the pass can still read: one lost since its look is passed
// over for the next (specs.md §15.4).
func TestAReferenceIsReadOnADiskStillThere(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "0", "x")
		b.write(id, "a", "x")
	}
	b.scan(false)
	b.touch("t2", "0", touchedNS)
	b.touch("t1", "a", touchedNS)
	b.now = max(b.ctimeOf("t2", "0"), b.ctimeOf("t1", "a")) + settleNS
	b.lostOnRead("t2", "0")
	out := b.pass()
	if !slices.Contains(out.Decisions, Decision{Path: "a", Kind: "metadata"}) {
		t.Fatalf("%+v", out)
	}
	if got := b.mtimeOf("t3", "a"); got != touchedNS {
		t.Errorf("t3 holds %d", got)
	}
}

// A dry run with a scope reads a copy of a disk it spared as a reference, and goes on when that disk went away since
// it began: nothing is decided of the file (specs.md §15.4, §15.13).
func TestADryRunGoesOnWhenASparedDiskWentAway(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(false)
	b.touch("t1", "a", touchedNS)
	b.now = b.ctimeOf("t1", "a") + settleNS
	mount := b.dirs["t2"]
	away := mount + ".away"
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		if call == "read" && name == "a" {
			if _, err := os.Stat(mount); err == nil {
				if err := os.Rename(mount, away); err != nil {
					return err
				}
			}
		}
		return nil
	}
	t.Cleanup(func() { _ = os.Rename(away, mount) })
	out, err := RunLaterOn(t.Context(), b.db, b.config, b, false, nil, nil, Scope{"t1": Whole}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Decisions) != 0 {
		t.Errorf("%+v", out)
	}
	if _, err := os.Stat(away); err != nil {
		t.Errorf("the reference was not read: %v", err)
	}
}

// A file a slice reads under an answer, changed again since that answer, is held by the guard that tripped again in
// the same slice: the answer it was taken under covers its changes up to its time, no later (specs.md §15.6, §15.13).
func TestAChangeAfterTheAnswerASliceTookItUnderIsHeld(t *testing.T) {
	b := guarded(t, "files = 0\npercent = \"100%\"\nwindow = \"10m\"\n", "a", "d")
	b.rewrite("a")
	b.now = b.ctimeOf("t1", "a")
	out := b.passLater()
	if slice, _ := b.readChanged(out.ToRead, farNS); !slice.Held {
		t.Fatalf("the guard did not trip: %+v", slice)
	}
	if _, err := catalog.AnswerModifyGuard(t.Context(), b.db, "t1", catalog.EventModifyGuardConfirm, b.now); err != nil {
		t.Fatal(err)
	}
	answered := b.passLater().ToRead
	if len(answered) != 1 || answered[0].AnswerID == 0 {
		t.Fatalf("after the answer: %+v", answered)
	}
	time.Sleep(5 * time.Millisecond)
	b.changeAgain("t1", "a", "y")
	b.changeAgain("t1", "d", "z")
	if b.ctimeOf("t1", "a") <= b.now {
		t.Skip("the clock did not move past the answer")
	}
	b.now = b.ctimeOf("t1", "d") + 2_000_000
	var pending []PendingRead
	for _, r := range b.passLater().ToRead {
		if r.FileID != answered[0].FileID {
			pending = append(pending, r)
		}
	}
	// d trips the guard again, then a comes under the answer it was first taken under.
	slice, _ := b.readChanged(append(pending, answered[0]), farNS)
	if len(slice.Decisions) != 0 || !slice.Held {
		t.Errorf("%+v", slice)
	}
	if b.read("t2", "a") != "x" {
		t.Error("the other copy of a was overwritten")
	}
}

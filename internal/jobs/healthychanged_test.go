package jobs

import (
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/trash"
)

// cutAgain is what a user writes into the healthy copy of a film: another version of it, of another size.
const cutAgain = "the film cut again"

// healthyChanged gives a film on two disks whose copy on t2 was found corrupt, and whose user then wrote another
// version into the copy on t1, the healthy one, settle ago: no copy holds what the file's hashes say any more. It
// gives what t2 holds.
func healthyChanged(t *testing.T, more string) (*bench, []byte) {
	t.Helper()
	b, _, rotten := foundCorrupt(t, more)
	b.changeAgain("t1", "a.mkv", cutAgain)
	b.now = b.ctimeOf("t1", "a.mkv") + settleNS
	return b, rotten
}

// unverified gives what a copy's row would say were it no longer verified, and nothing else of it changed.
func unverified(row string) string {
	return strings.Replace(row, "ok 1 ", "ok 0 ", 1)
}

// A corrupt copy whose healthy copy its user then changed had no healthy copy for good: each repair answered
// no-healthy-copy, a pass decides nothing of a corrupt file, and the new version, on one disk, was never copied. The
// repair now says what the file is, a conflict, every version kept: the copy found corrupt is ok and never verified,
// its row as it was, the changed copy is no longer verified, nothing is written to a disk, and conflicts resolve
// ends it (specs.md §15.7, §16.1).
func TestARepairWithNoHealthyCopyLeftCallsItsFileAConflict(t *testing.T) {
	b, rotten := healthyChanged(t, "")
	t1, t2 := b.rowOf("t1"), b.rowOf("t2")
	out := b.repair(RepairOptions{Apply: true})
	if len(out.Items) != 1 || out.Items[0] != (RepairItem{Disk: "t2", Path: "a.mkv", Mode: RepairChunk, Outcome: OutcomeConflict}) || out.Partial {
		t.Fatalf("%+v", out)
	}
	if got := b.text("SELECT state || ' ' || conflict_held || ' ' || original_disk FROM files"); got != "conflict 0 t1" {
		t.Errorf("the file is %s", got)
	}
	if got, want := b.rowOf("t2"), strings.Replace(t2, "corrupt 0 ", "ok 0 ", 1); got != want || want != b.heldBy("t2", "a.mkv", "ok", false) {
		t.Errorf("the copy found corrupt says %s, for %s", got, want)
	}
	// The changed copy's row is what it was: the next pass records what it is now, and resolving it looks at it again.
	if got, want := b.rowOf("t1"), unverified(t1); got != want {
		t.Errorf("the changed copy says %s, for %s", got, want)
	}
	if b.count("SELECT count(*) FROM ops") != 0 || b.count("SELECT count(*) FROM trash") != 0 || b.count("SELECT count(*) FROM jobs") != 0 {
		t.Error("something was written to a disk, or is to be")
	}
	// Nothing is decided of a file in conflict, and both versions stay.
	if pass := b.pass(); len(pass.Decisions) != 0 || len(pass.Operations) != 0 {
		t.Errorf("the next pass decides %+v, and runs %+v", pass.Decisions, pass.Operations)
	}
	if b.read("t1", "a.mkv") != cutAgain || b.read("t2", "a.mkv") != string(rotten) {
		t.Error("a version is gone")
	}
	if again := b.repair(RepairOptions{Apply: true}); len(again.Items) != 0 {
		t.Errorf("a copy is still to repair: %+v", again)
	}
	// conflicts resolve ends it, keeping the new version: what rotted goes to the trash.
	session, err := trash.Open(t.Context(), b.db, b.config, b, true)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := session.Resolve(t.Context(), "a.mkv", "t1", func(*trash.ResolveItem) error { return nil })
	session.Close()
	if err != nil || !sum.Resolved {
		t.Fatalf("the conflict is not resolved: %+v, %v", sum, err)
	}
	if b.exists("t2", "media/a.mkv") || b.read("t1", "a.mkv") != cutAgain {
		t.Error("the copy kept is not the new version alone")
	}
	if got := b.text("SELECT state FROM files"); got == "conflict" || got == "corrupt" {
		t.Errorf("the file is still %s", got)
	}
}

// A scrub that takes the corrupt copy again, left in the root as it had no healthy copy, says the same of it: the
// file is a conflict, and the copy is neither repaired nor moved (specs.md §16, §16.1).
func TestAScrubTakingAgainACorruptCopyWithNoHealthyCopyLeftCallsItsFileAConflict(t *testing.T) {
	b, rotten := healthyChanged(t, "")
	t1 := b.rowOf("t1")
	out := b.scrub(ScrubOptions{Apply: true, Quarantine: true})
	on := diskOf(out, "t2")
	if !slices.Equal(on.Again, []string{"a.mkv"}) || !slices.Equal(on.Conflict, []string{"a.mkv"}) || len(on.Kept) != 0 || len(on.Repaired) != 0 || len(on.Quarantined) != 0 {
		t.Fatalf("%+v", *on)
	}
	if got := b.text("SELECT state || ' ' || conflict_held || ' ' || original_disk FROM files"); got != "conflict 0 t1" {
		t.Errorf("the file is %s", got)
	}
	if got, want := b.rowOf("t2"), b.heldBy("t2", "a.mkv", "ok", false); got != want {
		t.Errorf("the copy found corrupt says %s, for %s", got, want)
	}
	if got, want := b.rowOf("t1"), unverified(t1); got != want {
		t.Errorf("the changed copy says %s, for %s", got, want)
	}
	if b.count("SELECT count(*) FROM ops") != 0 || b.count("SELECT count(*) FROM trash") != 0 {
		t.Error("something was written to a disk")
	}
	if b.read("t1", "a.mkv") != cutAgain || b.read("t2", "a.mkv") != string(rotten) {
		t.Error("a version is gone")
	}
	// The conflict lasting, the next scrub has nothing to take again.
	if again := diskOf(b.scrub(ScrubOptions{Apply: true, Quarantine: true}), "t2"); len(again.Again) != 0 || len(again.Conflict) != 0 {
		t.Errorf("%+v", *again)
	}
}

// A scrub that says the conflict tells its run that something changed: the files are worked out again at its end, as
// a repair always does, and the copy beyond the level is marked, which nothing removes of a file in conflict
// (specs.md §13.4, §16, §17.3).
func TestAScrubThatSaysTheConflictWorksTheFilesOutAgain(t *testing.T) {
	b, _ := threeCopies(t, false)
	b.changeAgain("t3", "a.mkv", cutAgain)
	b.now = max(b.ctimeOf("t1", "a.mkv"), b.ctimeOf("t3", "a.mkv")) + settleNS
	on := diskOf(b.scrub(ScrubOptions{Apply: true, Quarantine: true}), "t2")
	if !slices.Equal(on.Conflict, []string{"a.mkv"}) || len(on.Kept) != 0 {
		t.Fatalf("%+v", *on)
	}
	if got := b.text("SELECT count(*) || ' ' || sum(state = 'corrupt') || ' ' || sum(verified_ns IS NOT NULL) || ' ' || sum(state = 'surplus') FROM copies"); got != "3 0 0 1" {
		t.Errorf("copies, corrupt among them, verified among them, surplus among them: %s", got)
	}
}

// The file keeps its original: the copy that rotted, the oldest, lost that place when it was found corrupt, and does
// not take it back as a version of the conflict, so that the view goes on presenting what its user wrote, after the
// next pass too (specs.md §7, §16.1, invariant 14).
func TestTheVersionItsUserWroteStaysTheOriginalOfTheConflict(t *testing.T) {
	b := newBenchWith(t, "", "t1", "t2")
	data := film()
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a.mkv", string(data))
	}
	b.scan(true)
	b.exec("UPDATE copies SET verify_began_ns = ctime_ns + 3600000000000")
	if got := b.text("SELECT original_disk FROM files"); got != "t1" {
		t.Fatalf("the original is on %s", got)
	}
	b.now += int64(month)
	b.rotChunks("t1", "a.mkv", data, 1)
	b.scrub(ScrubOptions{Apply: true})
	if got := b.text("SELECT state || ' ' || original_disk FROM files"); got != "corrupt t2" {
		t.Fatalf("the file is %s", got)
	}
	b.changeAgain("t2", "a.mkv", cutAgain)
	b.now = b.ctimeOf("t2", "a.mkv") + settleNS
	if out := b.repair(RepairOptions{Apply: true}); len(out.Items) != 1 || out.Items[0].Outcome != OutcomeConflict {
		t.Fatalf("%+v", out)
	}
	if got := b.text("SELECT state || ' ' || original_disk FROM files"); got != "conflict t2" {
		t.Errorf("the file is %s", got)
	}
	b.pass()
	if got := b.text("SELECT state || ' ' || original_disk FROM files"); got != "conflict t2" {
		t.Errorf("after a pass the file is %s", got)
	}
}

// A copy that changed less than settle ago may still be being written, and is no version yet: the corrupt copy has
// no healthy copy, and nothing is recorded, until the change is settle old (specs.md §15.4, §16.1).
func TestARepairWaitsForAHealthyCopyStillChanging(t *testing.T) {
	b, _ := healthyChanged(t, "")
	b.now = b.ctimeOf("t1", "a.mkv") + settleNS - 1
	t1, t2 := b.rowOf("t1"), b.rowOf("t2")
	if out := b.repair(RepairOptions{Apply: true}); len(out.Items) != 1 || out.Items[0].Outcome != OutcomeNoHealthyCopy {
		t.Fatalf("%+v", out)
	}
	if b.rowOf("t1") != t1 || b.rowOf("t2") != t2 || b.text("SELECT state || ' ' || conflict_held FROM files") != "corrupt 0" {
		t.Errorf("something was recorded: %s, %s, the file %s", b.rowOf("t1"), b.rowOf("t2"), b.text("SELECT state FROM files"))
	}
	b.now++
	if out := b.repair(RepairOptions{Apply: true}); len(out.Items) != 1 || out.Items[0].Outcome != OutcomeConflict {
		t.Fatalf("%+v", out)
	}
}

// Without --yes a repair says what the file is and records it; with --dry-run it records nothing (specs.md §16.1,
// §25).
func TestARepairThatMayNotWriteSaysWhatAFileWithNoHealthyCopyLeftIs(t *testing.T) {
	b, _ := healthyChanged(t, "")
	t1, t2 := b.rowOf("t1"), b.rowOf("t2")
	if out := b.repair(RepairOptions{}); len(out.Items) != 1 || out.Items[0].Outcome != OutcomeConflict {
		t.Fatalf("%+v", out)
	}
	if b.rowOf("t1") != t1 || b.rowOf("t2") != t2 || b.text("SELECT state FROM files") != "corrupt" {
		t.Errorf("a dry run recorded something: %s, %s", b.rowOf("t1"), b.rowOf("t2"))
	}
	if out := b.repair(RepairOptions{Record: true}); len(out.Items) != 1 || out.Items[0].Outcome != OutcomeConflict {
		t.Fatalf("%+v", out)
	}
	if got := b.text("SELECT state FROM files"); got != "conflict" {
		t.Errorf("the file is %s", got)
	}
}

// What is not another version leaves the corrupt copy as it was, with no healthy copy: a healthy copy that is gone,
// which is a deletion and no version; and one that is what its row says and no longer reads as its file, which the
// scrub of its disk is to find (specs.md §16.1).
func TestACorruptCopyWithNoVersionBesideItStaysAsItIs(t *testing.T) {
	for name, spoil := range map[string]func(b *bench, data []byte){
		"gone":   func(b *bench, _ []byte) { b.remove("t1", "a.mkv") },
		"rotten": func(b *bench, data []byte) { b.rotChunks("t1", "a.mkv", data, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			b, data, _ := foundCorrupt(t, "")
			spoil(b, data)
			b.now += settleNS
			t1, t2 := b.rowOf("t1"), b.rowOf("t2")
			if out := b.repair(RepairOptions{Apply: true}); len(out.Items) != 1 || out.Items[0].Outcome != OutcomeNoHealthyCopy {
				t.Fatalf("%+v", out)
			}
			if b.rowOf("t1") != t1 || b.rowOf("t2") != t2 || b.text("SELECT state || ' ' || conflict_held FROM files") != "corrupt 0" {
				t.Errorf("something was recorded: %s, %s, the file %s", b.rowOf("t1"), b.rowOf("t2"), b.text("SELECT state FROM files"))
			}
		})
	}
}

// A healthy copy someone only touched is no longer what its row says either, and no repair reads from it: its file
// is a conflict too, the copy kept as it is, for conflicts resolve to keep (specs.md §16.1).
func TestARepairWhoseHealthyCopyWasOnlyTouchedCallsItsFileAConflict(t *testing.T) {
	b, data, rotten := foundCorrupt(t, "")
	b.touch("t1", "a.mkv", touchedNS)
	b.now = b.ctimeOf("t1", "a.mkv") + settleNS
	if out := b.repair(RepairOptions{Apply: true}); len(out.Items) != 1 || out.Items[0].Outcome != OutcomeConflict {
		t.Fatalf("%+v", out)
	}
	if got := b.text("SELECT state || ' ' || original_disk FROM files"); got != "conflict t1" {
		t.Errorf("the file is %s", got)
	}
	if b.read("t1", "a.mkv") != string(data) || b.read("t2", "a.mkv") != string(rotten) {
		t.Error("a copy was written to")
	}
}

// With two copies corrupt and the third changed, the file holds the conflict while one is still corrupt, and is a
// conflict once neither is, in one run (specs.md §4, §16.1).
func TestTwoCorruptCopiesWithNoHealthyCopyLeftEndAConflictInOneRun(t *testing.T) {
	b := newBenchWith(t, "", "t1", "t2", "t3")
	data := film()
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "a.mkv", string(data))
	}
	b.scan(true)
	b.exec("UPDATE copies SET verify_began_ns = ctime_ns + 3600000000000")
	b.now += int64(month)
	b.rotChunks("t2", "a.mkv", data, 1)
	b.rotChunks("t3", "a.mkv", data, 2)
	b.scrub(ScrubOptions{Apply: true})
	b.changeAgain("t1", "a.mkv", cutAgain)
	b.now = b.ctimeOf("t1", "a.mkv") + settleNS
	out := b.repair(RepairOptions{Apply: true, Disk: "t2"})
	if len(out.Items) != 1 || out.Items[0].Outcome != OutcomeConflict {
		t.Fatalf("%+v", out)
	}
	if got := b.text("SELECT state || ' ' || conflict_held FROM files"); got != "corrupt 1" {
		t.Errorf("t3 still corrupt: the file is %s", got)
	}
	out = b.repair(RepairOptions{Apply: true})
	if len(out.Items) != 1 || out.Items[0].Outcome != OutcomeConflict {
		t.Fatalf("%+v", out)
	}
	if got := b.text("SELECT state || ' ' || conflict_held FROM files"); got != "conflict 0" {
		t.Errorf("no copy corrupt: the file is %s", got)
	}
	// Three versions, none of them verified, none corrupt. A repair works each file out again at its end: the plan
	// marked the copy beyond the level, which nothing removes of a file in conflict (specs.md §13.4, §17.3).
	if got := b.text("SELECT count(*) || ' ' || sum(state = 'corrupt') || ' ' || sum(verified_ns IS NOT NULL) || ' ' || sum(state = 'surplus') FROM copies"); got != "3 0 0 1" {
		t.Errorf("copies, corrupt among them, verified among them, surplus among them: %s", got)
	}
}

// Every copy that changed is to be settle old: while one of them is still being written, nothing is recorded, of the
// one that settled either (specs.md §16.1).
func TestARepairWaitsWhileAnyOtherCopyIsStillChanging(t *testing.T) {
	b := newBenchWith(t, "", "t1", "t2", "t3")
	data := film()
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "a.mkv", string(data))
	}
	b.scan(true)
	b.exec("UPDATE copies SET verify_began_ns = ctime_ns + 3600000000000")
	b.now += int64(month)
	b.rotChunks("t2", "a.mkv", data, 1)
	b.scrub(ScrubOptions{Apply: true})
	b.changeAgain("t1", "a.mkv", cutAgain)
	for b.changeAgain("t3", "a.mkv", "another cut of it"); b.ctimeOf("t3", "a.mkv") <= b.ctimeOf("t1", "a.mkv"); {
		b.changeAgain("t3", "a.mkv", "another cut of it")
	}
	b.now = b.ctimeOf("t3", "a.mkv") + settleNS - 1
	t1, t2, t3 := b.rowOf("t1"), b.rowOf("t2"), b.rowOf("t3")
	if out := b.repair(RepairOptions{Apply: true}); len(out.Items) != 1 || out.Items[0].Outcome != OutcomeNoHealthyCopy {
		t.Fatalf("%+v", out)
	}
	if b.rowOf("t1") != t1 || b.rowOf("t2") != t2 || b.rowOf("t3") != t3 || b.text("SELECT state FROM files") != "corrupt" {
		t.Errorf("something was recorded: %s, %s, %s, the file %s", b.rowOf("t1"), b.rowOf("t2"), b.rowOf("t3"), b.text("SELECT state FROM files"))
	}
	b.now++
	if out := b.repair(RepairOptions{Apply: true}); len(out.Items) != 1 || out.Items[0].Outcome != OutcomeConflict {
		t.Fatalf("%+v", out)
	}
	// Each changed copy is no longer verified, its row as it was otherwise; the plan made at the run's end marked the
	// copy beyond the level, a mark only (specs.md §13.4).
	if got := strings.Replace(b.rowOf("t3"), "surplus ", "ok ", 1); b.rowOf("t1") != unverified(t1) || got != unverified(t3) || b.text("SELECT state FROM files") != "conflict" {
		t.Errorf("the changed copies say %s and %s, the file is %s", b.rowOf("t1"), b.rowOf("t3"), b.text("SELECT state FROM files"))
	}
}

// What the catalog records is of a copy still corrupt alone: one that is corrupt no more is left as it is, with its
// file and the other copies; and a copy that leaves corrupt is never verified, whatever its row said.
func TestTheCatalogRecordsAVersionBesideACopyStillCorruptOnly(t *testing.T) {
	b, _ := healthyChanged(t, "")
	id := int64(b.count("SELECT id FROM files"))
	b.exec("UPDATE copies SET verified_ns = 1 WHERE disk_id = 't2'")
	t1 := b.rowOf("t1")
	if err := catalog.ConflictBeside(t.Context(), b.db, id, "t1", []string{"t2"}, b.now); err != nil {
		t.Fatal(err)
	}
	if got := b.rowOf("t1") + ", " + b.text("SELECT state || ' ' || (verified_ns IS NOT NULL) FROM copies WHERE disk_id = 't2'") + ", " + b.text("SELECT state FROM files"); got != t1+", corrupt 1, corrupt" {
		t.Errorf("of a copy that is not corrupt: %s", got)
	}
	if err := catalog.ConflictBeside(t.Context(), b.db, id, "t2", []string{"t1"}, b.now); err != nil {
		t.Fatal(err)
	}
	if got := b.text("SELECT state || ' ' || (verified_ns IS NOT NULL) FROM copies WHERE disk_id = 't2'") + ", " + b.text("SELECT state FROM files"); got != "ok 0, conflict" {
		t.Errorf("of the corrupt copy: %s", got)
	}
}

// A look that fails says nothing of the other copy: the corrupt copy has no healthy copy, and nothing is recorded of
// its file. EIO is the disk's, which is lost (invariant 4); anything else leaves the disk as it is.
func TestACorruptCopyWhoseOtherCopyCannotBeLookedAtStaysAsItIs(t *testing.T) {
	for state, cause := range map[string]error{"missing": syscall.EIO, "online": syscall.EACCES} {
		t.Run(cause.Error(), func(t *testing.T) {
			b, _ := healthyChanged(t, "")
			t1, t2 := b.rowOf("t1"), b.rowOf("t2")
			b.fail[b.dirs["t1"]] = func(call, name string) error {
				if call == "stat" && name == "a.mkv" {
					return cause
				}
				return nil
			}
			out := b.repair(RepairOptions{Apply: true})
			if len(out.Items) != 1 || out.Items[0].Outcome != OutcomeNoHealthyCopy {
				t.Fatalf("%+v", out)
			}
			if b.rowOf("t1") != t1 || b.rowOf("t2") != t2 || b.text("SELECT state || ' ' || conflict_held FROM files") != "corrupt 0" {
				t.Errorf("something was recorded: %s, %s, the file %s", b.rowOf("t1"), b.rowOf("t2"), b.text("SELECT state FROM files"))
			}
			if got := b.text("SELECT state FROM disks WHERE id = 't1'"); got != state {
				t.Errorf("t1 is %s, for %s", got, state)
			}
		})
	}
}

// threeCopies gives a film on three disks, each copy verified a month ago, the copy on t2 then found corrupt, and
// with it the copy on t3 when also names it; the user then wrote another version into the copy on t1, settle ago.
func threeCopies(t *testing.T, also bool) (*bench, []byte) {
	t.Helper()
	b := newBenchWith(t, "", "t1", "t2", "t3")
	data := film()
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "a.mkv", string(data))
	}
	b.scan(true)
	b.exec("UPDATE copies SET verify_began_ns = ctime_ns + 3600000000000")
	b.now += int64(month)
	b.rotChunks("t2", "a.mkv", data, 1)
	if also {
		b.rotChunks("t3", "a.mkv", data, 2)
	}
	b.scrub(ScrubOptions{Apply: true})
	want := "ok"
	if also {
		want = "corrupt"
	}
	if got := b.text("SELECT group_concat(state, ' ') FROM (SELECT state FROM copies ORDER BY disk_id)"); got != "ok corrupt "+want {
		t.Fatalf("the copies are %s", got)
	}
	b.changeAgain("t1", "a.mkv", cutAgain)
	b.now = b.ctimeOf("t1", "a.mkv") + settleNS
	return b, data
}

// A copy on a disk that is away may be the healthy one: at its return the corrupt copy is mended from it, and the
// change of the other copy is a modification the next pass takes, with no conflict. So while a disk holding another
// copy is away, nothing is said (the maintainer, 2026-12-11; specs.md §16.1): of a copy ok as of one corrupt, which
// someone may have put right.
func TestARepairWaitsForAnotherCopyOnADiskThatIsAway(t *testing.T) {
	for _, also := range []bool{false, true} {
		t.Run(map[bool]string{false: "ok", true: "corrupt"}[also], func(t *testing.T) {
			b, data := threeCopies(t, also)
			b.gone[b.dirs["t3"]] = true
			t1, t2 := b.rowOf("t1"), b.rowOf("t2")
			out := b.repair(RepairOptions{Apply: true, Disk: "t2"})
			if len(out.Items) != 1 || out.Items[0].Outcome != OutcomeNoHealthyCopy {
				t.Fatalf("%+v", out)
			}
			if b.rowOf("t1") != t1 || b.rowOf("t2") != t2 || b.text("SELECT state || ' ' || conflict_held FROM files") != "corrupt 0" {
				t.Errorf("something was recorded: %s, %s, the file %s", b.rowOf("t1"), b.rowOf("t2"), b.text("SELECT state || ' ' || conflict_held FROM files"))
			}
			if also {
				return
			}
			// The disk back, its copy is the healthy one: the corrupt copy is mended from it.
			b.gone[b.dirs["t3"]] = false
			b.pass()
			if out := b.repair(RepairOptions{Apply: true, Disk: "t2"}); len(out.Items) != 1 || out.Items[0].Outcome != trash.OutcomeRepaired {
				t.Fatalf("%+v", out)
			}
			if b.read("t2", "a.mkv") != string(data) || b.count("SELECT count(*) FROM files WHERE state = 'conflict' OR conflict_held") != 0 {
				t.Errorf("the copy is not mended, or its file is a conflict: %s", b.text("SELECT state FROM files"))
			}
		})
	}
}

// A disk found away only as its copy is to be looked at holds the conflict back as one known away from the start: the
// session loses it, and the corrupt copy waits (specs.md §16.1).
func TestARepairWaitsForAnotherCopyOnADiskThatIsAwayOnceLookedAt(t *testing.T) {
	b, _ := threeCopies(t, true)
	t1, t2 := b.rowOf("t1"), b.rowOf("t2")
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		if call == "stat" && name == "a.mkv" {
			b.gone[b.dirs["t3"]] = true
		}
		return nil
	}
	out := b.repair(RepairOptions{Apply: true, Disk: "t2"})
	if len(out.Items) != 1 || out.Items[0].Outcome != OutcomeNoHealthyCopy {
		t.Fatalf("%+v", out)
	}
	if b.rowOf("t1") != t1 || b.rowOf("t2") != t2 || b.text("SELECT state || ' ' || conflict_held FROM files") != "corrupt 0" {
		t.Errorf("something was recorded: %s, %s, the file %s", b.rowOf("t1"), b.rowOf("t2"), b.text("SELECT state || ' ' || conflict_held FROM files"))
	}
	if got := b.text("SELECT state FROM disks WHERE id = 't3'"); got != "missing" {
		t.Errorf("t3 is %s", got)
	}
}

// What holds no conflict back (specs.md §16.1): a disk failed, out of the pool for good; a copy that is gone, which
// is a deletion; a folder at its name; and a copy in another state, as one stale, even on a disk that is away. None
// of them is counted as a version either: its row stays as it was.
func TestWhatHoldsNoConflictBack(t *testing.T) {
	for name, set := range map[string]func(b *bench){
		"a disk failed":       func(b *bench) { b.config.Disks[2].State = config.DiskFailed },
		"a copy that is gone": func(b *bench) { b.remove("t3", "a.mkv") },
		"a folder at its name": func(b *bench) {
			b.remove("t3", "a.mkv")
			b.mkdir("t3", "a.mkv")
		},
		"a stale copy on a disk away": func(b *bench) {
			b.exec("UPDATE copies SET state = 'stale' WHERE disk_id = 't3'")
			b.gone[b.dirs["t3"]] = true
		},
	} {
		t.Run(name, func(t *testing.T) {
			b, _ := threeCopies(t, false)
			set(b)
			if out := b.repair(RepairOptions{Apply: true, Disk: "t2"}); len(out.Items) != 1 || out.Items[0].Outcome != OutcomeConflict {
				t.Fatalf("%+v", out)
			}
			if got := b.text("SELECT state FROM files"); got != "conflict" {
				t.Errorf("the file is %s", got)
			}
			if got := b.text("SELECT group_concat(verified_ns IS NOT NULL, ' ') FROM (SELECT verified_ns FROM copies ORDER BY disk_id)"); got != "0 0 1" {
				t.Errorf("verified, by disk: %s", got)
			}
		})
	}
}

// A copy beyond the level, surplus, is a copy like another: changed by its user, it is another version (specs.md
// §16.1).
func TestASurplusCopyThatChangedIsAVersionToo(t *testing.T) {
	b, _ := healthyChanged(t, "")
	b.exec("UPDATE copies SET state = 'surplus' WHERE disk_id = 't1'")
	if out := b.repair(RepairOptions{Apply: true}); len(out.Items) != 1 || out.Items[0].Outcome != OutcomeConflict {
		t.Fatalf("%+v", out)
	}
	if got := b.text("SELECT state FROM files") + " " + b.text("SELECT verified_ns IS NOT NULL FROM copies WHERE disk_id = 't1'"); got != "conflict 0" {
		t.Errorf("the file, and whether the changed copy is verified: %s", got)
	}
}

// Another copy that cannot be looked at says nothing, whatever the other copies say: the corrupt copy waits, and
// nothing is recorded. EIO is the disk's, which is lost (invariant 4); anything else leaves the disk as it is.
func TestARepairWaitsForAnotherCopyThatCannotBeLookedAt(t *testing.T) {
	for _, c := range []struct {
		name  string
		also  bool
		cause error
		state string
	}{
		{"ok, refused", false, syscall.EACCES, "online"},
		{"corrupt, refused", true, syscall.EACCES, "online"},
		{"corrupt, the disk answers no more", true, syscall.EIO, "missing"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, _ := threeCopies(t, c.also)
			t1, t2 := b.rowOf("t1"), b.rowOf("t2")
			b.fail[b.dirs["t3"]] = func(call, name string) error {
				if call == "stat" && name == "a.mkv" {
					return c.cause
				}
				return nil
			}
			out := b.repair(RepairOptions{Apply: true, Disk: "t2"})
			if len(out.Items) != 1 || out.Items[0].Outcome != OutcomeNoHealthyCopy {
				t.Fatalf("%+v", out)
			}
			if b.rowOf("t1") != t1 || b.rowOf("t2") != t2 || b.text("SELECT state || ' ' || conflict_held FROM files") != "corrupt 0" {
				t.Errorf("something was recorded: %s, %s, the file %s", b.rowOf("t1"), b.rowOf("t2"), b.text("SELECT state || ' ' || conflict_held FROM files"))
			}
			if got := b.text("SELECT state FROM disks WHERE id = 't3'"); got != c.state {
				t.Errorf("t3 is %s, for %s", got, c.state)
			}
		})
	}
}

// A corrupt copy that changed since is settled first, in its own turn: put right by hand, it is the healthy copy, and
// the other corrupt copy, which waited for it, is mended from it in the same run, where a conflict said at once
// would have left what rotted as a version of the file (specs.md §16.1).
func TestACorruptCopyThatChangedIsSettledBeforeAConflictIsSaid(t *testing.T) {
	b, data := threeCopies(t, true)
	b.changeAgain("t3", "a.mkv", string(data))
	b.now = max(b.ctimeOf("t1", "a.mkv"), b.ctimeOf("t3", "a.mkv")) + settleNS
	out := b.repair(RepairOptions{Apply: true})
	var said []string
	for _, item := range out.Items {
		said = append(said, item.Disk+" "+item.Outcome)
	}
	// The copy tried again says what its second try gave, at its place in the run.
	if got := strings.Join(said, ", "); got != "t2 "+trash.OutcomeRepaired+", t3 "+OutcomeVerified {
		t.Fatalf("the run said %s", got)
	}
	if b.read("t2", "a.mkv") != string(data) || b.count("SELECT count(*) FROM copies WHERE state = 'corrupt'") != 0 || b.count("SELECT count(*) FROM files WHERE state = 'conflict' OR conflict_held") != 0 {
		t.Errorf("the copy is not mended, or its file is a conflict: %s", b.text("SELECT state FROM files"))
	}
}

// A corrupt copy of a file that already holds a conflict had no healthy copy for good: the other copy, corrupt too,
// then changed by its user, was settled as another version, the file corrupt and holding the conflict, which
// conflicts resolve refuses and whose copies no scrub reads. It joins that conflict (the maintainer, 2026-12-11;
// specs.md §16.1): ok, never verified, its row as it was, nothing written, and conflicts resolve ends it.
func TestACorruptCopyOfAFileHoldingAConflictJoinsIt(t *testing.T) {
	b, data := repairBench(t, "")
	rotten := b.rotChunks("t1", "a.mkv", data, 1)
	b.rotChunks("t2", "a.mkv", data, 2)
	b.scrub(ScrubOptions{Apply: true})
	b.changeAgain("t2", "a.mkv", cutAgain)
	b.now = b.ctimeOf("t2", "a.mkv") + settleNS
	// The copy that changed is settled first: the other waits for it, then holds no healthy copy.
	out := b.repair(RepairOptions{Apply: true})
	if len(out.Items) != 2 || out.Items[0].Outcome != OutcomeNoHealthyCopy || out.Items[1].Outcome != OutcomeConflict {
		t.Fatalf("%+v", out)
	}
	t1 := b.rowOf("t1")
	if got := b.text("SELECT state || ' ' || conflict_held FROM files"); got != "corrupt 1" || !strings.HasPrefix(t1, "corrupt 0 ") {
		t.Fatalf("the file is %s, the copy %s", got, t1)
	}
	ops, entries := b.count("SELECT count(*) FROM ops"), b.count("SELECT count(*) FROM trash")
	if out := b.repair(RepairOptions{Apply: true}); len(out.Items) != 1 || out.Items[0].Disk != "t1" || out.Items[0].Outcome != OutcomeConflict {
		t.Fatalf("%+v", out)
	}
	if got := b.rowOf("t1"); got != strings.Replace(t1, "corrupt ", "ok ", 1) {
		t.Errorf("the copy says %s, it said %s", got, t1)
	}
	if got := b.text("SELECT state || ' ' || conflict_held FROM files"); got != "conflict 0" {
		t.Errorf("the file is %s", got)
	}
	if b.read("t1", "a.mkv") != string(rotten) || b.read("t2", "a.mkv") != cutAgain || b.count("SELECT count(*) FROM ops") != ops || b.count("SELECT count(*) FROM trash") != entries {
		t.Error("something was written to a disk")
	}
	session, err := trash.Open(t.Context(), b.db, b.config, b, true)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := session.Resolve(t.Context(), "a.mkv", "t2", func(*trash.ResolveItem) error { return nil })
	session.Close()
	if err != nil || !sum.Resolved {
		t.Fatalf("the conflict is not resolved: %+v, %v", sum, err)
	}
	if b.exists("t1", "media/a.mkv") || b.read("t2", "a.mkv") != cutAgain {
		t.Error("the copy kept is not the new version alone")
	}
}

// The same with a third copy, on a disk failed that comes first: a copy on a disk failed holds nothing back, and the
// repair looks at every other copy of the file past it (specs.md §15.7, §16.1, §18).
func TestARepairWithNoHealthyCopyLeftPastADiskFailedCallsItsFileAConflict(t *testing.T) {
	b := newBenchWith(t, "", "t1", "t2", "t3")
	data := film()
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "a.mkv", string(data))
	}
	b.scan(true)
	b.exec("UPDATE copies SET verify_began_ns = ctime_ns + 3600000000000")
	b.now += int64(month)
	b.rotChunks("t2", "a.mkv", data, 1)
	b.scrub(ScrubOptions{Apply: true})
	if got := b.text("SELECT state FROM copies WHERE disk_id = 't2'"); got != "corrupt" {
		t.Fatalf("the copy found %s", got)
	}
	b.config.Disks[0].State = config.DiskFailed
	b.changeAgain("t3", "a.mkv", cutAgain)
	b.now = b.ctimeOf("t3", "a.mkv") + settleNS
	out := b.repair(RepairOptions{Apply: true})
	if len(out.Items) != 1 || out.Items[0] != (RepairItem{Disk: "t2", Path: "a.mkv", Mode: RepairChunk, Outcome: OutcomeConflict}) {
		t.Fatalf("%+v", out)
	}
	if got := b.text("SELECT state FROM files"); got != "conflict" {
		t.Errorf("the file is %s", got)
	}
}

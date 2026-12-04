package jobs

import (
	"fmt"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/names"
)

// The mass-deletion guard of a disk weighs the deletions its window's events took against its copies and those events
// together, not against those events alone: three deletions taken among twenty copies trip a guard of 10 %, not one
// of 50 % (specs.md §15.6).
func TestAGuardWeighsItsEventsAgainstEveryCopy(t *testing.T) {
	for _, tc := range []struct {
		percent string
		trips   bool
	}{{"50%", false}, {"10%", true}} {
		b := newBench(t, "t1", "t2")
		for i := range 20 {
			name := fmt.Sprintf("f%02d", i)
			b.write("t1", name, "x")
			b.write("t2", name, "x")
		}
		b.scan(true)
		for _, name := range []string{"f00", "f01", "f02"} {
			b.remove("t1", name)
		}
		b.settle()
		if b.exists("t2", "media/f00") {
			t.Fatalf("%s: the deletions did not go through", tc.percent)
		}
		b.config = reconfigured(t, b, "files = 1000\npercent = \""+tc.percent+"\"\n")
		out := b.pass()
		if got := len(out.Guards) > 0; got != tc.trips || out.Held {
			t.Errorf("%s: guards %+v, held %v", tc.percent, out.Guards, out.Held)
		}
	}
}

// The guard of a disk counts the copies refused renames would send to the trash, which it holds: by number, and by
// their share of the disk's copies; its line says them (specs.md §15.3, §15.6).
func TestAGuardCountsTheCopiesRefusedRenamesWouldSend(t *testing.T) {
	for _, tc := range []struct {
		name, guard string
	}{
		{"by number", "files = 1\npercent = \"100%\"\n"},
		{"by share", "files = 1000\npercent = \"50%\"\n"},
	} {
		b := ntfsPool2(t)
		c := reconfigured(t, b, tc.guard)
		c.Disks[1].FS = names.NTFS
		b.config = c
		out := b.pass()
		if want := []GuardLine{{Disk: "t2", Kind: GuardDeletions, Count: 2}}; !slices.Equal(out.Guards, want) || !out.Held {
			t.Errorf("%s: guards %+v, held %v", tc.name, out.Guards, out.Held)
		}
		if !b.exists("t2", "media/a") || !b.exists("t2", "media/c") {
			t.Errorf("%s: the guard let a refused copy go", tc.name)
		}
	}
}

// dryGuards gives the guard lines and the hold of a dry run.
func (b *bench) dryGuards() ([]GuardLine, bool) {
	b.t.Helper()
	dry, err := Run(b.t.Context(), b.db, b.config, b, false)
	if err != nil {
		b.t.Fatal(err)
	}
	return dry.Guards, dry.Held
}

// A dry run counts nothing a guard's answer covers: copies gone up to the guard event confirmed, to the nanosecond
// (specs.md §15.6, §15.12).
func TestADryRunCountsNothingAnAnswerCovers(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, name := range []string{"a", "b", "k"} {
		b.write("t1", name, "x")
		b.write("t2", name, "x")
	}
	b.scan(true)
	b.config = reconfigured(t, b, "files = 1\npercent = \"100%\"\n")
	b.remove("t1", "a")
	b.remove("t1", "b")
	if out := b.pass(); len(out.Guards) != 1 || !out.Held {
		t.Fatalf("guards %+v, held %v", out.Guards, out.Held)
	}
	if _, err := catalog.ConfirmGuard(t.Context(), b.db, "t1", b.now, nil); err != nil {
		t.Fatal(err)
	}
	if guards, held := b.dryGuards(); len(guards) != 0 {
		t.Errorf("guards %+v, held %v", guards, held)
	}
}

// A dry run counts, of the copies gone from a disk, those a real pass counts: not one behind its file's rename, and
// those after it (specs.md §15.6, §15.12).
func TestADryRunCountsNoCopyBehindARename(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, name := range []string{"a", "c", "k", "m", "z"} {
		b.write("t1", name, "x")
		b.write("t2", name, "x")
	}
	b.scan(true)
	b.ro[b.dirs["t2"]] = true
	b.rename("t1", "a", "a2")
	b.rename("t1", "c", "c2")
	b.settle()
	b.scan(true)
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't2' AND old_lpath IS NOT NULL"); got != 2 {
		t.Fatalf("%d copies behind on t2", got)
	}
	delete(b.ro, b.dirs["t2"])
	for _, name := range []string{"a", "c", "k", "m"} {
		b.remove("t2", name)
	}
	b.config = reconfigured(t, b, "files = 1\npercent = \"100%\"\n")
	if guards, held := b.dryGuards(); !slices.Equal(guards, []GuardLine{{Disk: "t2", Kind: GuardDeletions, Count: 2}}) || !held {
		t.Errorf("guards %+v, held %v", guards, held)
	}
}

// A dry run weighs the copies gone that leave something to send to the trash, by their share of the disk's copies:
// three of four trip a guard of 50 %; gone from every disk, they leave nothing, and trip nothing (specs.md §15.6).
func TestADryRunWeighsWhatTheCopiesGoneLeave(t *testing.T) {
	for _, tc := range []struct {
		name  string
		disks []string
		want  []GuardLine
	}{
		{"something left", []string{"t1"}, []GuardLine{{Disk: "t1", Kind: GuardDeletions, Count: 3}}},
		{"nothing left", []string{"t1", "t2"}, nil},
	} {
		b := newBench(t, "t1", "t2")
		for _, name := range []string{"a", "b", "c", "k"} {
			b.write("t1", name, "x")
			b.write("t2", name, "x")
		}
		b.scan(true)
		for _, id := range tc.disks {
			for _, name := range []string{"a", "b", "c"} {
				b.remove(id, name)
			}
		}
		b.config = reconfigured(t, b, "files = 1000\npercent = \"50%\"\n")
		if guards, _ := b.dryGuards(); !slices.Equal(guards, tc.want) {
			t.Errorf("%s: guards %+v", tc.name, guards)
		}
	}
}

// A deletion is decided past a copy pending on a disk that comes first, which is nothing on its disk yet: its work waits
// for the replication window (specs.md §14.1, §15.5).
func TestADeletionGoesPastAPendingCopy(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 2\nsettle = \"0s\"\nmode = \"scheduled\"\n"+windowClosed, "t1", "t2", "t3")
	for _, id := range []string{"t2", "t3"} {
		b.write(id, "a", "x")
	}
	b.scan(true)
	b.pass()
	if got := b.text("SELECT state FROM copies WHERE disk_id = 't1'"); got != "pending" {
		t.Fatalf("the copy on t1 is %q", got)
	}
	b.remove("t2", "a")
	if out := b.settle(); !slices.Contains(out.Decisions, Decision{Path: "a", Kind: "deleted"}) {
		t.Errorf("%+v", out)
	}
}

// A copy a refused rename leaves counts for its disk's guard only where its file is good at its target: a copy there
// verified, on a disk this pass reads (specs.md §15.3, §15.6).
func TestARefusedCopyCountsOnlyWhereItsFileIsGood(t *testing.T) {
	b := ntfsPool2(t)
	b.exec("UPDATE copies SET verified_ns = NULL WHERE disk_id = 't1'")
	c := reconfigured(t, b, "files = 1\npercent = \"100%\"\n")
	c.Disks[1].FS = names.NTFS
	b.config = c
	if out := b.pass(); len(out.Guards) != 0 {
		t.Errorf("guards %+v", out.Guards)
	}
}

// The link guard keeps in step the links of a disk a light pass spares once it wrote to it, as it is awake then: the
// replica it made there has its link at once (linkGuard; specs.md §15.13, §17).
func TestALightPassLinksAReplicaItMadeOnASparedDisk(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n[trash]\nlink_guard = true\n", "t1", "t2")
	b.write("t1", "a", "content")
	b.scan(false)
	b.passOn("t1")
	if !b.exists("t2", "media/a") {
		t.Fatal("a was not copied to t2")
	}
	if got := b.links("t2"); len(got) != 1 {
		t.Errorf("the links on t2: %v", got)
	}
}

// The link guard, turned on, makes no link on a disk a light pass spares and never opens, which it leaves asleep, and
// goes on past it to the disk the pass walked (linkGuard; specs.md §15.13, §17).
func TestALightPassLinksNothingOnADiskItNeverOpened(t *testing.T) {
	b := newBenchWith(t, "", "t1", "t2")
	b.write("t1", "a", "content")
	b.write("t2", "a", "content")
	b.scan(true)
	b.pass()
	b.reconfigure("[trash]\nlink_guard = true\n")
	b.passOn("t2")
	if one, two := b.links("t1"), b.links("t2"); len(one) != 0 || len(two) != 1 {
		t.Errorf("the links on t1: %v; on t2: %v", one, two)
	}
}

// A dry run counts for the guard each deletion its look found, past a copy below a folder it could not read, which says
// nothing (countUnwritten; specs.md §15.6, §15.12).
func TestADryRunCountsADeletionPastACopyItCouldNotReach(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, name := range []string{"X/f", "b", "k"} {
		b.write("t1", name, "x")
		b.write("t2", name, "x")
	}
	b.scan(true)
	b.config = reconfigured(t, b, "files = 0\npercent = \"100%\"\n")
	b.remove("t1", "b")
	b.walkFail[b.dirs["t1"]] = func(call, name string) error {
		if call == "opendir" && name == "X" {
			return syscall.EACCES
		}
		return nil
	}
	guards, held := b.dryGuards()
	if want := []GuardLine{{Disk: "t1", Kind: GuardDeletions, Count: 1}}; !slices.Equal(guards, want) || !held {
		t.Errorf("guards %+v, held %v", guards, held)
	}
}

// A guard answered decides what its answer covers, whose copy then waits in the trash queue while the guard stays
// tripped, and holds a deletion found after the answer: its row stays, and no copy of it is queued (heldBy; specs.md
// §15.6).
func TestAGuardAnsweredHoldsADeletionAfterItsAnswer(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, name := range []string{"a", "b", "k"} {
		b.write("t1", name, "x")
		b.write("t2", name, "x")
	}
	b.scan(true)
	b.config = reconfigured(t, b, "files = 0\npercent = \"100%\"\n")
	b.remove("t1", "a")
	if b.settle(); !b.exists("t2", "media/a") {
		t.Fatal("the guard let a's deletion go")
	}
	if _, err := catalog.ConfirmGuard(t.Context(), b.db, "t1", b.now, nil); err != nil {
		t.Fatal(err)
	}
	b.now += 1_000_000_000
	b.remove("t1", "b")
	out := b.settle()
	if on := b.disksOf("a"); on != "t2" {
		t.Errorf("the answer did not decide a's deletion: its copies are on %q", on)
	}
	queued := b.count("SELECT count(*) FROM jobs WHERE kind = 'trash'")
	if on := b.disksOf("b"); !out.Held || on != "t1, t2" || queued != 1 || !b.exists("t2", "media/b") {
		t.Errorf("b's deletion went past the guard: held %v, copies on %q, %d copies queued for the trash", out.Held, on, queued)
	}
}

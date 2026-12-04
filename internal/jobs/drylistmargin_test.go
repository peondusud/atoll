package jobs

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/internal/trash"
)

// dryPass runs a dry run of a pass.
func (b *bench) dryPass() *Outcome {
	b.t.Helper()
	out, err := Run(b.t.Context(), b.db, b.config, b, false)
	if err != nil {
		b.t.Fatal(err)
	}
	return out
}

// trashesOf gives the trash operations of an outcome.
func trashesOf(out *Outcome) []Operation {
	var list []Operation
	for _, op := range out.Operations {
		if op.Kind == KindTrash {
			list = append(list, op)
		}
	}
	return list
}

// A dry run lists no trash job that a guard rejected canceled: the copies a refused rename would send are told never to
// go (specs.md §15.6).
func TestADryRunListsNoTrashJobCanceled(t *testing.T) {
	b := ntfsPool2(t)
	c := reconfigured(t, b, "files = 1\npercent = \"100%\"\n")
	c.Disks[1].FS = names.NTFS
	b.config = c
	if out := b.pass(); !out.Held {
		t.Fatalf("the guard did not trip: %+v", out)
	}
	refused, err := RefusedCopies(t.Context(), b.db, &b.config.Disks[1])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.RejectGuard(t.Context(), b.db, "t2", b.now, refused); err != nil {
		t.Fatal(err)
	}
	if got := b.count("SELECT count(*) FROM jobs WHERE kind = 'trash' AND state = 'canceled'"); got != 2 {
		t.Fatalf("%d trash jobs canceled", got)
	}
	if got := trashesOf(b.dryPass()); len(got) != 0 {
		t.Errorf("the dry run lists %+v", got)
	}
}

// A dry run whose decision drops the row of a copy gone lists no trash job queued for that copy: a real pass's
// decision drops the row, and the job then has nothing to send (specs.md §15.12).
func TestADryRunListsNoTrashJobOfACopyItDrops(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "a", "a")
		b.write(id, "k", "k")
	}
	b.scan(true)
	b.now += 60_000_000_000
	b.ro[b.dirs["t2"]] = true
	b.ro[b.dirs["t3"]] = true
	b.remove("t1", "a")
	b.pass()
	b.now += 31_000_000_000
	b.pass()
	if got := b.count("SELECT count(*) FROM jobs WHERE kind = 'trash' AND state = 'queued'"); got != 2 {
		t.Fatalf("%d trash jobs queued", got)
	}
	b.remove("t2", "a")
	b.pass()
	b.now += 31_000_000_000
	want := []Operation{{Disk: "t3", Kind: KindTrash, Path: "a", Reason: reasonDeleted, Outcome: OutcomeUnavailable}}
	if got := trashesOf(b.dryPass()); !slices.Equal(got, want) {
		t.Errorf("%+v, want %+v", got, want)
	}
}

// A dry run that lists the overwrite of a stale copy queued again after its decision lists the trash jobs queued after
// it too (specs.md §15.4, §15.12).
func TestADryRunListsTheJobsAfterAnOverwriteQueuedAgain(t *testing.T) {
	b := pool(t)
	b.write("t1", "k", "k")
	b.write("t2", "k", "k")
	b.scan(true)
	b.ro[b.dirs["t2"]] = true
	b.awayWhileModified()
	b.remove("t1", "k")
	b.pass()
	b.now += 31_000_000_000
	b.pass()
	b.rename("t1", "a", "b")
	b.pass()
	b.now += 30_000_000_000
	b.ro[b.dirs["t2"]] = false
	want := []Operation{
		{Disk: "t2", Kind: KindTrash, Path: "b", Reason: catalog.ReasonOverwritten, Outcome: OutcomeToTrash},
		{Disk: "t2", Kind: KindTrash, Path: "k", Reason: reasonDeleted, Outcome: OutcomeToTrash},
	}
	if got := trashesOf(b.dryPass()); !slices.Equal(got, want) {
		t.Errorf("%+v, want %+v", got, want)
	}
}

// A dry run lists no overwrite queued again after its decision that would not stand: that of a file in conflict, whose
// versions are all kept (specs.md §15.4, §15.7).
func TestADryRunListsNoOverwriteQueuedAgainOfAFileInConflict(t *testing.T) {
	b := pool(t)
	b.ro[b.dirs["t2"]] = true
	b.awayWhileModified()
	b.rename("t1", "a", "b")
	b.pass()
	b.now += 30_000_000_000
	b.ro[b.dirs["t2"]] = false
	b.exec("UPDATE files SET state = 'conflict'")
	if got := trashesOf(b.dryPass()); len(got) != 0 {
		t.Errorf("the dry run lists %+v", got)
	}
}

// A dry run lists a folder job past one that waits for a job whose look failed: it has nothing to do with them
// (specs.md §15.12).
func TestADryRunListsAFolderJobPastOneThatWaits(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, name := range []string{"a/x", "c/y", "y/q"} {
		b.write("t1", name, "x")
		b.write("t2", name, "x")
	}
	b.scan(false)
	mount := b.dirs["t2"]
	b.gone[mount] = true
	b.rename("t1", "c", "d")
	b.settle()
	if err := os.Mkdir(filepath.Join(b.dirs["t1"], "media", "c"), 0o755); err != nil {
		t.Fatal(err)
	}
	b.rename("t1", "a", "c/a2")
	b.rename("t1", "y", "y2")
	b.settle()
	b.gone[mount] = false
	b.fail[mount] = func(call, name string) error {
		if call == "stat" && name == "d" {
			return syscall.EACCES
		}
		return nil
	}
	dry := b.dryPass()
	for path, want := range map[string]string{"c": trash.OutcomeIOError, "a": "", "y": OutcomeToRename} {
		if got := outcomeOf(dry, KindFolder, path); got != want {
			t.Errorf("%s: %q, want %q (%+v)", path, got, want, dry.Operations)
		}
	}
}

// A dry run lists the trash of the copies a disk refused to rename before, which the guard counted: a real pass sends
// them there (specs.md §15.3).
func TestADryRunListsTheTrashOfCopiesRefusedAgain(t *testing.T) {
	b := ntfsPool2(t)
	want := []Operation{
		{Disk: "t2", Kind: KindTrash, Path: "a", Reason: reasonRenamed, Outcome: OutcomeToTrash},
		{Disk: "t2", Kind: KindTrash, Path: "c", Reason: reasonRenamed, Outcome: OutcomeToTrash},
	}
	if got := trashesOf(b.dryPass()); !slices.Equal(got, want) {
		t.Errorf("%+v, want %+v", got, want)
	}
}

// A dry run lists no trash for a copy a disk refuses to rename for the first time: the guard has not counted it, and it
// waits for the next pass (specs.md §15.3).
func TestADryRunListsNoTrashForACopyRefusedFirst(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.config.Disks[1].FS = names.NTFS
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a", "x")
	}
	b.scan(true)
	b.rename("t1", "a", "a:b")
	b.pass()
	b.now += 31_000_000_000
	dry := b.dryPass()
	if got := outcomeOf(dry, KindRename, "a"); got != trash.OutcomeNameRefused {
		t.Fatalf("the rename: %q (%+v)", got, dry.Operations)
	}
	if got := trashesOf(dry); len(got) != 0 {
		t.Errorf("the dry run lists %+v", got)
	}
}

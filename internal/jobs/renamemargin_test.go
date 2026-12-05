package jobs

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/internal/trash"
)

// A folder job that fails for now holds back only what waits for it, a job that lands in it and the copies below it:
// a folder job and a copy's rename that have nothing to do with it run in the same pass (specs.md §15.12).
func TestAFolderJobThatFailsHoldsOnlyWhatWaitsForIt(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "A/a1", "a1")
		b.write(id, "B/b1", "b1")
		b.write(id, "C/c1", "c1")
		b.write(id, "z", "z")
	}
	b.scan(true)
	b.now += 60_000_000_000
	b.mkdir("t1", "P")
	b.rename("t1", "A", "P/Y")
	b.rename("t1", "B", "P/Y/B")
	b.rename("t1", "C", "R")
	b.rename("t1", "z", "z2")
	b.pass()
	b.now += 31_000_000_000
	// A to P/Y fails, as P cannot be made; B lands in it, and waits with it.
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call == "mkdir" && name == "P" {
			return syscall.EACCES
		}
		return nil
	}
	b.pass()
	for _, path := range []string{"media/R/c1", "media/z2"} {
		if !b.exists("t2", path) {
			t.Errorf("t2 has no %s", path)
		}
	}
	for _, path := range []string{"media/C/c1", "media/z"} {
		if b.exists("t2", path) {
			t.Errorf("t2 still has %s", path)
		}
	}
}

// A disk lost at a rename says of each rename left on it that it waits for the disk, the last one too (specs.md
// §15.12).
func TestADiskLostAtARenameListsEachRenameLeft(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		for _, name := range []string{"p", "q", "r"} {
			b.write(id, name, name)
		}
	}
	b.scan(true)
	b.now += 60_000_000_000
	for _, name := range []string{"p", "q", "r"} {
		b.rename("t1", name, name+"2")
	}
	b.pass()
	b.now += 31_000_000_000
	b.fail[b.dirs["t2"]] = func(call, _ string) error {
		if call == "rename" {
			return syscall.EIO
		}
		return nil
	}
	out := b.pass()
	for _, path := range []string{"q", "r"} {
		if got := outcomeOf(out, KindRename, path); got != OutcomeUnavailable {
			t.Errorf("%s: %q (%+v)", path, got, out.Operations)
		}
	}
}

// The folder a copy's rename makes on a disk takes its mode from a disk this pass looked at that holds it: one away is
// passed over for the next (specs.md §15.12).
func TestAFolderMadeForARenamePassesOverADiskAway(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "a", "a")
	}
	b.scan(true)
	b.now += 60_000_000_000
	for _, id := range []string{"t1", "t3"} {
		b.mkdir(id, "N")
		if err := os.Chmod(filepath.Join(b.dirs[id], "media", "N"), 0o751); err != nil {
			t.Fatal(err)
		}
		b.rename(id, "a", "N/a")
	}
	b.ro[b.dirs["t2"]] = true
	b.pass()
	b.now += 31_000_000_000
	b.pass()
	delete(b.ro, b.dirs["t2"])
	b.gone[b.dirs["t1"]] = true
	out := b.pass()
	if got := outcomeOf(out, KindRename, "a"); got != OutcomeRenamed {
		t.Fatalf("the rename on t2: %q (%+v)", got, out.Operations)
	}
	st, err := os.Stat(filepath.Join(b.dirs["t2"], "media", "N"))
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Mode().Perm(); got != 0o751 {
		t.Errorf("N is %o on t2, not as on t3", got)
	}
}

// A copy gone from its old name, with another file at its target, is not taken for one already there: the next walk
// says what became of it (specs.md §15.12).
func TestACopyGoneWithAnotherFileAtItsTargetIsNotAlreadyThere(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "a", "a")
	b.write("t2", "a", "a")
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t1", "a", "b")
	b.pass()
	b.now += 31_000_000_000
	mount := b.dirs["t2"]
	done := false
	b.fail[mount] = func(call, name string) error {
		if call == "stat" && name == "a" && !done {
			done = true
			if err := os.Remove(filepath.Join(mount, "media", "a")); err != nil {
				t.Error(err)
			}
			if err := os.WriteFile(filepath.Join(mount, "media", "b"), []byte("another"), 0o644); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	out := b.pass()
	if !done {
		t.Fatal("the pass never looked at a on t2")
	}
	if got := outcomeOf(out, KindRename, "a"); got != "" {
		t.Errorf("the rename: %q (%+v)", got, out.Operations)
	}
	if got := b.readMedia("t2", "b"); got != "another" {
		t.Errorf("b on t2 holds %q", got)
	}
}

// A folder's rename whose old name is a file by the time it runs is no folder's operation: nothing is said of it, and
// its copies follow one by one (specs.md §15.12).
func TestAFolderJobFindingAFileAtItsNameIsNoOperation(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "D/x", "x")
		b.write(id, "k", "k")
	}
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t1", "D", "E")
	b.pass()
	b.now += 31_000_000_000
	mount := b.dirs["t2"]
	done := false
	b.fail[mount] = func(call, name string) error {
		if call == "stat" && name == "D" && !done {
			done = true
			if err := os.RemoveAll(filepath.Join(mount, "media", "D")); err != nil {
				t.Error(err)
			}
			if err := os.WriteFile(filepath.Join(mount, "media", "D"), []byte("a file"), 0o644); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	out := b.pass()
	if !done {
		t.Fatal("the pass never looked at D on t2")
	}
	if got := outcomeOf(out, KindFolder, "D"); got != "" {
		t.Errorf("the folder's operation: %q (%+v)", got, out.Operations)
	}
	if got := b.readMedia("t2", "D"); got != "a file" {
		t.Errorf("D on t2 holds %q", got)
	}
}

// A copy whose folder a walk could not read is not seen as edited: its refused rename leaves its file as it is, not in
// conflict (specs.md §15.3).
func TestARefusedRenameOfACopyNotSeenIsNoConflict(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.config.Disks[1].FS = names.NTFS
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "X/a", "x")
		b.write(id, "k", "k")
	}
	b.scan(true)
	b.rename("t1", "X/a", "X/a:b")
	b.pass()
	b.now += 31_000_000_000
	b.walkFail[b.dirs["t2"]] = func(call, name string) error {
		if call == "opendir" && name == "X" {
			return syscall.EACCES
		}
		return nil
	}
	b.pass()
	if got := b.text("SELECT state FROM files WHERE lpath = CAST(? AS BLOB)", "X/a:b"); got != "ok" {
		t.Errorf("the file is %s", got)
	}
}

// A guard tripped holds the copies a refused rename would send: none of them is queued for the trash (specs.md §15.3,
// §15.6).
func TestATrippedGuardQueuesNoRefusedCopy(t *testing.T) {
	b := ntfsPool2(t)
	c := reconfigured(t, b, "files = 1\npercent = \"100%\"\n")
	c.Disks[1].FS = names.NTFS
	b.config = c
	if out := b.pass(); !out.Held {
		t.Fatalf("the guard did not trip: %+v", out)
	}
	if got := b.count("SELECT count(*) FROM jobs WHERE kind = 'trash'"); got != 0 {
		t.Errorf("%d trash jobs", got)
	}
	for _, path := range []string{"media/a", "media/c"} {
		if !b.exists("t2", path) {
			t.Errorf("t2 has no %s", path)
		}
	}
}

// Of the copies a disk refuses to rename, one refused for the first time waits for the next pass, and the others go to
// the trash all the same, those after it too (specs.md §15.3).
func TestARefusedCopyThatWaitsHoldsBackNoOther(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.config.Disks[1].FS = names.NTFS
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a", "x")
		b.write(id, "c", "y")
	}
	b.scan(true)
	b.rename("t1", "c", "c:d")
	b.pass()
	b.now += 31_000_000_000
	b.scan(true)
	b.rename("t1", "a", "a:b")
	// c refused a first time.
	b.pass()
	b.now += 31_000_000_000
	b.scan(true)
	// a refused a first time, before c by its place, and c a second time.
	b.pass()
	if !b.exists("t2", "media/a") {
		t.Error("a went at its first refusal")
	}
	if b.exists("t2", "media/c") {
		t.Error("c stayed past its second refusal")
	}
}

// An exchange of two names never runs on a disk lost in the round that found them stuck: their renames are not even
// journaled (specs.md §15.12).
func TestNoExchangeOnADiskLostInTheRound(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a", "the file at a")
		b.write(id, "b", "the file at b, longer")
		b.write(id, "z", "z")
	}
	b.scan(true)
	b.rename("t1", "a", "c")
	b.rename("t1", "b", "a")
	b.rename("t1", "c", "b")
	b.rename("t1", "z", "z2")
	b.pass()
	b.now += 30_000_000_000
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call == "rename" && (name == "z" || name == "z2") {
			return syscall.EIO
		}
		return nil
	}
	out := b.pass()
	for _, path := range []string{"a", "b"} {
		if got := outcomeOf(out, KindRename, path); got != trash.OutcomePathTaken {
			t.Errorf("%s: %q (%+v)", path, got, out.Operations)
		}
	}
	if got := b.count("SELECT count(*) FROM ops WHERE disk_id = 't2' AND CAST(path AS TEXT) IN ('a', 'b')"); got != 0 {
		t.Errorf("%d operations journaled for a and b", got)
	}
	if b.readMedia("t2", "a") != "the file at a" || b.readMedia("t2", "b") != "the file at b, longer" {
		t.Error("t2's a and b were exchanged")
	}
}

// A trash job left on a disk that cannot be written to, whose copy a decision dropped since, is not reported: nothing
// is there for it to send (specs.md §15.5, §15.12). A dry run lists it no more, the disk writable again.
func TestATrashJobWithNoCopyLeftIsNotReported(t *testing.T) {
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
	b.remove("t2", "a")
	b.pass()
	b.now += 31_000_000_000
	out := b.pass()
	want := []Operation{{Disk: "t3", Kind: KindTrash, Path: "a", Reason: reasonDeleted, Outcome: OutcomeUnavailable}}
	if !slices.Equal(out.Operations, want) {
		t.Errorf("%+v, want %+v", out.Operations, want)
	}
	delete(b.ro, b.dirs["t2"])
	dry, err := Run(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(dry.Operations, want) {
		t.Errorf("the dry run: %+v, want %+v", dry.Operations, want)
	}
}

package jobs

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/names"
)

// ntfsPool2 is ntfsPool with two renames t2 refuses, a to a:b and c to c:d, settled.
func ntfsPool2(t *testing.T) *bench {
	t.Helper()
	b := newBench(t, "t1", "t2")
	b.config.Disks[1].FS = names.NTFS
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a", "x")
		b.write(id, "c", "y")
	}
	b.scan(true)
	b.rename("t1", "a", "a:b")
	b.rename("t1", "c", "c:d")
	out := b.settle()
	for _, path := range []string{"a", "c"} {
		if got := outcomeOf(out, KindRename, path); got != "name-refused" {
			t.Fatalf("%s: outcome %q (%+v)", path, got, out)
		}
	}
	b.scan(true)
	return b
}

func refusedPlaces(t *testing.T, b *bench) []string {
	t.Helper()
	list, err := RefusedCopies(t.Context(), b.db, &b.config.Disks[1])
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range list {
		out = append(out, r.Place)
	}
	return out
}

// RefusedCopies gives each copy a refused rename could send to the trash, past one that is not: one with a job already,
// one not verified, one whose file is in conflict (specs.md §15.3, §15.6).
func TestRefusedCopiesGoPastOnesThatAreNot(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(b *bench)
	}{
		{"a job already", func(b *bench) {
			if err := catalog.QueueRenamedJob(t.Context(), b.db, b.fileID("a:b"), "t2"); err != nil {
				t.Fatal(err)
			}
		}},
		{"not verified", func(b *bench) {
			b.exec("UPDATE copies SET verified_ns = NULL WHERE disk_id = 't2' AND file_id = ?", b.fileID("a:b"))
		}},
		{"in conflict", func(b *bench) { b.exec("UPDATE files SET state = 'conflict' WHERE id = ?", b.fileID("a:b")) }},
	} {
		b := ntfsPool2(t)
		if got := refusedPlaces(t, b); !slices.Equal(got, []string{"a", "c"}) {
			t.Fatalf("%s: before, %q", tc.name, got)
		}
		tc.do(b)
		if got := refusedPlaces(t, b); !slices.Equal(got, []string{"c"}) {
			t.Errorf("%s: %q, want c alone", tc.name, got)
		}
	}
}

// RefusedCopies goes past a rename that waits for no refusal, only for its disk (specs.md §15.3).
func TestRefusedCopiesGoPastARenameThatIsNotRefused(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.config.Disks[1].FS = names.NTFS
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a", "x")
		b.write(id, "c", "y")
	}
	b.scan(true)
	b.ro[b.dirs["t2"]] = true
	b.rename("t1", "a", "a2")
	b.rename("t1", "c", "c:d")
	b.settle()
	b.scan(true)
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't2' AND old_lpath IS NOT NULL"); got != 2 {
		t.Fatalf("%d copies behind on t2", got)
	}
	if got := refusedPlaces(t, b); !slices.Equal(got, []string{"c"}) {
		t.Errorf("%q, want c alone", got)
	}
}

// A rename a disk refuses makes no conflict of a copy that did not change: it waits, or goes to the trash once the
// guard counted it (specs.md §15.3, §15.12).
func TestARefusedRenameOfACopyUnchangedIsNoConflict(t *testing.T) {
	b := ntfsPool(t)
	b.pass()
	if got := b.text("SELECT group_concat(state) FROM files"); got != "ok,ok" {
		t.Errorf("the files are %s", got)
	}
}

// A light pass that spares a disk with nothing to do works on the disks after it; one with a rename and a copy to send
// to the trash, both left from an earlier pass, is worked on too (specs.md §15.13).
func TestALightPassWorksOnWhatWaits(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a", "x")
		b.write(id, "x", "y")
	}
	b.scan(true)
	// On t2, its work left by a pass that could not write there.
	b.ro[b.dirs["t2"]] = true
	b.rename("t1", "a", "b")
	b.settle()
	delete(b.ro, b.dirs["t2"])
	b.passOn("t2")
	if !b.exists("t2", "media/b") || b.exists("t2", "media/a") {
		t.Error("t2's rename waits still, past t1 spared")
	}

	// On t1, spared, a rename and a deletion left from a pass that could not write there.
	b.ro[b.dirs["t1"]] = true
	b.rename("t2", "b", "c")
	b.remove("t2", "x")
	b.settle()
	delete(b.ro, b.dirs["t1"])
	b.passOn("t2")
	if !b.exists("t1", "media/c") || b.exists("t1", "media/x") {
		t.Error("t1's work waits still")
	}
}

// A dry run lists a rename past a copy a folder's rename carries (specs.md §15.12).
func TestADryRunListsARenamePastACopyAFolderCarries(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "F/x", "x")
		b.write(id, "y", "y")
	}
	b.scan(true)
	b.rename("t1", "F", "G")
	b.rename("t1", "y", "z")
	b.pass()
	b.now += 30_000_000_000
	out, err := Run(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, op := range out.Operations {
		if op.Disk == "t2" && (op.Kind == KindRename || op.Kind == KindFolder) {
			got = append(got, op.Kind+":"+op.Path+">"+op.To)
		}
	}
	if want := []string{KindFolder + ":F>G", KindRename + ":y>z"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

// A refused copy is one a guard command could send to the trash only while a copy at the file's own name stands on
// another disk that is there. A copy the same rename left behind on a third disk, verified and at hand, is no such
// copy: with the renamed copy's disk away, neither of the two is given, each being all the other has (specs.md §15.3,
// §15.6; invariant 1).
func TestARefusedCopyIsNotGivenForACopyLeftBehindToo(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	b.config.Disks[1].FS = names.NTFS
	b.config.Disks[2].FS = names.NTFS
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "a", "x")
	}
	b.scan(true)
	b.rename("t1", "a", "a:b")
	b.settle()
	b.scan(true)
	if got := b.count("SELECT count(*) FROM copies WHERE old_lpath IS NOT NULL AND verified_ns IS NOT NULL"); got != 2 {
		t.Fatalf("%d verified copies behind", got)
	}
	given := func() (n []int) {
		for _, i := range []int{1, 2} {
			list, err := RefusedCopies(t.Context(), b.db, &b.config.Disks[i])
			if err != nil {
				t.Fatal(err)
			}
			n = append(n, len(list))
		}
		return n
	}
	if got := given(); !slices.Equal(got, []int{1, 1}) {
		t.Fatalf("with the renamed copy's disk there: %v refused copies on t2 and t3, want one each", got)
	}
	b.exec("UPDATE disks SET state = 'missing' WHERE id = 't1'")
	if got := given(); !slices.Equal(got, []int{0, 0}) {
		t.Errorf("with the renamed copy's disk away: %v refused copies on t2 and t3, want none", got)
	}
}

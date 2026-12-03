package jobs

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/watch"
)

// A pass limited to one disk looks again at the name of a copy gone from another, and only at it: the clock of that
// copy runs out by a look (specs.md §15.13).
func TestALightPassLooksAgainAtACopyGoneElsewhere(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, name := range []string{"a", "k"} {
		b.write("t1", name, "x")
		b.write("t2", name, "x")
	}
	b.scan(true)
	b.remove("t2", "a")
	b.pass()
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't2' AND gone_kind = 'gone'"); got != 1 {
		t.Fatalf("%d copies gone on t2", got)
	}
	if line := lineOf(b.passOn("t1"), "t2"); line == nil || !line.Walked || !line.Partial {
		t.Errorf("t2: %+v", line)
	}
}

// A pass limited to one disk walks whole a disk where a copy moved, and goes on to look again at a copy gone from a
// disk after it (specs.md §15.13).
func TestALightPassGoesPastADiskWalkedWhole(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	for _, name := range []string{"a", "k"} {
		for _, id := range []string{"t1", "t2", "t3"} {
			b.write(id, name, "x")
		}
	}
	b.scan(true)
	b.rename("t2", "k", "k2")
	b.remove("t3", "a")
	b.pass()
	if got := b.text("SELECT group_concat(disk_id || ' ' || gone_kind, ', ') FROM (SELECT * FROM copies WHERE gone_kind IS NOT NULL ORDER BY disk_id)"); got != "t2 moved, t3 gone" {
		t.Fatalf("copies with a clock: %s", got)
	}
	out := b.passOn("t1")
	if line := lineOf(out, "t2"); line == nil || !line.Walked || line.Partial {
		t.Errorf("t2: %+v", line)
	}
	if line := lineOf(out, "t3"); line == nil || !line.Walked || !line.Partial {
		t.Errorf("t3: %+v", line)
	}
}

// A stale copy that lost its trash job gets it again on the disk that comes first too (specs.md §15.4).
func TestAStaleCopyOnTheFirstDiskGetsItsJobAgain(t *testing.T) {
	b := pool(t)
	b.gone[b.dirs["t1"]] = true
	b.changeAgain("t2", "a", "longer")
	b.now = b.ctimeOf("t2", "a") + settleNS
	b.pass()
	delete(b.gone, b.dirs["t1"])
	b.exec("DELETE FROM jobs")
	b.settle()
	if b.read("t1", "a") != "longer" {
		t.Errorf("the stale copy is not made again: %s", b.staleState())
	}
}

// Stale copies that lost their trash jobs get them again past one that someone changed, which a decision is made of
// first (specs.md §15.4).
func TestStaleCopiesGetTheirJobsAgainPastOneThatChanged(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, name := range []string{"a", "b"} {
		b.write("t1", name, "x")
		b.write("t2", name, "x")
	}
	b.scan(true)
	b.gone[b.dirs["t2"]] = true
	b.changeAgain("t1", "a", "longer")
	b.changeAgain("t1", "b", "longer")
	b.now = max(b.ctimeOf("t1", "a"), b.ctimeOf("t1", "b")) + settleNS
	b.pass()
	delete(b.gone, b.dirs["t2"])
	b.changeAgain("t2", "a", "mine")
	b.exec("DELETE FROM jobs")
	b.pass()
	if b.read("t2", "b") != "longer" {
		t.Errorf("the stale copy of b is not made again: %s", b.staleState())
	}
	if b.read("t2", "a") != "mine" {
		t.Error("an edit went")
	}
}

// A deletion writes, for the guard, a copy-gone event for each copy gone whose row goes: something left to send to the
// trash where another copy stands, nothing where every copy went; and no copy-kept, which says a deletion did not reach
// a copy (specs.md §15.5, §15.6).
func TestADeletionsEventsSayWhatItLeaves(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, name := range []string{"a", "b", "k"} {
		b.write("t1", name, "x")
		b.write("t2", name, "x")
	}
	b.scan(true)
	b.remove("t1", "a")
	b.remove("t1", "b")
	b.remove("t2", "b")
	b.settle()
	nothingLeft := "SELECT count(*) FROM events WHERE kind = 'copy-gone' AND COALESCE(json_extract(data, '$.nothing_left'), 0) = ?"
	if left, none := b.count(nothingLeft, 0), b.count(nothingLeft, 1); left != 1 || none != 2 {
		t.Errorf("copy-gone: %d with something left, %d with nothing", left, none)
	}
	if got := b.count("SELECT count(*) FROM events WHERE kind = 'copy-kept'"); got != 0 {
		t.Errorf("%d copy-kept", got)
	}
}

// A pass whose decisions change nothing applies none: a deletion that waits for its debounce reaches no point of a
// decision's (specs.md §15.5, §15.12).
func TestAPassWhoseDecisionsWaitAppliesNothing(t *testing.T) {
	b := pool(t)
	b.remove("t1", "a")
	b.at["decided"] = func() { t.Error("a pass whose decisions wait applied them") }
	if out := b.pass(); len(out.Decisions) != 0 {
		t.Errorf("%+v", out.Decisions)
	}
}

// A copy renamed by a user is the user's from then on, beside a copy the rename reaches later; renamed on every disk,
// each copy stays whoever's it was (specs.md §15.12).
func TestARenamedCopyIsTheUsersBesideOneItReachesLater(t *testing.T) {
	for _, tc := range []struct {
		name string
		on   []string
		want string
	}{
		{"on t2 alone", []string{"t2"}, "user"},
		{"on both", []string{"t1", "t2"}, "atoll"},
	} {
		b := pool(t)
		b.exec("UPDATE copies SET created_by = 'atoll' WHERE disk_id = 't2'")
		for _, id := range tc.on {
			b.rename(id, "a", "b")
		}
		b.settle()
		if got := b.text("SELECT created_by FROM copies WHERE disk_id = 't2'"); got != tc.want {
			t.Errorf("%s: the copy on t2 is made by %s", tc.name, got)
		}
	}
}

// A copy renamed to another name than the file's becomes a file of its own, which keeps the hash of the file it comes
// from, read against it or not, as the file is in no conflict; the copies after it follow the file's rename (specs.md
// §4, §15.12).
func TestACopyRenamedElsewhereKeepsItsHash(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "a", "x")
	}
	b.scan(true)
	b.exec("UPDATE copies SET verified_ns = NULL")
	b.rename("t1", "a", "b")
	b.rename("t2", "a", "c")
	b.settle()
	if got := b.text("SELECT blake3 IS NOT NULL FROM files WHERE lpath = ?", []byte("c")); got != "1" {
		t.Errorf("the file at c has a hash: %s", got)
	}
	if !b.exists("t3", "media/b") && !b.exists("t3", "media/c") {
		t.Error("the copy on t3 did not follow")
	}
}

// A pass lists the disks a later walk must see again: one where a changed copy waits for its settle, past a copy gone
// there; not one where copies are only gone (specs.md §15.13).
func TestAPassListsTheDisksWhereAChangeWaits(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit bool
		want []string
	}{
		{"a change past a copy gone", true, []string{"t1"}},
		{"a copy gone alone", false, nil},
	} {
		b := newBench(t, "t1", "t2")
		for _, name := range []string{"a", "b", "k"} {
			b.write("t1", name, "x")
			b.write("t2", name, "x")
		}
		b.scan(true)
		b.remove("t1", "a")
		if tc.edit {
			b.changeAgain("t1", "b", "longer")
		}
		if out := b.pass(); !slices.Equal(out.WaitDisks, tc.want) {
			t.Errorf("%s: %v", tc.name, out.WaitDisks)
		}
	}
}

// A pass limited to one disk lists it to see again where a changed copy waits, past a disk it spared (specs.md §15.13).
func TestALightPassListsTheDiskItWalkedPastOneSpared(t *testing.T) {
	b := pool(t)
	b.changeAgain("t2", "a", "longer")
	if out := b.passOn("t2"); !slices.Equal(out.WaitDisks, []string{"t2"}) {
		t.Errorf("%v", out.WaitDisks)
	}
}

// A look limited to names gives again the names of the changed copies that wait, each once, past one whose change it
// decided (specs.md §15.13).
func TestALookByNamesGivesAgainTheChangesThatWait(t *testing.T) {
	b := newBenchWith(t, "[[rule]]\nlabel = \"now\"\npath = \"a\"\nsettle = \"0s\"\n", "t1", "t2")
	for _, name := range []string{"a", "b", "c"} {
		b.write("t1", name, "x")
		b.write("t2", name, "x")
	}
	b.scan(true)
	for _, name := range []string{"a", "b", "c"} {
		b.changeAgain("t1", name, "longer")
		b.now = max(b.now, b.ctimeOf("t1", name)+1)
	}
	names := []watch.Named{{Path: "a"}, {Path: "b"}, {Path: "c"}}
	out := b.passScoped(Scope{"t1": {Names: names}}, false)
	if got := out.Again["t1"]; !slices.Equal(got, names[1:]) {
		t.Errorf("again: %+v (%+v)", got, out.Decisions)
	}
}

// A look limited to names gives again a changed copy that waits at the name it sits at, behind its file's rename on
// its disk, not at the file's name (specs.md §15.12, §15.13).
func TestALookByNamesGivesAgainACopyBehindAtItsOwnName(t *testing.T) {
	b := pool(t)
	b.ro[b.dirs["t1"]] = true
	b.rename("t2", "a", "b")
	b.settle()
	if got := b.text("SELECT CAST(old_lpath AS TEXT) FROM copies WHERE disk_id = 't1'"); got != "a" {
		t.Fatalf("the copy on t1 is behind at %q", got)
	}
	b.changeAgain("t1", "a", "longer")
	b.now = max(b.now, b.ctimeOf("t1", "a")+1)
	out := b.passScoped(Scope{"t1": {Names: []watch.Named{{Path: "a"}}}}, false)
	if got := out.Again["t1"]; !slices.Equal(got, []watch.Named{{Path: "a"}}) {
		t.Errorf("again: %+v", got)
	}
}

// An empty folder renamed on a disk says nothing of what another disk holds below its name: the files there stay
// (specs.md §15.10, §15.12).
func TestAnEmptyFolderRenamedMovesNothingElsewhere(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "k", "k")
	b.write("t2", "E/x", "x")
	if err := os.MkdirAll(filepath.Join(b.dirs["t1"], "media", "E"), 0o755); err != nil {
		t.Fatal(err)
	}
	b.scan(true)
	b.rename("t1", "E", "E2")
	b.settle()
	if !b.exists("t2", "media/E/x") || b.exists("t2", "media/E2") {
		t.Error("the files of t2 followed an empty folder's rename on t1")
	}
}

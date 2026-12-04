package jobs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/layout"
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

// A disk whose own marker was seen, which a confirmation in a pass finds gone since the mount check that began it, is
// missing, no-marker, in the pass's line, whatever its place among the disks: nothing is written to it, as for a disk
// whose marker the mount check found gone (marked; specs.md §10).
func TestAPassLinesADiskWhoseMarkerWentDuringIt(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n", "t1", "t2")
	for i := range b.config.Disks {
		d := &b.config.Disks[i]
		text, err := layout.MarkerText(layout.Marker{PoolID: b.config.PoolID, DiskID: d.ID, FSUUID: d.UUID})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(b.dirs[d.ID], "Atoll"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(b.dirs[d.ID], "Atoll", layout.MarkerName), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b.write("t1", "a", "content")
	b.scan(false)
	for i := range b.config.Disks {
		d := &b.config.Disks[i]
		if err := catalog.SetMarkerSeen(t.Context(), b.db, d.ID, d.UUID, 1); err != nil {
			t.Fatal(err)
		}
	}
	// The mount check reads t2's marker; the confirmation that opens t2 to write finds it gone.
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call == "openfile" && name == layout.MarkerName {
			return syscall.ENOENT
		}
		return nil
	}
	out := b.pass()
	if line := lineOf(out, "t2"); line == nil || line.Verdict.State != disks.Missing || line.Verdict.Reason != disks.NoMarker {
		t.Errorf("the line of t2: %+v", line)
	}
	if one := lineOf(out, "t1"); one == nil || one.Verdict.State != disks.Online {
		t.Errorf("the line of t1: %+v", one)
	}
	if b.exists("t2", "media/a") {
		t.Error("a was copied to t2")
	}
}

// A pass that looked at a name alone plans the file at it, with what the configuration now says of it: a copy it no
// longer wants is surplus (planOnly; specs.md §15.13).
func TestAPlanOfANameTakesTheFileAtIt(t *testing.T) {
	b := surplusPool(t)
	b.passNames("t1", watch.Named{Path: "a"})
	if got := b.holders("a"); !strings.Contains(got, "t2:atoll:surplus") {
		t.Errorf("a, which a name led to: %q", got)
	}
}

// folderWaitsOnT2 makes a pool where t1's Shows/D waits for the clock of a copy below it that moved on t2: t2 renamed
// its own f2.mkv there a pass ago, and t1 renames the folder now.
func folderWaitsOnT2(t *testing.T) *bench {
	t.Helper()
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/f2.mkv", "the other episode")
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t2", "Shows/D/f2.mkv", "Shows/D/f3.mkv")
	b.pass()
	b.rename("t1", "Shows/D", "Shows/E")
	return b
}

// A pass lists to see again the disk where a folder renamed waits for the clock of a copy below it on another disk,
// which holds it and leaves it waiting, past a disk where a copy only moved (findWaits; specs.md §15.12, §15.13).
func TestAPassListsTheDiskWhereAFolderRenamedWaits(t *testing.T) {
	b := folderWaitsOnT2(t)
	if out := b.pass(); !slices.Equal(out.WaitDisks, []string{"t1"}) {
		t.Errorf("%v", out.WaitDisks)
	}
}

// A look limited to names gives again each name of a folder renamed that waits, once, though the folder is both held
// and left waiting, and the copy it found below the new name (waitingNames; specs.md §15.13).
func TestALookByNamesGivesAgainAFolderThatWaitsOnce(t *testing.T) {
	b := folderWaitsOnT2(t)
	out := b.passNames("t1", watch.Named{Path: "Shows/D", Folder: true}, watch.Named{Path: "Shows/E", Folder: true})
	want := []watch.Named{{Path: "Shows/D", Folder: true}, {Path: "Shows/E", Folder: true}, {Path: "Shows/E/e1.mkv"}}
	if !slices.Equal(out.Again["t1"], want) {
		t.Errorf("%+v", out.Again["t1"])
	}
}

// A pass lists to see again the disk where it found a folder at neither name, moved during the walk, whose row stays
// for the copy below it: the next look reads the rename (findWaits; specs.md §15.13).
func TestAPassListsTheDiskOfAFolderFoundAtNeitherName(t *testing.T) {
	b := newBench(t, "t1", "t2")
	first, second := walkOrder(t, b, "t1", "t2")
	from, to := second+"/d", first+"/e"
	b.write("t1", from+"/x", "x")
	b.write("t2", from+"/x", "x")
	b.scan(false)
	mount := b.dirs["t1"]
	moved := false
	b.walkFail[mount] = func(call, name string) error {
		if call == "opendir" && name == second && !moved {
			moved = true
			if err := os.Rename(filepath.Join(mount, "media", from), filepath.Join(mount, "media", to)); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	if out := b.pass(); !moved || !slices.Equal(out.WaitDisks, []string{"t1"}) {
		t.Errorf("moved %v, %v", moved, out.WaitDisks)
	}
}

// A file with a copy below a folder's rename left planned on a disk decides nothing until that disk's reprise, past a
// copy of it pending on a disk that comes first, which sits nowhere yet (belowAPlannedRename; specs.md §14.1, §15.12;
// conformance/models/README.md, flaw 16). D/x's replica on t1 waits for the replication window; t2 renames D to E, its
// job on t3 left planned, then back while t3 is away.
func TestAFolderJobLeftPlannedHoldsAFilePastItsPendingCopy(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 2\nsettle = \"0s\"\nmode = \"scheduled\"\n"+windowClosed, "t1", "t2", "t3")
	b.write("t2", "D/x", "the file at D/x")
	b.write("t3", "D/x", "the file at D/x")
	b.scan(true)
	b.pass()
	pending := "SELECT coalesce(group_concat(state), '') FROM copies WHERE disk_id = 't1'"
	if got := b.text(pending); got != "pending" {
		t.Fatalf("x's copy on t1 is %q", got)
	}
	b.rename("t2", "D", "E")
	b.pass()
	b.now += 30_000_000_000
	once := false
	b.fail[b.dirs["t3"]] = func(call, name string) error {
		if call == "syncentry" && name == "E" && !once {
			once = true
			return syscall.EIO
		}
		return nil
	}
	b.pass()
	b.fail[b.dirs["t3"]] = nil
	if n := b.count("SELECT count(*) FROM ops WHERE kind = 'rename' AND state = 'planned' AND disk_id = 't3'"); !once || n != 1 {
		t.Fatalf("%d renames planned on t3, want the folder's", n)
	}
	b.rename("t2", "E", "D")
	b.gone[b.dirs["t3"]] = true
	b.settle()
	b.now += 30_000_000_000
	b.settle()
	if path := b.text("SELECT CAST(lpath AS TEXT) FROM files"); path != "E/x" || b.text(pending) != "pending" {
		t.Errorf("the file at x was decided while t3 was away: it is at %s", path)
	}
}

// A start records the physical disks of a disk only while this session holds it: not those of one its check found
// mounted that failed its confirmation at the reprise of an operation left planned there, which says nothing of it
// (RecordDevices; specs.md §10, R-06).
func TestAStartRecordsNoDeviceOfADiskItLostAtTheReprise(t *testing.T) {
	b := pool(t)
	b.rename("t1", "a", "b")
	b.pass()
	b.now += 30_000_000_000
	b.crashAt("moved")
	delete(b.at, "moved")
	m := &topology{bench: b, physical: map[string][]string{b.dirs["t1"]: {"sda"}, b.dirs["t2"]: {"sdb"}}}
	b.unread[b.dirs["t2"]] = true
	if _, err := Run(t.Context(), b.db, b.config, m, true); err != nil {
		t.Fatal(err)
	}
	if got := b.devicesOf(); got["t1"] != "sda" || got["t2"] != "" {
		t.Errorf("a start recorded %v", got)
	}
}

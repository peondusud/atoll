package jobs

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/layout"
	"github.com/peondusud/atoll/internal/trash"
)

// replicateErr runs atoll replicate and gives its error, if any, beside what it said of each copy.
func (b *bench) replicateErr(path string, opts ReplicateOptions) ([]ReplicateItem, error) {
	b.t.Helper()
	opts.Path = path
	var items []ReplicateItem
	_, err := Replicate(b.t.Context(), b.db, b.config, b, opts, func(i *ReplicateItem) error {
		items = append(items, *i)
		return nil
	})
	return items, err
}

// tagged gives disks tags, and the rules that send each path to the disks of a tag, strictly.
func (b *bench) tagged(tags map[string]string, rules [][2]string) {
	b.t.Helper()
	for id, tag := range tags {
		b.base = strings.Replace(b.base, "id = \""+id+"\"\n", "id = \""+id+"\"\ntags = [\""+tag+"\"]\n", 1)
	}
	var more strings.Builder
	for i, r := range rules {
		more.WriteString("[[rule]]\nlabel = \"r" + string(rune('a'+i)) + "\"\npath = \"" + r[0] + "\"\ntags = [\"" + r[1] + "\"]\ntags_mode = \"strict\"\n")
	}
	b.reconfigure(more.String())
}

// verifiedOn says whether a file's copy on a disk is verified.
func (b *bench) verifiedOn(id, path string) bool {
	b.t.Helper()
	return b.count("SELECT count(*) FROM copies WHERE disk_id = ? AND verified_ns IS NOT NULL AND file_id = (SELECT id FROM files WHERE CAST(lpath AS TEXT) = ?)", id, path) == 1
}

// A copy looks for the model of a folder it makes on each disk present in turn, past one away and one that lacks it:
// the first that holds it gives its mode (specs.md §14.2).
func TestAFolderModelIsLookedForPastADiskAway(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3", "t4", "t5")
	b.write("t1", "p/a", "content")
	b.write("t2", "k", "k")
	b.folder("t4", "p", 0o700)
	b.ro[b.dirs["t3"]] = true
	b.ro[b.dirs["t4"]] = true
	b.scan(false)
	b.noModelOn("t1", "p")
	b.gone[b.dirs["t2"]] = true
	items, _ := b.replicate("p", ReplicateOptions{Now: true})
	if len(items) != 1 || items[0].Disk != "t5" || items[0].Outcome != OutcomeReplicated {
		t.Fatalf("%+v", items)
	}
	b.madeLike("t5", "p", 0o700)
}

// A copy waits only for a disk away that the catalog says holds the folder it makes: a disk present whose look finds
// the folder gone holds nothing back, and the folder is made with no model (specs.md §14.2).
func TestACopyWaitsOnlyForADiskAwayThatHoldsTheFolder(t *testing.T) {
	b := modelPool(t)
	b.noModelOn("t2", "p")
	items, _ := b.replicate("p", ReplicateOptions{Now: true})
	if len(items) != 1 || items[0].Disk != "t3" || items[0].Outcome != OutcomeReplicated {
		t.Fatalf("%+v", items)
	}
	b.madeOpen("t3", "p", 0o755)
}

// A copy looks for a folder's model first on the disks whose copy of the file is at its path; a copy still pending is
// not there yet, and its disk comes by position with the others (specs.md §14.2, §15.12).
func TestAModelIsLookedForLastOnADiskACopyStillGoesTo(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 2\n", "t1", "t2", "t3", "t4")
	b.write("t1", "P/a", "content")
	b.folder("t2", "P", 0o750)
	b.folder("t4", "P", 0o700)
	b.ro[b.dirs["t2"]] = true
	b.scan(false)
	b.noModelOn("t1", "P")
	items, _ := b.replicate("P", ReplicateOptions{Now: true})
	if len(items) != 2 || items[0].Disk != "t3" || outcomes(items)[OutcomeReplicated] != 2 {
		t.Fatalf("%+v", items)
	}
	b.madeLike("t3", "P", 0o750)
	if got := b.modeOf("t4", "P"); got != 0o700 {
		t.Errorf("P on t4 is %04o", got)
	}
}

// A disk lost at the look for a folder's model is recorded lost once the look lets go of it; a catalog that refuses to
// record it ends the run, as any catalog failure does, with nothing journaled (specs.md §14.2, invariant 4).
func TestADiskLostAtTheLookForAModelEndsTheRunWhenTheCatalogRefusesIt(t *testing.T) {
	b := modelPool(t)
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call == "stat" && name == "p" {
			return syscall.EIO
		}
		return nil
	}
	b.exec("CREATE TRIGGER refuse BEFORE UPDATE OF state ON disks WHEN NEW.id = 't2' AND NEW.state = 'missing' BEGIN SELECT RAISE(ABORT, 'refused'); END")
	items, err := b.replicateErr("p", ReplicateOptions{Now: true})
	if err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("the run ends with %v, %+v", err, items)
	}
	if got := b.count("SELECT count(*) FROM ops"); got != 0 {
		t.Errorf("%d operations journaled", got)
	}
}

// atoll replicate --force reads again the replicas on the disks it may read: a disk missing is not one, whatever its
// mount path still shows, and its copies keep what they were; one present is read, and its rotten copy found (specs.md
// §14.3, invariant 4).
func TestAForcedRunReadsNoReplicaOnADiskMissing(t *testing.T) {
	for _, gone := range []bool{true, false} {
		b := newBench(t, "t1", "t2")
		b.write("t1", "a", "content")
		b.scan(false)
		if items, _ := b.replicate("", ReplicateOptions{Now: true}); len(items) != 1 || items[0].Outcome != OutcomeReplicated {
			t.Fatalf("%+v", items)
		}
		b.rot("t2", "a", "CONTENT")
		b.gone[b.dirs["t2"]] = gone
		b.replicate("", ReplicateOptions{Now: true, Force: true})
		if got := b.verifiedOn("t2", "a"); got != gone {
			t.Errorf("t2 missing %v: the copy verified %v", gone, got)
		}
	}
}

// A disk whose opening failed in a forced run, here as the catalog refused to record its marker seen, is read no
// further: its replicas keep what they were (specs.md §10, §14.3).
func TestAForcedRunReadsNoReplicaOnADiskItCouldNotOpen(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "content")
	b.scan(false)
	if items, _ := b.replicate("", ReplicateOptions{Now: true}); len(items) != 1 || items[0].Outcome != OutcomeReplicated {
		t.Fatalf("%+v", items)
	}
	b.rot("t2", "a", "CONTENT")
	d := &b.config.Disks[1]
	text, err := layout.MarkerText(layout.Marker{PoolID: b.config.PoolID, DiskID: d.ID, FSUUID: d.UUID})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.dirs["t2"], "Atoll", layout.MarkerName), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	b.exec("CREATE TRIGGER refuse BEFORE UPDATE OF marker_seen_ns ON disks WHEN NEW.id = 't2' BEGIN SELECT RAISE(ABORT, 'refused'); END")
	b.replicate("", ReplicateOptions{Now: true, Force: true})
	if !b.verifiedOn("t2", "a") {
		t.Error("the copy on t2 was read")
	}
}

// A copy to a disk whose opening failed earlier in the run, the failure the catalog's and the forced look's to pass
// over, finds no handle and no error there: it is unavailable, as on a disk that cannot be reached, and waits (specs.md
// §10, §14.1).
func TestACopyToADiskTheRunCouldNotOpenIsUnavailable(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "content")
	b.scan(false)
	if items, _ := b.replicate("", ReplicateOptions{Now: true}); len(items) != 1 || items[0].Outcome != OutcomeReplicated {
		t.Fatalf("%+v", items)
	}
	b.write("t1", "b", "to copy")
	b.scan(false)
	d := &b.config.Disks[1]
	text, err := layout.MarkerText(layout.Marker{PoolID: b.config.PoolID, DiskID: d.ID, FSUUID: d.UUID})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.dirs["t2"], "Atoll", layout.MarkerName), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	b.exec("CREATE TRIGGER refuse BEFORE UPDATE OF marker_seen_ns ON disks WHEN NEW.id = 't2' BEGIN SELECT RAISE(ABORT, 'refused'); END")
	items, _ := b.replicate("", ReplicateOptions{Now: true, Force: true})
	if len(items) != 1 || items[0].Path != "b" || items[0].Outcome != OutcomeUnavailable {
		t.Fatalf("%+v", items)
	}
	if b.exists("t2", "media/b") || b.count("SELECT count(*) FROM ops WHERE kind = 'create'") != 1 {
		t.Error("the copy was made, or journaled")
	}
	if got := b.count("SELECT count(*) FROM jobs WHERE state = 'queued'"); got != 1 {
		t.Errorf("%d jobs wait", got)
	}
}

// A copy whose source a copy beside it lost while it looked at it journals nothing: it ends unavailable, as one that
// starts then would, and its job waits, no attempt counted (specs.md §14.2, invariant 4).
func TestACopyWhoseSourceWasLostBesideItJournalsNothing(t *testing.T) {
	t.Parallel()
	p := newParallel(t, ssdAtOnce, map[string]string{"t1": "ssd", "t2": "ssd"}, "t1", "t2")
	paths := p.fill("t1", 2)
	p.slow = 0
	// The second copy looks at its source once the first's read failed, and the disk is taken for lost.
	failed := make(chan struct{})
	var once, waited sync.Once
	p.fault("t1", func(call, name string) error {
		switch {
		case call == "read" && name == "f00":
			// The disk no longer confirms: a read that fails on one that does is its copy's fault alone.
			once.Do(func() {
				p.noLongerConfirms("t1", true)
				close(failed)
			})
			return syscall.EIO
		case call == "openfile" && name == "f01":
			waited.Do(func() {
				select {
				case <-failed:
				case <-time.After(30 * time.Second):
					t.Error("the first copy never read its source")
				}
				time.Sleep(300 * time.Millisecond)
			})
		}
		return nil
	})
	items, err := p.replicateAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Outcome != trash.OutcomeIOError || items[1].Path != paths[1] || items[1].Outcome != OutcomeUnavailable {
		t.Fatalf("%+v", items)
	}
	if got := p.count("SELECT count(*) FROM ops WHERE path = CAST(? AS BLOB)", paths[1]); got != 0 {
		t.Errorf("%d operations journaled for %s", got, paths[1])
	}
	if got := p.count("SELECT count(*) FROM jobs WHERE state = 'queued' AND attempts = 0"); got != 1 {
		t.Errorf("%d jobs wait with no attempt counted", got)
	}
}

// A copy whose target went since the run began, found missing when the copy opens it, is unavailable, nothing
// journaled, and the run goes on (specs.md §14.2, invariant 3).
func TestACopyToATargetGoneSinceTheRunBeganIsUnavailable(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	b.tagged(map[string]string{"t2": "x", "t3": "y"}, [][2]string{{"a", "y"}, {"b", "x"}})
	b.write("t1", "a", "content a")
	b.write("t1", "b", "content b")
	b.scan(false)
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		if call == "read" && name == "a" {
			b.gone[b.dirs["t2"]] = true
		}
		return nil
	}
	items, err := b.replicateErr("", ReplicateOptions{Now: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Outcome != OutcomeReplicated || items[1].Disk != "t2" || items[1].Outcome != OutcomeUnavailable {
		t.Fatalf("%+v", items)
	}
	if got := b.count("SELECT count(*) FROM ops WHERE disk_id = 't2'"); got != 0 {
		t.Errorf("%d operations journaled on t2", got)
	}
}

// A copy whose source went since the run began, found missing when the copy opens it, is unavailable, nothing
// journaled, and the run goes on (specs.md §14.2, invariant 4).
func TestACopyFromASourceGoneSinceTheRunBeganIsUnavailable(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	b.tagged(map[string]string{"t3": "y"}, [][2]string{{"**", "y"}})
	b.write("t1", "a", "content a")
	b.write("t2", "b", "content b")
	b.scan(false)
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		if call == "read" && name == "a" {
			b.gone[b.dirs["t2"]] = true
		}
		return nil
	}
	items, err := b.replicateErr("", ReplicateOptions{Now: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Outcome != OutcomeReplicated || items[1].Source != "t2" || items[1].Outcome != OutcomeUnavailable {
		t.Fatalf("%+v", items)
	}
	if got := b.count("SELECT count(*) FROM ops WHERE CAST(path AS TEXT) = 'b'"); got != 0 {
		t.Errorf("%d operations journaled for b", got)
	}
}

// A disk the run finds mounted read-only when a copy first opens it, as its source, takes no copy after: the copy to it
// waits, unavailable, and nothing is written there (specs.md §10, §14.2).
func TestACopyToADiskTheRunFoundReadOnlyWaits(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	b.tagged(map[string]string{"t2": "x", "t3": "y"}, [][2]string{{"0", "y"}, {"a", "y"}, {"b", "x"}})
	b.write("t1", "0", "content 0")
	b.write("t2", "a", "content a")
	b.write("t1", "b", "content b")
	b.scan(false)
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		if call == "read" && name == "0" {
			b.ro[b.dirs["t2"]] = true
		}
		return nil
	}
	items, err := b.replicateErr("", ReplicateOptions{Now: true})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"0": OutcomeReplicated, "a": OutcomeReplicated, "b": OutcomeUnavailable}
	if len(items) != len(want) {
		t.Fatalf("%+v", items)
	}
	for _, i := range items {
		if want[i.Path] != i.Outcome {
			t.Errorf("%s: %s, want %s", i.Path, i.Outcome, want[i.Path])
		}
	}
	if b.exists("t2", "media/b") {
		t.Error("b was written to t2")
	}
}

// A copy whose source is lost while it reads it is undone, its part kept for its job to resume, whatever its target
// does after: the target is not looked at again then (specs.md §14.2, invariant 4).
func TestASourceLostMidCopyIsUndoneWhateverItsTargetThenDoes(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "content")
	b.scan(false)
	var failed atomic.Bool
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		if call == "read" && name == "a" {
			// The disk no longer confirms: a read that fails on one that does is its copy's fault alone.
			b.unread[b.dirs["t1"]] = true
			failed.Store(true)
			return syscall.EIO
		}
		return nil
	}
	b.fail[b.dirs["t2"]] = func(string, string) error {
		if failed.Load() {
			return syscall.EIO
		}
		return nil
	}
	items, err := b.replicateErr("", ReplicateOptions{Now: true})
	if err != nil || len(items) != 1 || items[0].Outcome != trash.OutcomeIOError {
		t.Fatalf("%+v, %v", items, err)
	}
	if got := b.text("SELECT group_concat(state) FROM ops WHERE kind = 'create'"); got != "undone" {
		t.Errorf("the operation is %s", got)
	}
	if got := b.text("SELECT state || ' ' || attempts || ' ' || payload FROM jobs"); got != `queued 1 {"part":"1.part"}` {
		t.Errorf("the job: %s", got)
	}
	if got := b.text("SELECT state FROM disks WHERE id = 't2'"); got != "online" {
		t.Errorf("t2 is %s", got)
	}
}

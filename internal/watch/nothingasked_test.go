package watch

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/peondusud/atoll/internal/layout"
)

// A cache disk that holds no copy has nothing resident and nothing that waits, and that is all there is to say: its
// schedule is not asked, so a time zone the machine does not know, which the configuration takes by its form alone,
// is no error of a pool whose cache is empty (specs.md §19, §24.3).
func TestACacheThatHoldsNothingAsksNoSchedule(t *testing.T) {
	b := newBenchWith(t, "", "c", "t1", "t2")
	b.reconfigure("timezone = \"No/Such\"\n", "engine = \"atoll\"\n", map[string]string{"c": "role = \"cache\"\n"}, "[cache]\nenabled = true\n")
	b.write("t1", "a", "x")
	b.scan(Options{})
	if _, _, err := b.config.Schedule(); err == nil {
		t.Fatal("the schedule of a time zone nobody knows gave no error: the test shows nothing")
	}
	residency, err := Residencies(t.Context(), b.db, b.config, mustDisks(t, b), b.now, nil)
	if err != nil || len(residency) != 0 {
		t.Errorf("residencies %v, %v", residency, err)
	}
	if n, at, err := CacheWaits(t.Context(), b.db, b.config, b.now); err != nil || n != 0 || at.Valid {
		t.Errorf("%d wait, until %v, %v", n, at, err)
	}
}

// With no file resident on a cache, none leaves it, and that is known once the residencies are: nothing more of the
// catalog is read for a plan of no file, so what cannot be read there, the jobs here, is no error (specs.md §19).
func TestNoTransferReadsNothingMoreOfTheCatalog(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.scan(Options{})
	if _, err := b.db.ExecContext(t.Context(), "ALTER TABLE jobs RENAME TO jobs_away"); err != nil {
		t.Fatal(err)
	}
	if transfers, err := CacheTransfers(t.Context(), b.db, b.config, b.now, nil); err != nil || len(transfers) != 0 {
		t.Errorf("transfers %+v, %v", transfers, err)
	}
}

// A new file that wants no replica has no target, and that is known from its policy alone: the catalog is not read
// for it, so one that cannot be read is no error of a file written through the view with replicas = 0 (specs.md
// §11.3, §21.2).
func TestAFileThatWantsNoReplicaAsksTheCatalogNothing(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "a", "x")
	b.scan(Options{})
	if err := b.db.Close(); err != nil {
		t.Fatal(err)
	}
	all := func(string) bool { return true }
	targets, err := ParallelTargets(t.Context(), b.db, b.config, b.now, "b", "t1", func(string) (int64, bool) { return 0, false }, all)
	if err != nil || len(targets) != 0 {
		t.Errorf("targets %v, %v", targets, err)
	}
}

// The link guard's links are taken out of the count of the names of the files they lead to, and of no other: a file
// none of them leads to keeps the count its walk gave, whatever it is, one a look found no name of included (specs.md
// §17).
func TestAFileWithNoLinkOfAtollsKeepsItsCount(t *testing.T) {
	b := newBench(t, "t1")
	d := &b.config.Disks[0]
	if err := os.MkdirAll(filepath.Join(d.Mount, d.Workdir, layout.LinksFolder), 0o755); err != nil {
		t.Fatal(err)
	}
	w := &Walked{Files: []FoundFile{{Path: "gone", FileKey: "1", Nlink: 0}, {Path: "two", FileKey: "2", Nlink: 2}}}
	if err := withoutOwnLinks(b, d, w); err != nil {
		t.Fatal(err)
	}
	if w.Files[0].Nlink != 0 || w.Files[1].Nlink != 2 {
		t.Errorf("the counts are %d and %d, want 0 and 2", w.Files[0].Nlink, w.Files[1].Nlink)
	}
}

// A watch reads its source once something waits there, or it is stopped, and not before: a source with nothing to
// read is asked nothing, so that a watch at rest costs nothing and no read of nothing is taken for the source's end
// (specs.md §15.1).
func TestAWatchAsksNothingOfASourceAtRest(t *testing.T) {
	w := NewWatcher(WatcherOptions{Now: func() int64 { return 7 }})
	defer w.Close()
	src := newBrokenSource(t)
	// What made it readable is read: nothing waits there.
	var one [1]byte
	if _, err := unix.Read(src.pipe[0], one[:]); err != nil {
		t.Fatal(err)
	}
	if err := w.arm("t1", src); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-w.Events():
		t.Errorf("a source at rest was read: %+v", e)
	case <-time.After(200 * time.Millisecond):
	}
	if !w.Alive("t1") {
		t.Error("the watch of a source at rest ended")
	}
}

// The same source at rest, its watch's wait interrupted by a signal, as the runtime's preemption of another goroutine on
// a loaded machine does: the watch waits again and asks the source nothing (specs.md §15.1). Before, a wait a signal
// interrupted read the source all the same, so that the test above failed now and then under load, a source at rest
// read; harmless for a real source, which answers that nothing waits, but against what the watch says it does.
func TestAWatchInterruptedAsksNothingOfASourceAtRest(t *testing.T) {
	w := NewWatcher(WatcherOptions{Now: func() int64 { return 7 }})
	defer w.Close()
	src := newBrokenSource(t)
	var one [1]byte
	if _, err := unix.Read(src.pipe[0], one[:]); err != nil {
		t.Fatal(err)
	}
	if err := w.arm("t1", src); err != nil {
		t.Fatal(err)
	}
	// Every thread of the process is interrupted, again and again: the one that waits for the source among them. The
	// runtime takes a SIGURG it did not ask for as nothing.
	pid := unix.Getpid()
	until := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(until) {
		tasks, err := os.ReadDir("/proc/self/task")
		if err != nil {
			t.Fatal(err)
		}
		for _, task := range tasks {
			if tid, err := strconv.Atoi(task.Name()); err == nil {
				_ = unix.Tgkill(pid, tid, unix.SIGURG)
			}
		}
		select {
		case e := <-w.Events():
			t.Fatalf("a source at rest was read once its wait was interrupted: %+v", e)
		case <-time.After(time.Millisecond):
		}
	}
	if !w.Alive("t1") {
		t.Error("the watch of a source at rest ended once its wait was interrupted")
	}
}

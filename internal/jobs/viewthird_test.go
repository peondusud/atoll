package jobs

import (
	"context"
	"sync"
	"syscall"
	"testing"
)

// A pass reads the view's operations when it begins, and a rename of the view journaled since does not make an earlier
// one it read no longer the last at its names (jobs.readViewOps, touchedLater, viewKeeps; conformance/models/README.md,
// the mistake of the model found with flaw 40). Shows/D on both disks, renamed through the view to Shows/E, then back,
// t2 lost at its turn. A pass begins; while it walks t2, which holds the folder at Shows/E, the view renames Shows/D to Shows/E again,
// journaled, and held at its rename on t1 until the pass is over. The pass keeps the rename back that t2 missed: t2's
// folder found at Shows/E waits, and no job takes t1's folder to Shows/E ahead of the third rename, which then renames
// it, done. Read as it stands, the journal would have the third rename end the rename back's standing: t2's move then
// decided, t1's job run, and the third rename, finding nothing at Shows/D, failed, the folder at Shows/E all the same.
func TestAThirdFolderRenameJournaledDuringAPassLeavesTheRenameBackStanding(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.passes(1)
	b.gone[b.dirs["t2"]] = true
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call == "rename" && name == "D" {
			return syscall.EIO
		}
		return nil
	}
	if err := w.Rename(t.Context(), "Shows/E", "Shows/D", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail[b.dirs["t2"]] = nil
	b.gone[b.dirs["t2"]] = false
	var mu sync.Mutex
	started, held := false, false
	at, release := make(chan struct{}), make(chan struct{})
	third := make(chan error, 1)
	b.fail[b.dirs["t1"]] = func(call, name string) error {
		mu.Lock()
		first := call == "rename" && name == "E" && !held
		if first {
			held = true
		}
		mu.Unlock()
		if first {
			close(at)
			<-release
		}
		return nil
	}
	b.walkFail[b.dirs["t2"]] = func(string, string) error {
		mu.Lock()
		first := !started
		if first {
			started = true
		}
		mu.Unlock()
		if first {
			go func() { third <- w.Rename(context.WithoutCancel(t.Context()), "Shows/D", "Shows/E", false, viewer) }()
			select {
			case <-at:
			case err := <-third:
				t.Errorf("the third rename ended before its rename on t1: %v", err)
				third <- err
			}
		}
		return nil
	}
	b.pass()
	close(release)
	err := <-third
	b.fail[b.dirs["t1"]] = nil
	b.walkFail[b.dirs["t2"]] = nil
	if !started {
		t.Fatal("no walk of t2")
	}
	if err != nil {
		t.Fatalf("the third rename failed: %v; t1 %s, t2 %s", err, b.tree("t1", "media", 1), b.tree("t2", "media", 1))
	}
	b.now += 31_000_000_000
	b.passes(8)
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/E/e1.mkv") || b.exists(id, "media/Shows/D") {
			t.Errorf("%s does not hold e1 at Shows/E alone, where the third rename put it: %s", id, b.tree(id, "media", 1))
		}
	}
	if got := b.filesOf(); got != "Shows/E/e1.mkv" {
		t.Errorf("the catalog holds %s", got)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

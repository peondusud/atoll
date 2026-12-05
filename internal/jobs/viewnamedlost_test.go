package jobs

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A folder's rename through the view whose first holder, t1, named by the journal, is lost during its rename there,
// and whose next holder, t2, refuses it, a user having made the new name there: once no later holder made it, the
// journal names t1 again, and the rename stays planned of it, resolved once t1 is back (specs.md §21.2; the
// maintainer's remedy of 2026-12-04, (a), for the variant of flaw 39 in conformance/models/README.md). Before, it stayed
// planned of t2, never lost, the view's check finding t1 back resolving only what t1 left planned, until atoll mount
// started again. Each case gives what t1 made before it was lost.
func TestAFolderRenameWhoseNamedHolderIsLostWaitsForThatHolder(t *testing.T) {
	for _, made := range []bool{false, true} {
		name := "t1's rename not made"
		if made {
			name = "t1's rename made"
		}
		t.Run(name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
			b.write("t1", "Shows/D/x.mkv", "the episode")
			b.write("t2", "Shows/D/y.mkv", "another")
			b.scan(true)
			b.now += 60_000_000_000
			b.mkdir("t2", "Shows/E")
			w := b.viewOf()
			shows := filepath.Join(b.dirs["t1"], "media", "Shows")
			b.fail[b.dirs["t1"]] = func(call, _ string) error {
				if call != "rename" {
					return nil
				}
				if made {
					if err := os.Rename(filepath.Join(shows, "D"), filepath.Join(shows, "E")); err != nil {
						t.Error(err)
					}
				}
				b.gone[b.dirs["t1"]] = true
				return syscall.EIO
			}
			if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err == nil {
				t.Fatal("the rename went through")
			}
			b.fail[b.dirs["t1"]] = nil
			open := b.openViewOps()
			if len(open) != 1 || open[0].Disk != "t1" || open[0].State != catalog.OpPlanned {
				t.Fatalf("the view's rename is not left planned of t1: %+v", open)
			}
			// The view's check finds t2 there, never lost: the rename waits for t1.
			if err := w.Recheck(t.Context(), func(disk string) (int64, bool) { return b.now + 1, disk == "t2" }); err != nil {
				t.Fatal(err)
			}
			if open := b.openViewOps(); len(open) != 1 || open[0].State != catalog.OpPlanned {
				t.Fatalf("the view's rename is resolved with t1 still lost: %+v", open)
			}
			b.gone[b.dirs["t1"]] = false
			back := func(disk string) (int64, bool) { return b.now + 1, disk == "t1" }
			for range 6 {
				if err := w.Recheck(t.Context(), back); err != nil {
					t.Fatal(err)
				}
				b.passes(1)
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("the view's rename is still open once t1 is back: %+v", open)
			}
			if !made {
				if !b.exists("t1", "media/Shows/D/x.mkv") || !b.exists("t2", "media/Shows/D/y.mkv") || !b.exists("t2", "media/Shows/E") {
					t.Errorf("a folder moved: t1 %s, t2 %s", b.tree("t1", "media", 1), b.tree("t2", "media", 1))
				}
				if got := b.filesOf(); got != "Shows/D/x.mkv, Shows/D/y.mkv" {
					t.Errorf("the catalog holds %s", got)
				}
				return
			}
			// Made on t1, the rename is done, and t2, which missed it, follows, its copy joining the folder a user made
			// there: nothing is lost.
			if !b.exists("t1", "media/Shows/E/x.mkv") || !b.exists("t2", "media/Shows/E/y.mkv") {
				t.Errorf("the folder did not follow: t1 %s, t2 %s", b.tree("t1", "media", 2), b.tree("t2", "media", 2))
			}
			if got := b.filesOf(); got != "Shows/E/x.mkv, Shows/E/y.mkv" {
				t.Errorf("the catalog holds %s", got)
			}
		})
	}
}

// A folder's rename through the view whose first holder, t1, named by the journal, is lost during its rename there,
// and whose next holder, t2, makes it: the rename is done, of t2, which the journal names before its rename, and t1,
// once back, follows it as a disk that missed it (specs.md §21.2, §15.12; the maintainer's remedy of 2026-12-04, (a),
// for the variant of flaw 39).
func TestAFolderRenameMadeOnALaterHolderOnceTheNamedOneIsLostIsDone(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/x.mkv", "the episode")
	b.write("t2", "Shows/D/y.mkv", "another")
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	b.fail[b.dirs["t1"]] = func(call, _ string) error {
		if call == "rename" {
			b.gone[b.dirs["t1"]] = true
			return syscall.EIO
		}
		return nil
	}
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatalf("the rename made on t2 answers %v", err)
	}
	b.fail[b.dirs["t1"]] = nil
	open := b.openViewOps()
	if len(open) != 1 || open[0].Disk != "t2" || open[0].State != catalog.OpDone {
		t.Fatalf("the view's rename is not done of t2: %+v", open)
	}
	b.gone[b.dirs["t1"]] = false
	b.passes(4)
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("the view's rename is still open once t1 is back: %+v", open)
	}
	if !b.exists("t1", "media/Shows/E/x.mkv") || !b.exists("t2", "media/Shows/E/y.mkv") || b.exists("t1", "media/Shows/D") {
		t.Errorf("t1 did not follow: t1 %s, t2 %s", b.tree("t1", "media", 2), b.tree("t2", "media", 2))
	}
	if got := b.filesOf(); got != "Shows/E/x.mkv, Shows/E/y.mkv" {
		t.Errorf("the catalog holds %s", got)
	}
}

package jobs

import (
	"context"
	"slices"
	"syscall"
	"testing"
)

// TLC's trace of FlawViewFolderBackThenOnLive once "wait then follow" was built (2026-12-05), followed in the code: a
// disk follows a folder's rename of the view it missed, and the view renames the folder on twice, back to its first
// name, on the other disk alone, while that rename is open. Shows/D/x.mkv on t1 and t2. The view renames Shows/D to
// Shows/E on t1 alone, and t2 follows. Right after the decisions of the pass that decides the file at Shows/E/x.mkv,
// the view renames Shows/E to Shows/F on t1 alone, so that the first rename stays open, then Shows/F back to Shows/D,
// made on t1 and under way at t2, where it looks for the folder, until the next pass's first walk. The pass after finds t1's folder moved, with its
// copy, from Shows/E to Shows/D, which every disk may follow, as no rename of the view names those two: t2 may get a
// folder's job, which the first rename holds, and goes. t2 missed the chain of the second rename, which ends at
// Shows/D, and the pass gives it that rename, which the chain's operations and those before them do not hold: it reads
// what a disk missed once its folder jobs ran. In the model, that rename was not given while such a job was queued, the
// job went, and the copy followed alone, leaving t2 an empty Shows/E, so that no operation of the view was ever taken
// in (a modeling mistake, conformance/models/README.md).
func TestADiskThatFollowedAFolderRenameOfTheViewFollowsTheRenamesThatTookItBack(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/x.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	missedOnT2 := func(names ...string) {
		b.fail[b.dirs["t2"]] = func(call, name string) error {
			if (call == "rename" || call == "plainrename") && slices.Contains(names, name) {
				return syscall.EIO
			}
			return nil
		}
	}
	missedOnT2("E")
	if err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail[b.dirs["t2"]] = nil
	if !b.exists("t1", "media/Shows/E/x.mkv") || !b.exists("t2", "media/Shows/D/x.mkv") {
		t.Fatalf("the rename is not made on t1 alone: t1 %s, t2 %s", b.tree("t1", "media", 2), b.tree("t2", "media", 2))
	}
	at, release, back := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	held, fired := false, false
	var arm func()
	arm = func() {
		b.at["decided"] = func() {
			if b.filesOf() != "Shows/E/x.mkv" {
				arm()
				return
			}
			fired = true
			missedOnT2("F")
			if err := w.Rename(t.Context(), "Shows/E", "Shows/F", false, viewer); err != nil {
				t.Errorf("the view's rename of Shows/E: %v", err)
			}
			b.fail[b.dirs["t2"]] = func(call, name string) error {
				switch {
				case call == "stat" && name == "F" && !held:
					held = true
					close(at)
					<-release
				case (call == "rename" || call == "plainrename") && name == "D":
					return syscall.EIO
				}
				return nil
			}
			go func() { back <- w.Rename(context.WithoutCancel(t.Context()), "Shows/F", "Shows/D", false, viewer) }()
			select {
			case <-at:
			case err := <-back:
				t.Errorf("the rename back ended before its rename on t2: %v", err)
			}
		}
	}
	arm()
	for i := 0; !fired; i++ {
		if i == 5 {
			t.Fatalf("the file never decided at Shows/E/x.mkv: the catalog holds %s; open %+v", b.filesOf(), b.openViewOps())
		}
		b.passes(1)
	}
	delete(b.at, "decided")
	if !held {
		t.Fatal("the rename back was not held at t2")
	}
	walked := false
	b.walkFail[b.dirs["t1"]] = func(string, string) error {
		if !walked {
			walked = true
			close(release)
			if err := <-back; err != nil {
				t.Errorf("the rename back: %v", err)
			}
		}
		return nil
	}
	b.passes(1)
	b.walkFail[b.dirs["t1"]] = nil
	b.fail[b.dirs["t2"]] = nil
	if !walked {
		t.Fatal("no walk of t1")
	}
	if !b.exists("t1", "media/Shows/D/x.mkv") || !b.exists("t2", "media/Shows/E/x.mkv") || len(b.openViewOps()) != 3 {
		t.Fatalf("not the trace's state: t1 %s, t2 %s; the catalog holds %s; open %+v", b.tree("t1", "media", 2),
			b.tree("t2", "media", 2), b.filesOf(), b.openViewOps())
	}
	b.passes(6)
	if got := b.filesOf(); got != "Shows/D/x.mkv" {
		t.Errorf("the catalog holds %s, not Shows/D/x.mkv", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/D/x.mkv") || b.exists(id, "media/Shows/E") || b.exists(id, "media/Shows/F") {
			t.Errorf("%s does not hold Shows/D/x.mkv alone: %s", id, b.tree(id, "media", 2))
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

//go:build flaws

package jobs

import (
	"syscall"
	"testing"
)

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 109: a dry run lists as to-rename the rename of a copy a pass holds for an operation of Atoll's own view left
// planned at its new name. b is on t1 and t2; the view renames a to c on t1, whose disk is lost during it; a user
// renames b to c on t2.
func TestFlaw109ADryRunListsARenameAPassHoldsForTheView(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n", "t1", "t2")
	b.write("t1", "Films/a.mkv", "film a")
	b.write("t1", "Films/b.mkv", "film b")
	b.write("t2", "Films/b.mkv", "film b")
	b.scan(true)
	b.realClock()
	b.pass()
	b.fail[b.dirs["t1"]] = func(call, _ string) error {
		if call == "rename" {
			return syscall.EIO
		}
		return nil
	}
	if err := b.viewOf().Rename(t.Context(), "Films/a.mkv", "Films/c.mkv", false, viewer); err == nil {
		t.Fatal("the view's rename is made")
	}
	delete(b.fail, b.dirs["t1"])
	pastTick()
	b.rename("t2", "Films/b.mkv", "Films/c.mkv")
	b.realClock()
	b.now += settleNS + 60_000_000_000
	b.pass()
	b.now += settleNS + 60_000_000_000
	dry, out := b.dryPass(), b.pass()
	renames := func(o *Outcome) (list []Operation) {
		for _, op := range o.Operations {
			if op.Kind == KindRename {
				list = append(list, op)
			}
		}
		return list
	}
	if got, want := len(renames(dry)), len(renames(out)); got != want {
		t.Errorf("the dry run decides %+v and lists %+v;\nthe pass right after it decides %+v and runs %+v", dry.Decisions, dry.Operations, out.Decisions, out.Operations)
	}
}

// Flaw 110: a file overwritten directly on one disk, whose folder is then renamed through Atoll's own view before a
// pass, never settles. g.mkv and B/g.mkv are on three disks; g.mkv is renamed onto B/g.mkv on t1 alone, then the view
// renames B to C on every disk: C/g.mkv holds g.mkv's version on t1 and B/g.mkv's on the others. Renamed directly on
// each disk instead, the folder leaves the same files, and the passes make C/g.mkv a conflict that holds both versions.
func TestFlaw110AFolderRenamedThroughTheViewAboveAnOverwriteNeverSettles(t *testing.T) {
	for _, way := range []string{"directly", "through the view"} {
		t.Run(way, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
			for _, id := range []string{"t1", "t2", "t3"} {
				b.write(id, "Films/g.mkv", "film g")
				b.write(id, "Shows/B/g.mkv", "film b")
			}
			b.scan(true)
			b.realClock()
			pastTick()
			b.rename("t1", "Films/g.mkv", "Shows/B/g.mkv")
			if way == "directly" {
				for _, id := range []string{"t1", "t2", "t3"} {
					b.rename(id, "Shows/B", "Shows/C")
				}
			} else if err := b.viewOf().Rename(t.Context(), "Shows/B", "Shows/C", false, viewer); err != nil {
				t.Fatal(err)
			}
			var last *Outcome
			for i := range 8 {
				// Every copy read whole, as what moved there waits for the copy at that name to be verified (specs.md §15.12).
				if i == 4 {
					b.scan(true)
				}
				b.realClock()
				b.now += settleNS + 60_000_000_000
				last = b.pass()
			}
			if len(last.Decisions) != 0 || len(last.Operations) != 0 || b.stateOf("Shows/C/g.mkv") != "conflict" {
				t.Errorf("the eighth pass decides %+v and runs %+v, C/g.mkv %s; want nothing left to do, C/g.mkv in conflict", last.Decisions, last.Operations, b.stateOf("Shows/C/g.mkv"))
			}
		})
	}
}

package jobs

import (
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/trash"
	"github.com/peondusud/atoll/internal/watch"
)

// restoreCase says when t1 is written directly around the restore, if at all, and whether the restore's fsync fails
// after its move, which leaves its operation to the reprise of the next command.
type restoreCase struct {
	name      string
	before    bool
	reprise   bool
	unwritten bool
}

// prunedAndRestored gives a bench whose file a, x on t1, t2 and t3, had t3's copy sent to the trash by atoll prune, then
// put back in place by atoll trash restore, t1 written y directly before it or after it.
func prunedAndRestored(t *testing.T, tc restoreCase) *bench {
	t.Helper()
	b := newBench(t, "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "a", "x")
	}
	b.scan(true)
	s, err := trash.Open(t.Context(), b.db, b.config, b, true)
	if err != nil {
		t.Fatal(err)
	}
	var pruned []trash.PruneItem
	if _, err := s.Prune(t.Context(), func(i *trash.PruneItem) error { pruned = append(pruned, *i); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if len(pruned) != 1 || pruned[0].Disk != "t3" || pruned[0].Outcome != trash.OutcomeTrashed {
		t.Fatalf("%+v", pruned)
	}
	if tc.before {
		b.changeAgain("t1", "a", "y")
	}
	want := trash.OutcomeRestored
	if tc.reprise {
		b.fail[b.dirs["t3"]] = func(call, _ string) error {
			if call == "sync" {
				return syscall.EIO
			}
			return nil
		}
		want = trash.OutcomeIOError
	}
	if s, err = trash.Open(t.Context(), b.db, b.config, b, true); err != nil {
		t.Fatal(err)
	}
	var outcomes []string
	if _, err := s.Restore(t.Context(), "a", func(i *trash.EntryItem) error { outcomes = append(outcomes, i.Outcome); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Close()
	delete(b.fail, b.dirs["t3"])
	if len(outcomes) != 1 || outcomes[0] != want || b.read("t3", "a") != "x" {
		t.Fatalf("%v; t3 holds %q", outcomes, b.read("t3", "a"))
	}
	if !tc.before && !tc.unwritten {
		b.changeAgain("t1", "a", "y")
	}
	return b
}

// markedOnT3 says whether t3's copy holds the mark of the restore in place (migration 0038).
func (b *bench) markedOnT3() bool {
	b.t.Helper()
	return b.count("SELECT count(*) FROM copies WHERE disk_id = 't3' AND restored = 1") == 1
}

// Flaw 104 of conformance/models/README.md (Trash.tla, NoKeptLost: FlawTrashRestoreEdited), fixed with the maintainer's
// remedy restore-decided (2026-12-17): the copy atoll trash restore puts back in place, set aside, stands beside a
// change of another copy as a change of its user's, whichever came first: of another content, the file is a conflict,
// every version kept where it is (specs.md §15.4, §17.4). The pass read t1's write as a modification and sent the
// version the user put back to the trash, overwritten, which a purge for room may take at once. A restore the reprise
// of the pass finishes is one as any other (TrashCorrupt, a restore killed between its move and its commit).
func TestARestoreInPlaceBesideAWriteNoPassDecidedIsAConflict(t *testing.T) {
	for _, tc := range []restoreCase{
		{name: "the write before the restore", before: true},
		{name: "the write after the restore"},
		{name: "the write before the restore, which the pass's reprise finishes", before: true, reprise: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := prunedAndRestored(t, tc)
			b.pass()
			b.now = max(b.now, b.ctimeOf("t1", "a")+settleNS)
			out := b.pass()
			if !slices.Contains(out.Decisions, Decision{Path: "a", Kind: "conflict"}) {
				t.Errorf("not a conflict: %+v, %+v", out.Decisions, out.Operations)
			}
			if got := b.text("SELECT state FROM files"); got != "conflict" {
				t.Errorf("the file is %s", got)
			}
			if b.read("t1", "a") != "y" || b.read("t2", "a") != "x" || b.read("t3", "a") != "x" {
				t.Errorf("t1 holds %q, t2 %q, t3 %q", b.read("t1", "a"), b.read("t2", "a"), b.read("t3", "a"))
			}
			if got := b.count("SELECT count(*) FROM trash WHERE reason = 'overwritten'"); got != 0 {
				t.Errorf("%d versions sent to a trash as overwritten, want none", got)
			}
		})
	}
}

// Flaw 104's first pass, the maintainer's remedy of 2026-12-17, migration 0038: the copy put back in place stands as
// its user's until the first pass that walks its disk takes it in, and a read that verifies it ends nothing. Before,
// a scan that verified it before any pass made it a copy as any other, and t1's write, older than the restore, a
// modification, the version put back to the trash, overwritten.
func TestARestoreInPlaceVerifiedSinceStillStandsAsItsUsers(t *testing.T) {
	b := prunedAndRestored(t, restoreCase{before: true})
	b.now = max(b.now, b.ctimeOf("t1", "a")+settleNS)
	b.scan(true)
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't3' AND verified_ns IS NOT NULL"); got != 1 {
		t.Fatalf("the scan did not verify t3's copy: %s", b.filesLine())
	}
	if !b.markedOnT3() {
		t.Fatalf("the scan ended the mark: %s", b.copyRows())
	}
	out := b.pass()
	if !slices.Contains(out.Decisions, Decision{Path: "a", Kind: "conflict"}) {
		t.Errorf("not a conflict: %+v, %+v", out.Decisions, out.Operations)
	}
	if b.read("t1", "a") != "y" || b.read("t3", "a") != "x" {
		t.Errorf("t1 holds %q, t3 %q", b.read("t1", "a"), b.read("t3", "a"))
	}
	if got := b.count("SELECT count(*) FROM trash WHERE reason = 'overwritten'"); got != 0 {
		t.Errorf("%d versions sent to a trash as overwritten, want none", got)
	}
}

// The first pass that walks the disk of the copy put back, and decides its file, nothing changed, takes it in: a write
// into another copy since is a modification, the version put back to the trash, overwritten, as any copy's.
func TestARestoreInPlaceAPassTookInIsACopyAsAnyOther(t *testing.T) {
	b := prunedAndRestored(t, restoreCase{unwritten: true})
	if !b.markedOnT3() {
		t.Fatalf("the restore left no mark: %s", b.copyRows())
	}
	if out := b.pass(); len(out.Decisions) != 0 {
		t.Fatalf("%+v", out.Decisions)
	}
	if b.markedOnT3() {
		t.Fatalf("the pass did not take the copy in: %s", b.copyRows())
	}
	b.changeAgain("t1", "a", "y")
	b.now = max(b.now, b.ctimeOf("t1", "a")+settleNS)
	out := b.pass()
	if !slices.Contains(out.Decisions, Decision{Path: "a", Kind: "modified"}) {
		t.Errorf("not a modification: %+v, %+v", out.Decisions, out.Operations)
	}
	if got := b.count("SELECT count(*) FROM trash WHERE disk_id = 't3' AND reason = 'overwritten'"); got != 1 {
		t.Errorf("%d versions before in t3's trash", got)
	}
}

// A pass that does not walk the copy's disk, or whose look does not reach it, or that leaves a disk of the file's copies
// away, takes nothing in: the mark stays, and t1's write is a conflict.
func TestARestoreInPlaceNoPassTookInStaysMarked(t *testing.T) {
	for _, tc := range []struct {
		name string
		pass func(b *bench)
	}{
		{"t3 not walked", func(b *bench) { b.passOn("t1", "t2") }},
		{"another name of t3 looked at", func(b *bench) { b.passNames("t3", watch.Named{Path: "b"}) }},
		{"t2 away", func(b *bench) {
			b.gone[b.dirs["t2"]] = true
			b.pass()
			delete(b.gone, b.dirs["t2"])
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := prunedAndRestored(t, restoreCase{unwritten: true})
			tc.pass(b)
			if !b.markedOnT3() {
				t.Fatalf("the mark ended: %s", b.copyRows())
			}
			b.changeAgain("t1", "a", "y")
			b.now = max(b.now, b.ctimeOf("t1", "a")+settleNS)
			out := b.pass()
			if !slices.Contains(out.Decisions, Decision{Path: "a", Kind: "conflict"}) {
				t.Errorf("not a conflict: %+v, %+v", out.Decisions, out.Operations)
			}
			if got := b.count("SELECT count(*) FROM trash WHERE reason = 'overwritten'"); got != 0 {
				t.Errorf("%d versions sent to a trash as overwritten, want none", got)
			}
		})
	}
}

// The mark ends with a pass whose look reached the copy alone: a dry run ends nothing, nor does a look that finds the
// copy gone; a disk taken out, failed or retired, which no pass walks again, holds no copy a modification counts, and
// keeps nothing waiting, nor does a copy still to make on a disk away (modInput).
func TestARestoreInPlaceMarkEndsWithItsLookAlone(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before func(b *bench)
		pass   func(b *bench)
		marked bool
	}{
		{"a dry run", func(*bench) {}, func(b *bench) { b.dryPass() }, true},
		{"t3's copy gone", func(b *bench) { b.remove("t3", "a") }, func(b *bench) { b.pass() }, true},
		{"t2 failed", func(b *bench) { b.takeOut("t2", "failed") }, func(b *bench) { b.pass() }, false},
		{"t2 retired", func(b *bench) { b.takeOut("t2", "retired") }, func(b *bench) { b.pass() }, false},
		{"t2's copy to make, t2 away", func(b *bench) {
			b.exec("UPDATE copies SET state = 'pending' WHERE disk_id = 't2'")
			b.gone[b.dirs["t2"]] = true
		}, func(b *bench) { b.pass() }, false},
		{"t2 away", func(b *bench) { b.gone[b.dirs["t2"]] = true }, func(b *bench) { b.pass() }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := prunedAndRestored(t, restoreCase{unwritten: true})
			tc.before(b)
			tc.pass(b)
			if b.markedOnT3() != tc.marked {
				t.Errorf("marked %v, want %v: %s", b.markedOnT3(), tc.marked, b.copyRows())
			}
		})
	}
}

package jobs

import (
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/trash"
)

// restoreCase says when t1 is written directly around the restore, and whether the restore's fsync fails after its
// move, which leaves its operation to the reprise of the next command.
type restoreCase struct {
	name    string
	before  bool
	reprise bool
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
	if !tc.before {
		b.changeAgain("t1", "a", "y")
	}
	return b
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

// The copy put back in place is set aside until a read verifies it (specs.md §7): once a scan has read it, it is a
// copy as any other, and a write into another is a modification, its version to the trash, overwritten.
func TestARestoreInPlaceVerifiedSinceIsACopyAsAnyOther(t *testing.T) {
	b := prunedAndRestored(t, restoreCase{before: true})
	b.now = max(b.now, b.ctimeOf("t1", "a")+settleNS)
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't3' AND verified_ns IS NOT NULL"); got != 0 {
		t.Fatalf("t3's copy verified before the scan: %s", b.filesLine())
	}
	b.scan(true)
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't3' AND verified_ns IS NOT NULL"); got != 1 {
		t.Fatalf("the scan did not verify t3's copy: %s", b.filesLine())
	}
	out := b.pass()
	if !slices.Contains(out.Decisions, Decision{Path: "a", Kind: "modified"}) {
		t.Errorf("not a modification: %+v, %+v", out.Decisions, out.Operations)
	}
	// t3's copy, surplus at level 2, goes and is not made again.
	if got := b.count("SELECT count(*) FROM trash WHERE disk_id = 't3' AND reason = 'overwritten'"); got != 1 {
		t.Errorf("%d versions before in t3's trash", got)
	}
}

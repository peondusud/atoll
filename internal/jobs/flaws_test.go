//go:build flaws

package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/trash"
)

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 104 of conformance/models/README.md, found by TLC in Trash.tla's TrashCorrupt on 2026-12-17: a user writes
// into a copy of a file directly, then, before a pass decides that write, puts back with atoll trash restore the
// version the file had, an entry prune sent to the trash. The restore records its copy as the file's own version, as
// the catalog has not seen the write; the next pass reads the write as a modification and sends the version the user
// just put back to the trash, overwritten, which a purge for room may take before its retention. The user's last act
// is undone with no conflict said.
func TestFlaw104ARestoreAfterAnEditNoPassDecidedIsKept(t *testing.T) {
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
	// The user's write first, then the restore of the version before it, no pass between.
	b.changeAgain("t1", "a", "y")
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
	if len(outcomes) != 1 || outcomes[0] != trash.OutcomeRestored || b.read("t3", "a") != "x" {
		t.Fatalf("%v; t3 holds %q", outcomes, b.read("t3", "a"))
	}
	b.pass()
	b.now = max(b.now, b.ctimeOf("t1", "a")+settleNS)
	out := b.pass()
	t.Logf("decisions %+v, operations %+v", out.Decisions, out.Operations)
	if !b.exists("t3", "media/a") {
		t.Errorf("the version the user put back last is gone from t3: %d entries overwritten",
			b.count("SELECT count(*) FROM trash WHERE reason = 'overwritten'"))
	}
	if got := b.text("SELECT state FROM files"); got != "conflict" {
		t.Errorf("the file is %s, not a conflict of the write and the restore", got)
	}
}

package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A pass at rest lets go of an operation of the view that nothing has taken in for a day (specs.md §21.2, An operation
// nothing takes in; the maintainer's choice of 2026-12-20, "the net"). Here a film renamed through the view is removed at
// its new name directly, on the one disk the rename had reached, and a folder is made through the view at its old name,
// where the others hold it still: both stay there, and only the user can say which is to go. Before, the view refused a
// folder's rename above that name for good.
func TestAnOperationNothingTakesInIsLetGoADayLater(t *testing.T) {
	const film, to, other = "Shows/film.mkv", "Shows/to.mkv", "Films/other.mkv"
	day := letGoAfter.Nanoseconds()
	for _, form := range []struct {
		name string
		// after is the operation's age at the last pass, and before what comes right before that pass.
		after  int64
		before func(b *bench)
		stays  bool
	}{
		{"a day later", day, func(*bench) {}, false},
		{"a nanosecond before a day", day - 1, func(*bench) {}, true},
		{"a disk away", day, func(b *bench) { b.gone[b.dirs["t3"]] = true }, true},
		{"a disk failed", day, func(b *bench) { b.neverReadAgain("failed", "t3") }, false},
		{"a clock running", day, func(b *bench) { b.remove("t2", other) }, true},
		{"its file in conflict", day, func(b *bench) { b.inConflict(film) }, true},
		{"a later one at its name", day, func(b *bench) { b.inConflict(other, film) }, true},
	} {
		t.Run(form.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"30s\"\nreplicas = 2\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				b.write(id, "rest.mkv", "the rest")
				b.write(id, film, "a film")
				b.write(id, other, "another")
			}
			b.scan(true)
			settlesThroughView(t, b)
			pastTick()
			v := b.viewOf()
			if err := v.Rename(t.Context(), film, to, false, viewer); err != nil {
				t.Fatal(err)
			}
			b.remove("t1", to)
			if _, err := v.Mkdir(t.Context(), film, 0o755, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			b.duePasses(4)
			if n := b.heldOpen(); n != 1 {
				t.Fatalf("%d operations of the view wait, not 1: %s; %s", n, b.filesLine(), b.text("SELECT COALESCE(group_concat(id || ' ' || kind || ' ' || CAST(lpath AS TEXT) || ' ' || disk_id || ' ' || state), '') FROM view_ops WHERE taken_ns IS NULL"))
			}
			form.before(b)
			b.now = int64(b.count("SELECT at_ns FROM view_ops WHERE taken_ns IS NULL AND state = 'done'")) + form.after
			out := b.pass()
			if n := b.heldOpen(); (n != 0) != form.stays {
				t.Errorf("%d operations of the view wait: %s", n, b.filesLine())
			}
			if !form.stays && (!out.NextDue.Valid || out.NextDue.Int64 != b.now) {
				t.Errorf("the next pass is due at %v, not at once", out.NextDue)
			}
		})
	}
}

// heldOpen counts the operations of the view done and not taken in.
func (b *bench) heldOpen() int {
	b.t.Helper()
	return b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = ?", catalog.OpDone)
}

// inConflict sets files of the catalog in conflict, as a pass that found two versions leaves them.
func (b *bench) inConflict(paths ...string) {
	b.t.Helper()
	for _, path := range paths {
		if _, err := b.db.ExecContext(b.t.Context(), "UPDATE files SET state = 'conflict' WHERE lpath = ?", []byte(path)); err != nil {
			b.t.Fatal(err)
		}
	}
}

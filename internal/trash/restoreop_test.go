package trash

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/watch"
)

// restoredOp restores the entry an operation names, to its own disk or to another, and gives the outcomes, the
// summary and the error.
func (b *bench) restoredOp(op int, to string, apply bool) ([]string, *Summary, error) {
	b.t.Helper()
	s, err := Open(b.t.Context(), b.db, b.config, b, apply)
	if err != nil {
		b.t.Fatal(err)
	}
	defer s.Close()
	var outcomes []string
	summary, err := s.RestoreOp(b.t.Context(), int64(op), to, func(i *EntryItem) error {
		if i.OpID != int64(op) {
			b.t.Errorf("told of the entry of the operation %d", i.OpID)
		}
		outcomes = append(outcomes, i.Outcome)
		return nil
	})
	if err != nil {
		return outcomes, summary, err
	}
	if err := s.Finish(b.t.Context()); err != nil {
		b.t.Fatal(err)
	}
	return outcomes, summary, nil
}

// twoEntries leaves two entries of a in t3's trash, of the operations 1 and 2, and gives the inode of each.
func twoEntries(t *testing.T) (b *bench, first, second uint64) {
	t.Helper()
	b = newBench(t)
	b.prune()
	b.write("t3", "a", "x")
	if _, err := watch.Scan(t.Context(), b.db, b.config, b, watch.Options{Full: true}); err != nil {
		t.Fatal(err)
	}
	if items, _ := b.prune(); len(items) != 1 || items[0].Outcome != OutcomeTrashed {
		t.Fatalf("the second prune: %+v", items)
	}
	if got := b.text("SELECT group_concat(op_id) FROM (SELECT op_id FROM trash ORDER BY op_id)"); got != "1,2" {
		t.Fatalf("the trash holds the operations %s", got)
	}
	return b, inodeOf(t, b.inTrash(1, "a")), inodeOf(t, b.inTrash(2, "a"))
}

// An entry named by its operation goes back, whichever the newest of its path is: the older of two here, which a
// restore of the path never reaches, and the newer stays. Its path then taken, the newer named stays too; and an
// operation whose entry is gone names none (specs.md §17.4; the maintainer's decision of 2026-12-09).
func TestARestoreOfTheEntryAnOperationNames(t *testing.T) {
	b, first, second := twoEntries(t)
	outcomes, summary, err := b.restoredOp(1, "", true)
	if err != nil || !slices.Equal(outcomes, []string{OutcomeRestored}) || summary.Stayed != 0 || summary.ToDo != 0 || !summary.Applied {
		t.Fatalf("%v, %+v, %v", outcomes, summary, err)
	}
	if got := inodeOf(t, filepath.Join(b.dirs["t3"], "media", "a")); got != first {
		t.Errorf("the path holds the inode %d, and the entry named held %d", got, first)
	}
	if got := inodeOf(t, b.inTrash(2, "a")); got != second {
		t.Errorf("the newer entry holds the inode %d, and held %d", got, second)
	}
	if got := b.text("SELECT group_concat(op_id) FROM trash"); got != "2" {
		t.Errorf("the trash holds the operations %s", got)
	}
	if got := b.text("SELECT kind || ' ' || state FROM ops WHERE id = 3"); got != "restore done" {
		t.Errorf("the operation is %q", got)
	}
	outcomes, summary, err = b.restoredOp(2, "", true)
	if err != nil || !slices.Equal(outcomes, []string{OutcomePathTaken}) || summary.Stayed != 1 {
		t.Errorf("the newer, its path taken: %v, %+v, %v", outcomes, summary, err)
	}
	for _, op := range []int{1, 3, 99} {
		outcomes, summary, err = b.restoredOp(op, "", true)
		if !errors.Is(err, ErrNoEntry) || summary != nil || len(outcomes) != 0 {
			t.Errorf("the operation %d, no entry's: %v, %+v, %v", op, outcomes, summary, err)
		}
	}
	if got := b.count("SELECT count(*) FROM ops"); got != 3 {
		t.Errorf("%d operations: one that names no entry journals nothing", got)
	}
}

// Without --yes it says what it would do, counts it, and writes nothing.
func TestARestoreByOperationThatMayNotWrite(t *testing.T) {
	b, _, _ := twoEntries(t)
	outcomes, summary, err := b.restoredOp(1, "", false)
	if err != nil || !slices.Equal(outcomes, []string{OutcomeToRestore}) || summary.ToDo != 1 || summary.Stayed != 0 || summary.Applied {
		t.Fatalf("%v, %+v, %v", outcomes, summary, err)
	}
	if b.sourceThere() || b.count("SELECT count(*) FROM ops") != 2 || b.count("SELECT count(*) FROM trash") != 2 {
		t.Error("something was written")
	}
}

// With a disk given, the entry named is copied there, and stays in its trash; given its own disk, it is moved back.
func TestARestoreByOperationToADisk(t *testing.T) {
	b, _, _ := twoEntries(t)
	if err := os.Remove(filepath.Join(b.dirs["t1"], "media", "a")); err != nil {
		t.Fatal(err)
	}
	outcomes, summary, err := b.restoredOp(1, "t1", true)
	if err != nil || !slices.Equal(outcomes, []string{OutcomeRestored}) || summary.Stayed != 0 {
		t.Fatalf("%v, %+v, %v", outcomes, summary, err)
	}
	if b.read("t1", "a") != "x" || b.sourceThere() || b.count("SELECT count(*) FROM trash") != 2 {
		t.Errorf("t1 holds %q, t3 its copy %v, the trash %d entries", b.read("t1", "a"), b.sourceThere(), b.count("SELECT count(*) FROM trash"))
	}
	if got := b.text("SELECT kind || ' ' || disk_id FROM ops WHERE id = 3"); got != "create t1" {
		t.Errorf("the operation is %q", got)
	}
	outcomes, _, err = b.restoredOp(2, "t3", true)
	if err != nil || !slices.Equal(outcomes, []string{OutcomeRestored}) || !b.sourceThere() {
		t.Fatalf("to its own disk: %v, %v, its copy back %v", outcomes, err, b.sourceThere())
	}
	if got := b.text("SELECT group_concat(op_id) FROM trash"); got != "1" {
		t.Errorf("the trash holds the operations %s", got)
	}
}

// An entry on a disk that takes no restore stays, and so do the chunks a repair saved, which never go back.
func TestARestoreByOperationOfWhatStays(t *testing.T) {
	b, _, _ := twoEntries(t)
	b.ro[b.dirs["t3"]] = true
	outcomes, summary, err := b.restoredOp(1, "", true)
	if err != nil || !slices.Equal(outcomes, []string{outcomeUnavailable}) || summary.Stayed != 1 || b.sourceThere() {
		t.Errorf("read-only: %v, %+v, %v", outcomes, summary, err)
	}
	r := rotted(t)
	if got := r.repaired(true); got != OutcomeRepaired {
		t.Fatalf("the repair: %s", got)
	}
	chunks := r.b.count("SELECT op_id FROM trash WHERE reason = 'repaired'")
	outcomes, summary, err = r.b.restoredOp(chunks, "", true)
	if err != nil || !slices.Equal(outcomes, []string{OutcomeNotACopy}) || summary.Stayed != 1 {
		t.Errorf("a repair's chunks: %v, %+v, %v", outcomes, summary, err)
	}
}

// A restore of its path that this run's reprise finished does not stand for the entry named, as it does for a path:
// the older entry meets the path that restore took, and the entry the reprise put back is no entry any more.
func TestARestoreByOperationAfterAReprise(t *testing.T) {
	b, _, _ := twoEntries(t)
	b.failOn("t3", "sync", syscall.EIO)
	if got := b.restoredBy("a", true); !slices.Equal(got, []string{OutcomeIOError}) {
		t.Fatalf("%v", got)
	}
	delete(b.fail, b.dirs["t3"])
	outcomes, summary, err := b.restoredOp(1, "", true)
	if err != nil || !slices.Equal(outcomes, []string{OutcomePathTaken}) || summary.Stayed != 1 {
		t.Errorf("the older entry, after the reprise: %v, %+v, %v", outcomes, summary, err)
	}
	if _, _, err := b.restoredOp(2, "", true); !errors.Is(err, ErrNoEntry) {
		t.Errorf("the entry the reprise put back: %v", err)
	}
}

// What the caller's function returns stops it, and a catalog that cannot be read is the catalog's failure.
func TestARestoreByOperationStops(t *testing.T) {
	b, _, _ := twoEntries(t)
	s := b.opened()
	stop := errors.New("stop")
	if _, err := s.RestoreOp(t.Context(), 1, "", func(*EntryItem) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("%v", err)
	}
	s.Close()
	s = b.opened()
	if err := b.db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestoreOp(t.Context(), 2, "", func(*EntryItem) error { return nil }); err == nil || errors.Is(err, ErrNoEntry) {
		t.Errorf("a closed catalog: %v", err)
	}
}

// EIO as the entry named goes back loses its disk for the run, which the summary says, and the restore stays planned;
// the next run's reprise finishes it, and the operation then names no entry: its file is back.
func TestARestoreByOperationThatLosesItsDisk(t *testing.T) {
	b, first, _ := twoEntries(t)
	b.failOn("t3", "sync", syscall.EIO)
	outcomes, summary, err := b.restoredOp(1, "", true)
	if err != nil || !slices.Equal(outcomes, []string{OutcomeIOError}) || !summary.DiskLost || summary.Stayed != 1 {
		t.Fatalf("%v, %+v, %v", outcomes, summary, err)
	}
	delete(b.fail, b.dirs["t3"])
	if _, _, err := b.restoredOp(1, "", true); !errors.Is(err, ErrNoEntry) {
		t.Errorf("the entry the reprise put back: %v", err)
	}
	if got := inodeOf(t, filepath.Join(b.dirs["t3"], "media", "a")); got != first {
		t.Errorf("the path holds the inode %d, and the entry named held %d", got, first)
	}
}

// Two rows of the trash under one operation, which nothing writes and no constraint forbids, are both what the
// operation names: each is looked at, by path.
func TestARestoreByOperationOfTwoRows(t *testing.T) {
	b, _, _ := twoEntries(t)
	b.exec("INSERT INTO trash(lpath, disk_id, trash_path, op_id, reason, deleted_ns, expires_ns) " +
		"SELECT CAST('b' AS BLOB), disk_id, CAST('2026-01-01/1/b' AS BLOB), op_id, reason, deleted_ns, expires_ns FROM trash WHERE op_id = 1")
	outcomes, summary, err := b.restoredOp(1, "", false)
	if err != nil || len(outcomes) != 2 || summary.ToDo+summary.Stayed != 2 {
		t.Errorf("%v, %+v, %v", outcomes, summary, err)
	}
}

package trash

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// stoppedAt runs a run that stops at a point, as kill -9 would: what it committed stays, nothing after it runs.
func (b *bench) stoppedAt(point string, run func()) {
	b.t.Helper()
	stop := errors.New("stopped")
	b.at[point] = func() { panic(stop) } //nolint:forbidigo // what stands for kill -9
	defer func() {
		delete(b.at, point)
		if err, ok := recover().(error); !ok || !errors.Is(err, stop) {
			b.t.Fatalf("it did not stop at %s: %v", point, err)
		}
	}()
	run()
}

// keptInTheTrash says that the file at the entry's name in the trash holds text, its entry still there, and that the
// operation that would have purged or restored it was undone with an op-undone event.
func keptInTheTrash(t *testing.T, b *bench, kind, text string) {
	t.Helper()
	data, err := os.ReadFile(b.inTrash(1, "a"))
	if err != nil || string(data) != text {
		t.Errorf("the file in the trash: %q, %v", data, err)
	}
	if b.sourceThere() {
		t.Error("something came back at the path")
	}
	if got := b.count("SELECT count(*) FROM trash WHERE op_id = 1"); got != 1 {
		t.Errorf("%d entries", got)
	}
	if got := b.text("SELECT group_concat(state) FROM ops WHERE kind = '" + kind + "'"); got != catalog.OpUndone {
		t.Errorf("the %s is %q", kind, got)
	}
	if got := b.count("SELECT count(*) FROM events WHERE kind = 'op-undone'"); got != 1 {
		t.Errorf("%d events op-undone", got)
	}
	if got := b.count("SELECT count(*) FROM ops WHERE state = 'planned'"); got != 0 {
		t.Errorf("%d operations left planned", got)
	}
}

// An entry records the size and the modification time its move to the trash compared the copy with, at its disk's
// own precision: the copy's row's (migration 0031, specs.md §9, §17.1).
func TestAnEntryRecordsTheModificationTimeOfItsFile(t *testing.T) {
	b := newBench(t)
	want := b.text("SELECT mtime_ns FROM copies WHERE disk_id = 't3'")
	b.prune()
	st, err := os.Stat(b.inTrash(1, "a"))
	if err != nil {
		t.Fatal(err)
	}
	if got := b.text("SELECT mtime_ns FROM trash WHERE op_id = 1"); got != want || got != strconv.FormatInt(st.ModTime().UnixNano(), 10) {
		t.Errorf("the entry records %s, its copy's row %s, the file %d", got, want, st.ModTime().UnixNano())
	}
	if got := b.text("SELECT size FROM trash WHERE op_id = 1"); got != "1" {
		t.Errorf("the entry records a size of %s", got)
	}
}

// A file at an entry's name in the trash with the entry's inode, and not its size or its modification time, written
// there since or one that took the inode number of the entry gone, is not the entry: a purge leaves it, undone with an
// op-undone event, the outcome changed, and so does a restore, the file and its entry left as they are (migration
// 0031, specs.md §17.2). By the inode alone, the purge removed it, and the restore put it at the path as the entry.
func TestAnEntryNoLongerAsItRecordsItIsNeitherPurgedNorRestored(t *testing.T) {
	for _, tc := range notTheCopy {
		t.Run("purged/"+tc.name, func(t *testing.T) {
			b := newBench(t)
			b.prune()
			tc.change(t, b.inTrash(1, "a"))
			if outcomes, _ := b.purgedAll(); !slices.Equal(outcomes, []string{OutcomeChanged}) {
				t.Fatalf("%v", outcomes)
			}
			keptInTheTrash(t, b, catalog.OpUnlink, tc.text)
		})
		t.Run("restored/"+tc.name, func(t *testing.T) {
			b := newBench(t)
			b.prune()
			tc.change(t, b.inTrash(1, "a"))
			if got := b.restoredBy("a", true); !slices.Equal(got, []string{OutcomeChanged}) {
				t.Fatalf("%v", got)
			}
			keptInTheTrash(t, b, catalog.OpRestore, tc.text)
		})
	}
}

// An entry from before migration 0031, which records no modification time, is known by its inode alone, as before: a
// file at its name with its inode is purged, or restored, whatever its size and time (specs.md §17.2).
func TestAnEntryFromBeforeTheMigrationIsKnownByItsInodeAlone(t *testing.T) {
	tc := notTheCopy[0]
	t.Run("purged", func(t *testing.T) {
		b := newBench(t)
		b.prune()
		b.exec("UPDATE trash SET mtime_ns = NULL")
		tc.change(t, b.inTrash(1, "a"))
		if outcomes, _ := b.purgedAll(); !slices.Equal(outcomes, []string{OutcomePurged}) {
			t.Fatalf("%v", outcomes)
		}
		if _, err := os.Lstat(b.inTrash(1, "a")); !os.IsNotExist(err) {
			t.Errorf("the name in the trash: %v", err)
		}
	})
	t.Run("restored", func(t *testing.T) {
		b := newBench(t)
		b.prune()
		b.exec("UPDATE trash SET mtime_ns = NULL")
		tc.change(t, b.inTrash(1, "a"))
		if got := b.restoredBy("a", true); !slices.Equal(got, []string{OutcomeRestored}) {
			t.Fatalf("%v", got)
		}
		if got := b.sourceText(); got != tc.text {
			t.Errorf("the path holds %q", got)
		}
	})
}

// A purge or a restore that a crash left planned is resolved by its reprise against what the entry records, as its
// run does: the file at the entry's name with its inode alone and not its size or time is not the entry, never
// removed nor taken back, the operation undone with an event; a restore whose move went through, the file at the path
// written since, leaves it there, as a path is anyone's, undone with an event; with the entry as it records it, the
// reprise ends them as before (specs.md §17.2).
func TestARepriseKnowsAnEntryByMoreThanItsInode(t *testing.T) {
	for _, tc := range notTheCopy {
		t.Run("a purge journaled/"+tc.name, func(t *testing.T) {
			b := newBench(t)
			b.prune()
			b.stoppedAt("journaled", func() { b.purgedAll() })
			tc.change(t, b.inTrash(1, "a"))
			b.session(true)
			keptInTheTrash(t, b, catalog.OpUnlink, tc.text)
		})
		t.Run("a restore journaled/"+tc.name, func(t *testing.T) {
			b := newBench(t)
			b.prune()
			b.stoppedAt("journaled", func() { b.restoredBy("a", true) })
			tc.change(t, b.inTrash(1, "a"))
			b.session(true)
			keptInTheTrash(t, b, catalog.OpRestore, tc.text)
		})
		t.Run("a restore moved/"+tc.name, func(t *testing.T) {
			b := newBench(t)
			b.prune()
			b.stoppedAt("moved", func() { b.restoredBy("a", true) })
			if !b.sourceThere() {
				t.Fatal("the move did not go through")
			}
			tc.change(t, filepath.Join(b.dirs["t3"], "media", "a"))
			b.session(true)
			if got := b.sourceText(); got != tc.text {
				t.Errorf("the path holds %q", got)
			}
			if got := b.text("SELECT state FROM ops WHERE kind = 'restore'"); got != catalog.OpUndone {
				t.Errorf("the restore is %q", got)
			}
			if got := b.count("SELECT count(*) FROM events WHERE kind = 'op-undone'"); got != 1 {
				t.Errorf("%d events op-undone", got)
			}
			if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't3'"); got != 0 {
				t.Errorf("%d copies recorded on t3", got)
			}
		})
	}
	t.Run("a purge journaled, the entry as it records it", func(t *testing.T) {
		b := newBench(t)
		b.prune()
		b.stoppedAt("journaled", func() { b.purgedAll() })
		b.session(true)
		if got := b.text("SELECT state FROM ops WHERE kind = 'unlink'"); got != catalog.OpUndone {
			t.Errorf("the purge is %q", got)
		}
		if got := b.count("SELECT count(*) FROM events WHERE kind = 'op-undone'"); got != 0 {
			t.Errorf("%d events op-undone", got)
		}
	})
	t.Run("a restore moved, the entry as it records it", func(t *testing.T) {
		b := newBench(t)
		b.prune()
		b.stoppedAt("moved", func() { b.restoredBy("a", true) })
		b.session(true)
		if got := b.text("SELECT state FROM ops WHERE kind = 'restore'"); got != catalog.OpDone {
			t.Errorf("the restore is %q", got)
		}
		if got := b.sourceText(); got != "x" {
			t.Errorf("the path holds %q", got)
		}
	})
}

// A restore to another disk reads the entry's file only as the entry records it (migration 0031): one written in the
// trash since, its inode kept, gives changed, with an op-undone event, and nothing is copied (specs.md §17.2, §17.4).
func TestARestoreToOfAnEntryNoLongerAsItRecordsIt(t *testing.T) {
	for _, tc := range notTheCopy {
		t.Run(tc.name, func(t *testing.T) {
			b := pruned(t)
			tc.change(t, b.inTrash(1, "a"))
			if outcomes, _ := b.restoredTo("a", "t1", true); !slices.Equal(outcomes, []string{OutcomeChanged}) {
				t.Fatalf("%v", outcomes)
			}
			if got := b.count("SELECT count(*) FROM events WHERE kind = 'op-undone'"); got != 1 {
				t.Errorf("%d events", got)
			}
			if b.read("t1", "a") != "" {
				t.Error("the file was copied")
			}
		})
	}
}

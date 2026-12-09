package trash

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/layout"
)

// markOtherPool gives a disk the marker of another pool behind the session's back, after its mount check: the
// confirmation that next opens the disk to write reads it (specs.md §10).
func (b *bench) markOtherPool(id string) {
	b.t.Helper()
	var uuid string
	for i := range b.config.Disks {
		if b.config.Disks[i].ID == id {
			uuid = b.config.Disks[i].UUID
		}
	}
	text, err := layout.MarkerText(layout.Marker{PoolID: "other", DiskID: id, FSUUID: uuid})
	if err != nil {
		b.t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(b.dirs[id], "Atoll"), 0o755); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.dirs[id], "Atoll", layout.MarkerName), []byte(text), 0o644); err != nil {
		b.t.Fatal(err)
	}
}

// A disk the session could write to when it began, whose marker the confirmation that opens it finds naming another
// pool, takes nothing from whatever opened it: no copy restored to it, no folder removed, no link of the guard removed
// (specs.md §10).
func TestNothingIsWrittenToADiskFoundOfAnotherPool(t *testing.T) {
	t.Run("a restore to it", func(t *testing.T) {
		b := pruned(t)
		s := b.opened()
		b.markOtherPool("t1")
		if !s.Writable("t1") {
			t.Fatal("t1 cannot be written to before it is opened")
		}
		var outcomes []string
		if _, err := s.RestoreTo(t.Context(), "a", "t1", func(i *EntryItem) error {
			outcomes = append(outcomes, i.Outcome)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if len(outcomes) != 1 || outcomes[0] != outcomeUnavailable || b.read("t1", "a") != "" || b.createState() != "" {
			t.Errorf("%v; t1 holds %q, a copy %q", outcomes, b.read("t1", "a"), b.createState())
		}
	})
	t.Run("a folder a user removed", func(t *testing.T) {
		b := newBench(t)
		b.addFiles("d/x")
		b.prune()
		s := b.opened()
		b.markOtherPool("t3")
		if !s.Writable("t3") {
			t.Fatal("t3 cannot be written to before it is opened")
		}
		if err := s.RemoveUserFolder(t.Context(), "t3", "d", ""); err != nil {
			t.Fatal(err)
		}
		if !b.there("t3", "d") || b.count("SELECT count(*) FROM ops WHERE kind = 'rmdir'") != 0 {
			t.Error("the folder went")
		}
	})
	t.Run("the link guard turned off", func(t *testing.T) {
		b := newBench(t)
		if items, lost := b.guarded("t3", true); lost || len(items) != 0 {
			t.Fatalf("the guard on: %+v, lost %v", items, lost)
		}
		f := b.fileA()
		link := b.linkOf("t3", f.ID)
		s := b.opened()
		b.markOtherPool("t3")
		if !s.Writable("t3") {
			t.Fatal("t3 cannot be written to before it is opened")
		}
		if err := s.Guard(t.Context(), "t3", false, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(link); err != nil || b.count("SELECT count(*) FROM ops WHERE kind = 'unlink'") != 0 {
			t.Errorf("the link: %v; %d unlinks journaled", err, b.count("SELECT count(*) FROM ops WHERE kind = 'unlink'"))
		}
	})
}

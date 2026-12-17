package writer

import (
	"os"
	"path/filepath"
	"testing"
)

// A folder's removal through the view that went on to one holder is done, though another holder holds at the name
// another folder than its check found there, put there since, which stays: the caller is told the folder is removed,
// as it is from the view (specs.md §21.2; scrutineer's finding 9, 2026-12-09).
func TestAFolderRemovedFromOneHolderIsDoneThoughAnotherChangedSinceItsCheck(t *testing.T) {
	b := newBench(t, "ext4")
	for _, disk := range []string{"t1", "t2"} {
		if err := os.MkdirAll(filepath.Join(b.mount[disk], "media", "Series"), 0o755); err != nil {
			t.Fatal(err)
		}
		b.exec(`INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by) VALUES (CAST('Series' AS BLOB), ?, 'dir', 493, 5, 'user')`, disk)
	}
	media := filepath.Join(b.mount["t1"], "media")
	planted := filepath.Join(media, "Planted")
	if err := os.Mkdir(planted, 0o755); err != nil {
		t.Fatal(err)
	}
	calls := b.swapAt("t1", "", "Series", 2, func() {
		if err := os.Rename(filepath.Join(media, "Series"), filepath.Join(media, "Series.old")); err != nil {
			t.Error(err)
		}
		if err := os.Rename(planted, filepath.Join(media, "Series")); err != nil {
			t.Error(err)
		}
	})
	if err := b.w.Rmdir(t.Context(), "Series", root); err != nil {
		t.Errorf("the removal: %v, want it done, at the calls %v", err, calls())
	}
	if _, err := os.Stat(filepath.Join(b.mount["t2"], "media", "Series")); !os.IsNotExist(err) {
		t.Errorf("Series on t2: %v, want it removed", err)
	}
	if _, err := os.Stat(filepath.Join(media, "Series")); err != nil {
		t.Errorf("the folder put at Series on t1 since: %v, want it there", err)
	}
	if got := b.viewStates("rmdir"); len(got) != 1 || got[0] != "done" {
		t.Errorf("the removal's row: %v, want it done", got)
	}
}

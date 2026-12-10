package writer

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A file whose only copy was found corrupt holds its path in the view, as mergerfs goes on presenting it (specs.md
// §21.2; invariant 14's exception; the maintainer's decision of 2026-12-09). It left the view: a file made at its path
// landed on the disk with the most room, a second file at one path, or met the corrupt copy on its own disk. Now the
// name is there, it reads, and a deletion sends it to the trash as any file's copy.
func TestAFilesLastCopyCorruptHoldsItsPath(t *testing.T) {
	b := newBench(t, "ext4")
	ctx := t.Context()
	if err := os.Remove(filepath.Join(b.mount["t1"], "media", "Films", "a.mkv")); err != nil {
		t.Fatal(err)
	}
	b.exec("DELETE FROM copies WHERE disk_id = 't1'")
	b.exec("UPDATE copies SET state = 'corrupt'")
	b.exec("UPDATE files SET state = 'corrupt'")
	n := b.lookup("Films/a.mkv")
	if n == nil || n.Disk != "t2" {
		t.Fatalf("a file whose only copy is corrupt presents %+v, want t2's copy", n)
	}
	if got, err := b.readThrough("Films/a.mkv"); err != nil || got != "from t2" {
		t.Errorf("read %q, %v, want what the copy holds", got, err)
	}
	if _, _, err := b.w.Create(ctx, "Films/a.mkv", 0o644, root); !errors.Is(err, ErrExists) {
		t.Errorf("a file made at its path: %v, want that the name is there", err)
	}
	if _, err := os.Lstat(filepath.Join(b.mount["t1"], "media", "Films", "a.mkv")); !os.IsNotExist(err) {
		t.Errorf("a second file was made at its path on t1: %v", err)
	}
	if err := b.w.Unlink(ctx, "Films/a.mkv", root); err != nil {
		t.Fatalf("its deletion: %v", err)
	}
	if n := b.lookup("Films/a.mkv"); n != nil {
		t.Errorf("deleted, it still presents %+v", n)
	}
	if got := b.trashed("t2"); len(got) != 1 {
		t.Errorf("t2's trash holds %v, want the copy", got)
	}
}

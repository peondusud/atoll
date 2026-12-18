package writer

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

// Stopped once its copy was at its name on the other disk, before its trash was journaled, a move whose copy left on
// the full disk was replaced there directly by another file, a new inode at its path, has nothing of it left there:
// its reprise ends it done, the moved copy the file, and leaves the other file as it is, for a pass to find (specs.md
// §21.2). Neither its trash nor its removal at its path reaches a file the move never left.
func TestAMoveWhoseLeftCopyWasReplacedEndsDone(t *testing.T) {
	b := moveBench(t, "", 500, 400)
	f := b.startNew()
	b.full("t1", "new.mkv", syscall.ENOSPC)
	if !b.stopAt("move-placed", func() { _, _ = f.WriteAt([]byte(second), int64(len(first))) }) {
		t.Fatal("no stop")
	}
	b.machine.setFail(b.mount["t1"], nil)
	at := filepath.Join(b.mount["t1"], "media", "Films", "new.mkv")
	if err := os.Remove(at); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at, []byte("another file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := b.w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	if b.on("t1", "Films/new.mkv") != "another file" || b.on("t2", "Films/new.mkv") != first {
		t.Errorf("t1 %q, t2 %q", b.on("t1", "Films/new.mkv"), b.on("t2", "Films/new.mkv"))
	}
	if got := b.moves(); !slices.Equal(got, []string{"t1>t2:done:create:done"}) {
		t.Errorf("the moves: %v", got)
	}
	if b.planned() != 0 {
		t.Errorf("%d operations left planned", b.planned())
	}
}

// Stopped once its copy was made in tmp/ of the other disk, before it was placed at its name, a move whose name there
// another file took meanwhile never placed anything: its reprise drops its part and undoes it, the copy left on the full
// disk the file, and the other file stays as it is (specs.md §21.2).
func TestAMoveWhoseNameAnotherFileTookIsUndone(t *testing.T) {
	b := moveBench(t, "", 500, 400)
	f := b.startNew()
	b.full("t1", "new.mkv", syscall.ENOSPC)
	if !b.stopAt("move-copied", func() { _, _ = f.WriteAt([]byte(second), int64(len(first))) }) {
		t.Fatal("no stop")
	}
	b.machine.setFail(b.mount["t1"], nil)
	if err := os.MkdirAll(filepath.Join(b.mount["t2"], "media", "Films"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.mount["t2"], "media", "Films", "new.mkv"), []byte("another file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := b.w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	if b.on("t1", "Films/new.mkv") != first || b.on("t2", "Films/new.mkv") != "another file" {
		t.Errorf("t1 %q, t2 %q", b.on("t1", "Films/new.mkv"), b.on("t2", "Films/new.mkv"))
	}
	if got := b.moves(); !slices.Equal(got, []string{"t1>t2:undone:create:undone"}) {
		t.Errorf("the moves: %v", got)
	}
	if got := b.parts("t2"); len(got) != 0 {
		t.Errorf("t2's tmp/ holds %v", got)
	}
}

package writer

import (
	"os"
	"path/filepath"
	"testing"
)

// countedOpen gives how many rows of the view the writer counts handles open on.
func (b *bench) countedOpen() int {
	b.w.heldMu.Lock()
	defer b.w.heldMu.Unlock()
	return len(b.w.opened)
}

// Open opens the copy the kernel looked up while it is at its name, though the view presents another; gone from its
// name since, or with its folder, it opens what the view presents now, once, and says the copy is gone when the view
// presents nothing there any more; a row journaled for a copy that could not be opened counts no handle (flaws 9 and 10 of conformance/models/README.md; specs.md §21.2).
func TestOpenOpensTheCopyLookedUpOrWhatThePathPresentsOnceItLeft(t *testing.T) {
	for _, gone := range []string{"", "a.mkv", "."} {
		b := newBench(t, "ext4")
		ctx := t.Context()
		n := b.lookup("Films/a.mkv")
		if n.Disk != "t2" {
			t.Fatalf("the original: %+v", n)
		}
		stale := *n
		stale.Disk = "t1"
		want := "t1"
		if gone != "" {
			if err := os.RemoveAll(filepath.Join(b.mount["t1"], "media", "Films", gone)); err != nil {
				t.Fatal(err)
			}
			want = "t2"
		}
		f, err := b.w.Open(ctx, "Films/a.mkv", &stale, root)
		if err != nil {
			t.Fatalf("gone %q: %v", gone, err)
		}
		if f.Disk != want {
			t.Errorf("gone %q: the copy looked up on t1 opened on %s, want %s", gone, f.Disk, want)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		if got := b.countedOpen(); got != 0 {
			t.Errorf("gone %q: %d rows still counted open, the one of a copy that could not be opened among them", gone, got)
		}
		if gone != "a.mkv" {
			continue
		}
		// The file leaves the catalog too, as a pass that found it gone from each disk leaves it: nothing is presented at
		// its name.
		b.exec("DELETE FROM view_ops")
		b.exec("DELETE FROM copies WHERE file_id = 1")
		b.exec("DELETE FROM files WHERE id = 1")
		if n := b.lookup("Films/a.mkv"); n != nil {
			t.Fatalf("still presented: %+v", n)
		}
		if _, err := b.w.Open(ctx, "Films/a.mkv", &stale, root); err == nil {
			t.Errorf("opened, with nothing presented at its name and its copy looked up gone")
		}
	}
}

// A new file written, with view.move_on_enospc, opened again at a node of another disk than the one it is written on,
// as when it moved since the kernel looked it up, opens it where it is, and shares the row that holds it open: nothing
// is journaled at the other disk (specs.md §21.2).
func TestANewFileOpenedAgainAtAnotherDiskOpensItWhereItIs(t *testing.T) {
	b := moveBench(t, "", 500, 300)
	ctx := t.Context()
	made, n, err := b.w.Create(ctx, "Films/new.mkv", 0o644, root)
	if err != nil {
		t.Fatal(err)
	}
	if n.Disk != "t1" {
		t.Fatalf("made on %s, want t1", n.Disk)
	}
	stale := *n
	stale.Disk = "t2"
	again, err := b.w.Open(ctx, "Films/new.mkv", &stale, root)
	if err != nil {
		t.Fatal(err)
	}
	if again.Disk != "t1" {
		t.Errorf("opened again on %s, want t1, where it is written", again.Disk)
	}
	if got := b.count(`SELECT count(*) FROM view_ops WHERE lpath = CAST('Films/new.mkv' AS BLOB)`); got != 1 {
		t.Errorf("%d rows of the view at the new file, want its creation's alone", got)
	}
	for _, f := range []*File{again, made} {
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

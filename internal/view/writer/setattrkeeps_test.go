package writer

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/ops"
)

// A change of a new file's mode while it is written in parallel keeps its parts: only a change of its size, a
// truncation, drops them, as it is then no new file written once (Setattr; specs.md §12.3).
func TestAChangeOfANewFilesModeKeepsItsParts(t *testing.T) {
	b := parallelBench(t, "", 400)
	f := b.writeNew("Films/new.mkv", "a new film, written once")
	if _, err := b.w.Setattr(t.Context(), "Films/new.mkv", b.lookup("Films/new.mkv"), &ops.UserAttrs{Mode: ptr(uint32(0o600))}, Asked{Caller: root, Open: true}); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	b.w.Wait()
	if got := b.partRows(); len(got) != 1 || got[0] != "t2:done:planned" {
		t.Errorf("the parts: %v, want the one kept", got)
	}
}

// A change of a symbolic link's times gives back the link as the view presents it, its target with it (Setattr).
func TestAChangeOfASymbolicLinksTimesKeepsItsTarget(t *testing.T) {
	b := newBench(t, "ext4")
	if _, err := b.w.Symlink(t.Context(), "Films/l", "a.mkv", root); err != nil {
		t.Fatal(err)
	}
	at := fsx.TimeOf(1_700_000_000_000_000_000)
	got, err := b.w.Setattr(t.Context(), "Films/l", b.lookup("Films/l"), &ops.UserAttrs{Atime: &at, Mtime: &at}, Asked{Caller: root})
	if err != nil {
		t.Fatal(err)
	}
	if got.Target != "a.mkv" {
		t.Errorf("the link's target: %q, want a.mkv", got.Target)
	}
}

// A change of a folder's mode on every disk that holds it gives back the folder as the first of them holds it, its
// times its own, never another's (Setattr; specs.md §21.2).
func TestAChangeOfAFoldersModeGivesItAsItsFirstHolderHoldsIt(t *testing.T) {
	b := newBench(t, "ext4")
	for i, disk := range []string{"t1", "t2"} {
		at := time.Unix(1_600_000_000+int64(i)*1000, 0)
		if err := os.Chtimes(filepath.Join(b.mount[disk], "media", "Films"), at, at); err != nil {
			t.Fatal(err)
		}
	}
	got, err := b.w.Setattr(t.Context(), "Films", b.lookup("Films"), &ops.UserAttrs{Mode: ptr(uint32(0o750))}, Asked{Caller: root})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(b.mount[got.Disk], "media", "Films"))
	if err != nil {
		t.Fatal(err)
	}
	if got.MtimeNS != info.ModTime().UnixNano() {
		t.Errorf("the folder given back from %s: modified at %d, as %s holds it at %d", got.Disk, got.MtimeNS, got.Disk, info.ModTime().UnixNano())
	}
}

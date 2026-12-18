package writer

import (
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/names"
)

// A new file written through the view and closed says nothing in the log of its row held open, which its close lets go
// of, nor of tmp/, which its disk makes for a move for room (closeHandle, ensureTmp; specs.md §21.2).
func TestANewFileClosedLeavesNoWarning(t *testing.T) {
	b := moveBench(t, "", 500, 400)
	var logged lockedBuffer
	b.w.log = slog.New(slog.NewTextHandler(&logged, nil))
	f := b.startNew()
	must(t, f.Close())
	b.w.Wait()
	text := logged.String()
	for _, said := range []string{"an operation of the view stays held open", "no tmp/ on a disk the view writes a new file to"} {
		if strings.Contains(text, said) {
			t.Errorf("the log says %q:\n%s", said, text)
		}
	}
	if b.planned() != 0 {
		t.Errorf("%d operations left planned", b.planned())
	}
}

// Something new is made only in a folder the view presents, its root among them: under a name the view does not
// present, nothing is there to make it in; under a file, that file is no folder (free; specs.md §21.2).
func TestSomethingNewNeedsAFolderToBeMadeIn(t *testing.T) {
	b := newBench(t, "ext4")
	f, _, err := b.w.Create(t.Context(), "top.mkv", 0o644, root)
	if err != nil {
		t.Fatalf("at the view's root: %v", err)
	}
	must(t, f.Close())
	if b.lookup("top.mkv") == nil {
		t.Error("top.mkv not presented")
	}
	for _, tc := range []struct {
		path string
		want error
	}{
		{"Nowhere/new.mkv", ErrNotFound},
		{"Films/a.mkv/new.mkv", ErrNotFolder},
	} {
		if f, _, err := b.w.Create(t.Context(), tc.path, 0o644, root); !errors.Is(err, tc.want) {
			if f != nil {
				_ = f.Close()
			}
			t.Errorf("%s: %v, want %v", tc.path, err, tc.want)
		}
	}
}

// Something new goes only to a disk with room past min_free: both disks of 1,000 bytes with 50 free, min_free 5 %,
// have none, and nothing new is made (place; specs.md §21.2).
func TestNothingNewGoesToADiskWithNoRoomPastMinFree(t *testing.T) {
	b := newBenchWith(t, "ext4", "", 50, 50)
	if f, _, err := b.w.Create(t.Context(), "Films/new.mkv", 0o644, root); !errors.Is(err, ErrNoSpace) {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("%v, want ErrNoSpace", err)
	}
	if b.lookup("Films/new.mkv") != nil {
		t.Error("Films/new.mkv presented")
	}
}

// Only an NTFS disk refuses a name by its collision key: on ext4, which tells names apart byte for byte, Films/A.mkv
// is made beside Films/a.mkv, which both disks hold, keyed as a pass keys it (refusedOn; specs.md §15.8).
func TestAnExt4DiskTakesANameThatCollidesOnlyByItsKey(t *testing.T) {
	b := newBench(t, "ext4")
	key, ok := names.CollisionKey("Films/a.mkv")
	if !ok {
		t.Fatal("no key")
	}
	b.exec(`UPDATE files SET lpath_key = ? WHERE id = 1`, key)
	b.create("Films/A.mkv", "another film")
	n := b.lookup("Films/A.mkv")
	if n == nil {
		t.Fatal("Films/A.mkv not presented")
	}
	if got := b.on(n.Disk, "Films/A.mkv"); got != "another film" {
		t.Errorf("%s's Films/A.mkv: %q", n.Disk, got)
	}
	if b.on(n.Disk, "Films/a.mkv") == "absent" {
		t.Errorf("%s lost Films/a.mkv", n.Disk)
	}
}

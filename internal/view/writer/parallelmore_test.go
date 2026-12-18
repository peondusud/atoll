package writer

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// threeDiskBench is a bench whose files are in immediate mode, as defaults says, its [placement] as placement says too,
// with a third data disk, t3, whose free room is free3; t1 has the most.
func threeDiskBench(t *testing.T, placement, defaults string, free2, free3 int64) *bench {
	t.Helper()
	b := newBenchEdited(t, "ext4", placement+"[defaults]\nmode = \"immediate\"\n"+defaults, 500, free2, func(b *bench, text string) string {
		mount := filepath.Join(b.top, "t3")
		b.mount["t3"] = mount
		if err := os.MkdirAll(filepath.Join(mount, "media"), 0o755); err != nil {
			t.Fatal(err)
		}
		return text + fmt.Sprintf("[[disk]]\nid = \"t3\"\nuuid = \"3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c32\"\nmount = %q\nfs = \"ext4\"\n", mount)
	})
	b.machine.free[b.mount["t3"]] = free3
	return b
}

// A path the catalog holds a file at, deleted through the view and not taken in yet, gets no part when a file is made
// there again: what its copies become is the passes' to decide (specs.md §12.3).
func TestAPathTheCatalogHoldsAFileAtGetsNoPart(t *testing.T) {
	b := parallelBench(t, "", 400)
	if err := b.w.Unlink(t.Context(), "Films/a.mkv", root); err != nil {
		t.Fatal(err)
	}
	f := b.writeNew("Films/a.mkv", "made again")
	if got := b.partRows(); len(got) != 0 {
		t.Errorf("the parts: %v, want none", got)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	b.w.Wait()
}

// A disk the view has no handle on gets no part: what the view writes there would fail (specs.md §12.3).
func TestADiskTheViewHasNoHandleOnGetsNoPart(t *testing.T) {
	b := parallelBench(t, "", 400)
	b.w.handles.Drop("t2")
	f := b.writeNew("Films/new.mkv", "a new film")
	if got := b.partRows(); len(got) != 0 {
		t.Errorf("the parts: %v, want none", got)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	b.w.Wait()
}

// The disk the plan would choose first, which the view has no handle on, is left out of it: the part goes to the next
// one, rather than to none.
func TestAPartGoesToTheNextDiskWhenTheFirstHasNoHandle(t *testing.T) {
	b := threeDiskBench(t, "", "replicas = 1\n", 400, 300)
	b.w.handles.Drop("t2")
	f := b.writeNew("Films/new.mkv", "a new film")
	if got := b.partRows(); len(got) != 1 || got[0] != "t3:planned:planned" {
		t.Errorf("the parts: %v, want one on t3", got)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	b.w.Wait()
}

// Of a file's two parts, one that fills its disk past min_free is dropped, and the other goes on: it takes every write
// after, and is handed to the passes whole, whichever of the two came first (specs.md §12.3).
func TestAPartDroppedLeavesTheOtherPartWhole(t *testing.T) {
	for _, small := range []string{"t2", "t3"} {
		t.Run(small+" fills up", func(t *testing.T) {
			free2, free3 := int64(400), int64(400)
			if small == "t2" {
				free2 = 60
			} else {
				free3 = 60
			}
			b := threeDiskBench(t, "", "replicas = 2\n", free2, free3)
			text := strings.Repeat("a long film, ", 4)
			f := b.writeNew("Films/new.mkv", text)
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			b.w.Wait()
			got := b.partRows()
			slices.Sort(got)
			other := map[string]string{"t2": "t3", "t3": "t2"}[small]
			want := []string{other + ":done:planned", small + ":undone:undone"}
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("the parts: %v, want %v", got, want)
			}
			for _, data := range b.parts(other) {
				if data != text {
					t.Errorf("the part on %s holds %q", other, data)
				}
			}
		})
	}
}

// The first of a file's two parts, the disks taken in their order, fills its disk past min_free and is dropped: the
// second still takes that write and every one after, is handed over whole, and the first is dropped at the close
// without keeping the second from its hand-over (specs.md §12.3).
func TestThePartDroppedFirstLeavesTheNextWhole(t *testing.T) {
	b := threeDiskBench(t, "new_files = \"ordered\"\nfill_to = \"99%\"\n", "replicas = 2\n", 60, 400)
	text := strings.Repeat("a long film, ", 4)
	f := b.writeNew("Films/new.mkv", text)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	b.w.Wait()
	got := b.partRows()
	slices.Sort(got)
	if want := []string{"t2:undone:undone", "t3:done:planned"}; !slices.Equal(got, want) {
		t.Errorf("the parts: %v, want %v", got, want)
	}
	if parts := b.parts("t3"); len(parts) != 1 {
		t.Errorf("tmp/ of t3 holds %q, want the part", parts)
	} else {
		for _, data := range parts {
			if data != text {
				t.Errorf("the part on t3 holds %q", data)
			}
		}
	}
}

// A disk found lost that holds nothing of a file being written in parallel leaves its parts as they are; and a part
// handed to the passes says nothing in the log of a journal that cannot be written.
func TestADiskLostThatHoldsNothingOfAFileLeavesItsParts(t *testing.T) {
	b := threeDiskBench(t, "", "replicas = 1\n", 400, 0)
	var logged lockedBuffer
	b.w.log = slog.New(slog.NewTextHandler(&logged, nil))
	f := b.writeNew("Films/new.mkv", "a new film")
	if got := b.partRows(); len(got) != 1 || got[0] != "t2:planned:planned" {
		t.Fatalf("the parts while it is written: %v", got)
	}
	b.w.LetGo("t3")
	b.w.Wait()
	if got := b.partRows(); len(got) != 1 || got[0] != "t2:planned:planned" {
		t.Errorf("the parts once t3 is let go of: %v", got)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	b.w.Wait()
	if got := b.partRows(); len(got) != 1 || got[0] != "t2:done:planned" {
		t.Errorf("the parts once it is closed: %v", got)
	}
	if text := logged.String(); strings.Contains(text, "the journal cannot be written") {
		t.Errorf("the log says the journal cannot be written:\n%s", text)
	}
}

// A part whose sync fails is dropped, never handed to the passes: what it holds may not be on its disk; and its drop
// says nothing in the log of a journal that cannot be written.
func TestAPartWhoseSyncFailsIsDropped(t *testing.T) {
	b := parallelBench(t, "", 400)
	var logged lockedBuffer
	b.w.log = slog.New(slog.NewTextHandler(&logged, nil))
	f := b.writeNew("Films/new.mkv", "a new film")
	b.machine.setFail(b.mount["t2"], func(call, _ string) error {
		if call == "filesync" {
			return syscall.EIO
		}
		return nil
	})
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	b.w.Wait()
	b.machine.setFail(b.mount["t2"], nil)
	if got := b.partRows(); len(got) != 1 || got[0] != "t2:undone:undone" {
		t.Errorf("the parts: %v, want the one dropped", got)
	}
	if text := logged.String(); strings.Contains(text, "the journal cannot be written") {
		t.Errorf("the log says the journal cannot be written:\n%s", text)
	}
}

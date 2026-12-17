package writer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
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

// Open opens the copy the kernel looked up, and what the view presents now only when that copy left its name: replaced
// at its name between the check and the open, it opens the copy the view presents, on t2; failing with EIO on t1, the
// error is what the caller gets, never a write to another copy than the one it looked up (Open; flaws 9 and 10;
// specs.md §21.2).
func TestOpenFallsBackOnlyWhenTheCopyLookedUpLeftItsName(t *testing.T) {
	for _, tc := range []struct {
		name string
		hook func(b *bench, at string) func(c, n string) error
		disk string
		want error
	}{
		{"replaced at its name", func(b *bench, at string) func(c, n string) error {
			done := false
			return func(c, n string) error {
				if c == "openwrite" && n == "a.mkv" && !done {
					done = true
					// Made beside it, then renamed onto it, so that it has another inode than the copy.
					mustWrite(b.t, at+".new", "another file")
					if err := os.Rename(at+".new", at); err != nil {
						b.t.Error(err)
					}
				}
				return nil
			}
		}, "t2", nil},
		{"EIO", func(*bench, string) func(c, n string) error {
			return func(c, n string) error {
				if c == "openwrite" && n == "a.mkv" {
					return syscall.EIO
				}
				return nil
			}
		}, "", syscall.EIO},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			stale := *b.lookup("Films/a.mkv")
			stale.Disk = "t1"
			b.machine.setFail(b.mount["t1"], tc.hook(b, filepath.Join(b.mount["t1"], "media", "Films", "a.mkv")))
			f, err := b.w.Open(t.Context(), "Films/a.mkv", &stale, root)
			b.machine.setFail(b.mount["t1"], nil)
			switch {
			case tc.want != nil:
				if !errors.Is(err, tc.want) || f != nil {
					t.Errorf("opened %v, %v, want %v", f != nil, err, tc.want)
				}
				// The open's own error alone: its row undone, nothing else to say (Open).
				if err != nil && strings.Contains(err.Error(), "\n") {
					t.Errorf("the open's error: %q, want its own alone", err)
				}
			case err != nil:
				t.Fatalf("the open: %v", err)
			default:
				if f.Disk != tc.disk {
					t.Errorf("opened on %s, want %s", f.Disk, tc.disk)
				}
				must(t, f.Close())
			}
			if tc.want == nil && b.on("t1", "Films/a.mkv") != "another file" {
				t.Errorf("t1's Films/a.mkv: %q", b.on("t1", "Films/a.mkv"))
			}
		})
	}
}

// An open to write that may wait no longer for a move of Atoll's own of its copy tries once more no more: with no wait
// at all, it tries once, and fails with ErrBusy (Open; specs.md §21.2; flaw 10).
func TestAnOpenThatMayWaitNoLongerTriesNoMore(t *testing.T) {
	saved, savedTry := moveWait, moveTry
	t.Cleanup(func() { moveWait, moveTry = saved, savedTry })
	moveWait, moveTry = 0, time.Millisecond
	b := newBench(t, "ext4")
	b.planMove()
	disk := b.lookup("Films/a.mkv").Disk
	var mu sync.Mutex
	looks := 0
	b.machine.setFail(b.mount[disk], func(c, n string) error {
		if c == "stat" && n == "a.mkv" {
			mu.Lock()
			looks++
			mu.Unlock()
		}
		return nil
	})
	f, err := b.openToWrite()
	b.machine.setFail(b.mount[disk], nil)
	if f != nil {
		_ = f.Close()
	}
	if !errors.Is(err, ErrBusy) {
		t.Errorf("%v, want ErrBusy", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if looks != 1 {
		t.Errorf("the copy looked at %d times, want once: one try", looks)
	}
}

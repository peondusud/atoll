package writer

import (
	"errors"
	"os"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/fsx"
)

// heldOpen counts the rows of view_ops held open by a handle.
func (b *bench) heldOpen() int {
	b.t.Helper()
	var n int
	if err := b.w.db.QueryRowContext(b.t.Context(), "SELECT count(*) FROM view_ops WHERE state = 'open'").Scan(&n); err != nil {
		b.t.Fatal(err)
	}
	return n
}

// tracked counts the files the writer gave that their program has not closed, and the handles it counts open.
func (b *bench) tracked() (files, handles int) {
	b.w.heldMu.Lock()
	defer b.w.heldMu.Unlock()
	return len(b.w.files), len(b.w.opened)
}

// isLetGo checks that a call on a file let go of failed with EIO, as ErrLetGo.
func isLetGo(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, ErrLetGo) || !errors.Is(err, syscall.EIO) {
		t.Errorf("%s on a file let go of: %v", what, err)
	}
}

// A file open to write through the view on a disk its check finds lost is let go of: what reaches it fails with EIO,
// its descriptor is closed, so that nothing the view holds keeps that disk's mount alive (ntfs-3g mounted again while
// its old mount is held mounts the dead superblock), and its row of view_ops stays held until its program closes it,
// whose close answers EIO. A disk lost that it is not on changes nothing (specs.md §21.2, §22; the maintainer,
// 2026-12-05).
func TestAFileOpenToWriteOnADiskFoundLostIsLetGo(t *testing.T) {
	b := newBench(t, "ext4")
	f, err := b.w.Open(t.Context(), "Films/a.mkv", b.lookup("Films/a.mkv"), root)
	if err != nil {
		t.Fatal(err)
	}
	other := "t1"
	if f.OnDisk() == "t1" {
		other = "t2"
	}
	b.w.LetGo(other)
	b.w.Wait()
	if _, err := f.WriteAt([]byte("x"), 0); err != nil {
		t.Fatalf("a write once a disk it is not on was lost: %v", err)
	}
	if n := b.heldOpen(); n != 1 {
		t.Fatalf("%d rows held open while the file is", n)
	}
	if err := f.Flushed(); err != nil {
		t.Fatalf("the close of a descriptor of the file, its disk there: %v", err)
	}
	b.w.LetGo(f.OnDisk())
	b.w.Wait()
	_, err = f.WriteAt([]byte("y"), 0)
	isLetGo(t, "WriteAt", err)
	_, err = f.Write([]byte("y"))
	isLetGo(t, "Write", err)
	_, err = f.ReadAt(make([]byte, 1), 0)
	isLetGo(t, "ReadAt", err)
	_, err = f.Info()
	isLetGo(t, "Info", err)
	isLetGo(t, "Truncate", f.Truncate(0))
	isLetGo(t, "Sync", f.Sync())
	isLetGo(t, "SetTimes", f.SetTimes(fsx.Time{Sec: 1}, fsx.Time{Sec: 1}))
	isLetGo(t, "SetMode", f.SetMode(0o600))
	isLetGo(t, "DropCache", f.DropCache())
	_, err = f.Xattrs("user")
	isLetGo(t, "Xattrs", err)
	isLetGo(t, "SetXattr", f.SetXattr("user.a", []byte("b"), 0))
	isLetGo(t, "RemoveXattr", f.RemoveXattr("user.a"))
	isLetGo(t, "Flushed", f.Flushed())
	if err := f.WritableFile.Close(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("the file's descriptor is not closed: %v", err)
	}
	// Let go of again, it is not closed again.
	b.w.LetGo(f.OnDisk())
	b.w.Wait()
	if n := b.heldOpen(); n != 1 {
		t.Errorf("%d rows held open while its program holds the file let go of", n)
	}
	isLetGo(t, "Close", f.Close())
	if n := b.heldOpen(); n != 0 {
		t.Errorf("%d rows held open once the file is closed", n)
	}
	if files, handles := b.tracked(); files != 0 || handles != 0 {
		t.Errorf("the writer still counts %d files and %d handles", files, handles)
	}
	if b.on(f.OnDisk(), "Films/a.mkv") != "xrom "+f.OnDisk() {
		t.Errorf("%s holds %q", f.OnDisk(), b.on(f.OnDisk(), "Films/a.mkv"))
	}
}

// A file made through the view on a disk its check finds lost is let go of too, its part on the other disk dropped;
// one made on another disk, written in parallel to the disk lost, drops its part there and is written on, as any file
// whose parts were dropped: the ordinary job makes its replica (specs.md §12.3, §21.2).
func TestANewFileOnOrToADiskFoundLostIsLetGo(t *testing.T) {
	t.Run("on it", func(t *testing.T) {
		b := parallelBench(t, "", 400)
		f := b.writeNew("Films/new.mkv", "a new film")
		if f.OnDisk() != "t1" {
			t.Fatalf("made on %s", f.OnDisk())
		}
		b.w.LetGo("t1")
		b.w.Wait()
		_, err := f.WriteAt([]byte(", written on"), 10)
		isLetGo(t, "WriteAt", err)
		if got := b.partRows(); len(got) != 1 || got[0] != "t2:undone:undone" {
			t.Errorf("the parts once the original's disk was lost: %v", got)
		}
		if got := b.parts("t2"); len(got) != 0 {
			t.Errorf("tmp/ of t2: %v", got)
		}
		isLetGo(t, "Close", f.Close())
		b.w.Wait()
		if files, handles := b.tracked(); files != 0 || handles != 0 {
			t.Errorf("the writer still counts %d files and %d handles", files, handles)
		}
	})
	t.Run("to it", func(t *testing.T) {
		b := parallelBench(t, "", 400)
		f := b.writeNew("Films/new.mkv", "a new film")
		b.w.LetGo("t2")
		b.w.Wait()
		if got := b.partRows(); len(got) != 1 || got[0] != "t2:undone:undone" {
			t.Errorf("the parts once their disk was lost: %v", got)
		}
		if _, err := f.WriteAt([]byte(", written on"), 10); err != nil {
			t.Fatalf("a write once the disk of its part was lost: %v", err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		b.w.Wait()
		if got := b.on("t1", "Films/new.mkv"); got != "a new film, written on" {
			t.Errorf("t1 holds %q", got)
		}
		if got := b.partRows(); len(got) != 1 || got[0] != "t2:undone:undone" {
			t.Errorf("the parts once the file is closed: %v", got)
		}
	})
}

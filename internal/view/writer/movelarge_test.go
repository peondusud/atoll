package writer

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/integrity"
)

// A new file of one chunk exactly, or of more than one, moves whole when its disk runs out of space: each chunk is
// copied, hashed and read back against its hash, the last one short when the size is no multiple of a chunk
// (moving.copy; specs.md §21.2).
func TestANewFileOfSeveralChunksMovesWhole(t *testing.T) {
	for _, size := range []int{integrity.ChunkSize, integrity.ChunkSize + 10} {
		b := moveBench(t, "", 50<<20, 40<<20)
		f, _, err := b.w.Create(t.Context(), "Films/new.mkv", 0o640, root)
		if err != nil {
			t.Fatal(err)
		}
		if f.OnDisk() != "t1" {
			t.Fatalf("a new file lands on %s", f.OnDisk())
		}
		data := make([]byte, size)
		for i := range data {
			data[i] = byte(i % 251)
		}
		if _, err := f.WriteAt(data, 0); err != nil {
			t.Fatal(err)
		}
		b.full("t1", "new.mkv", syscall.ENOSPC)
		if _, err := f.WriteAt([]byte("!"), int64(len(data))); err != nil {
			t.Fatalf("%d bytes: the write that ran out of space: %v", size, err)
		}
		if f.OnDisk() != "t2" {
			t.Fatalf("%d bytes: the file is on %s", size, f.OnDisk())
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(b.mount["t2"], "media", "Films", "new.mkv"))
		if err != nil || !bytes.Equal(got, append(data, '!')) {
			t.Errorf("%d bytes: t2 holds %d bytes, %v, want the %d written", size, len(got), err, len(data)+1)
		}
		if b.on("t1", "Films/new.mkv") != "absent" {
			t.Errorf("%d bytes: t1 still holds the file", size)
		}
		b.w.mu.Lock()
		writing := len(b.w.writing)
		b.w.mu.Unlock()
		if writing != 0 {
			t.Errorf("%d bytes: %d files still counted as written once closed", size, writing)
		}
	}
}

// A write that fails on the new file's disk for another reason than room, EIO, never moves it: the program gets the
// error, and the file stays on its disk (specs.md §21.2).
func TestAWriteThatFailsButForRoomNeverMoves(t *testing.T) {
	b := moveBench(t, "", 500, 400)
	f := b.startNew()
	b.full("t1", "new.mkv", syscall.EIO)
	if _, err := f.WriteAt([]byte(second), int64(len(first))); err == nil {
		t.Errorf("the write that failed with EIO answered nothing")
	}
	if f.OnDisk() != "t1" {
		t.Errorf("the file moved to %s", f.OnDisk())
	}
	_ = f.Close()
	if got := b.moves(); len(got) != 0 {
		t.Errorf("the moves: %v", got)
	}
}

// A file is as a look found it while its inode, size, modification time and change time are all as found: any one
// changed, it is not (sameAs).
func TestAFileIsAsALookFoundItWhileNothingOfItChanged(t *testing.T) {
	found := fsx.Stat{Ino: 7, Size: 100, Mtime: fsx.TimeOf(1_000), Ctime: fsx.TimeOf(2_000)}
	for _, tc := range []struct {
		name   string
		change func(st *fsx.Stat)
		same   bool
	}{
		{"nothing changed", func(*fsx.Stat) {}, true},
		{"its inode", func(st *fsx.Stat) { st.Ino = 8 }, false},
		{"its size", func(st *fsx.Stat) { st.Size = 101 }, false},
		{"its modification time", func(st *fsx.Stat) { st.Mtime = fsx.TimeOf(1_001) }, false},
		{"its change time", func(st *fsx.Stat) { st.Ctime = fsx.TimeOf(2_001) }, false},
	} {
		now := found
		tc.change(&now)
		if got := sameAs(&now, &found); got != tc.same {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.same)
		}
	}
}

// A file whose path on its disk holds another file than the one open, put there directly, no longer moves: its path
// does not present it from there (mayMove, errNotPresented), which a change of the file it holds open would not say.
func TestAFileReplacedOnItsDiskIsNotPresentedForAMove(t *testing.T) {
	b := moveBench(t, "", 500, 400)
	f := b.startNew()
	st, err := f.WritableFile.Info()
	if err != nil {
		t.Fatal(err)
	}
	at := filepath.Join(b.mount["t1"], "media", "Films", "new.mkv")
	if err := os.Remove(at); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at, []byte(first), 0o640); err != nil {
		t.Fatal(err)
	}
	b.w.mu.Lock()
	err = b.w.mayMove(t.Context(), f, &st)
	b.w.mu.Unlock()
	if !errors.Is(err, errNotPresented) {
		t.Errorf("the move may go: %v, want %v", err, errNotPresented)
	}
	_ = f.Close()
	b.w.Wait()
}

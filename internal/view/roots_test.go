package view

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/fsx"
)

// A disk's root is the one its last check gave; the one it replaces is closed, but only once no use of it is under
// way, so that a read never opens a copy through a descriptor closed under it (specs.md §21.2).
func TestDiskRoots(t *testing.T) {
	roots := NewDiskRoots()
	defer roots.Close()
	open := func() fsx.Dir {
		dir, err := fsx.OpenDir(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return dir
	}
	if err := roots.Root("t1", func(fsx.Dir) error { return nil }); !errors.Is(err, ErrUnreadable) {
		t.Errorf("a disk with no root: %v", err)
	}
	first := open()
	roots.Set("t1", first)
	roots.Set("t2", open())
	entered, release, replaced := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		_ = roots.Root("t1", func(root fsx.Dir) error {
			close(entered)
			<-release
			if _, err := root.Info(); err != nil {
				t.Errorf("the root closed while in use: %v", err)
			}
			return nil
		})
	}()
	<-entered
	second := open()
	go func() {
		roots.Set("t1", second)
		close(replaced)
	}()
	select {
	case <-replaced:
		t.Error("the root was replaced while in use")
	case <-time.After(50 * time.Millisecond):
	}
	// A disk whose open hangs, as one in trouble may, holds back none of the others, while its own replacement waits.
	other := make(chan error, 1)
	go func() { other <- roots.Root("t2", func(fsx.Dir) error { return nil }) }()
	select {
	case err := <-other:
		if err != nil {
			t.Errorf("another disk: %v", err)
		}
	case <-time.After(time.Second):
		t.Error("another disk waits for the replacement of t1's root")
	}
	close(release)
	<-replaced
	if _, err := first.Info(); err == nil {
		t.Error("the root replaced is still open")
	}
	var got fsx.Dir
	if err := roots.Root("t1", func(root fsx.Dir) error { got = root; return nil }); err != nil || got != second {
		t.Errorf("the root after its replacement: %v", err)
	}
	roots.Drop("t1")
	if _, err := second.Info(); err == nil {
		t.Error("the root dropped is still open")
	}
	if err := roots.Root("t1", func(fsx.Dir) error { return nil }); !errors.Is(err, ErrUnreadable) {
		t.Errorf("a disk whose root was dropped: %v", err)
	}
}

// blockingFile is a copy whose read waits, once block is set, until block is closed, and which counts its closes.
type blockingFile struct {
	fsx.File
	block, entered chan struct{}
	closes         atomic.Int32
}

func (f *blockingFile) ReadAt(p []byte, off int64) (int, error) {
	if f.block != nil {
		close(f.entered)
		<-f.block
	}
	return f.File.ReadAt(p, off) //nolint:wrapcheck // the test's
}

func (f *blockingFile) Close() error {
	f.closes.Add(1)
	return f.File.Close() //nolint:wrapcheck // the test's
}

// A copy open through a disk's root is let go of once the disk's check finds it lost: what reaches it fails with EIO
// from then on, and its descriptor is closed once no read on it is under way, so that nothing the view holds keeps that
// disk's mount alive, as ntfs-3g mounted again while its old mount is held mounts the dead superblock (specs.md §21.2,
// §22; the maintainer, 2026-12-05). A copy on another disk, and one opened once the disk is back, read on.
func TestACopyOpenOnADiskFoundLostIsLetGo(t *testing.T) {
	roots := NewDiskRoots()
	defer roots.Close()
	rootOf := func(name, data string) fsx.Dir {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		root, err := fsx.OpenDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		return root
	}
	roots.Set("t1", rootOf("a.mkv", "the episode"))
	roots.Set("t2", rootOf("b.mkv", "the next one"))
	var under *blockingFile
	open := func(name string) func(fsx.Dir) (fsx.File, error) {
		return func(root fsx.Dir) (fsx.File, error) {
			f, err := root.OpenFile(name)
			if err != nil {
				return nil, err //nolint:wrapcheck // the test's
			}
			under = &blockingFile{File: f}
			return under, nil
		}
	}
	read := func(f fsx.File) (string, error) {
		buf := make([]byte, 3)
		n, err := f.ReadAt(buf, 4)
		return string(buf[:n]), err
	}
	f, err := roots.Open("t1", open("a.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	kept := under
	if got, err := read(f); err != nil || got != "epi" {
		t.Fatalf("t1's copy reads %q, %v", got, err)
	}
	g, err := roots.Open("t2", open("b.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	other := under
	// A read under way as the disk is lost ends first, on the descriptor it reads.
	kept.block, kept.entered = make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := read(f)
		done <- err
	}()
	<-kept.entered
	roots.Drop("t1")
	if _, err := read(f); !errors.Is(err, syscall.EIO) || !errors.Is(err, ErrLetGo) {
		t.Errorf("a read of a copy let go of answers %v, not EIO", err)
	}
	if _, err := f.NextData(0); !errors.Is(err, ErrLetGo) {
		t.Errorf("a look for the data of a copy let go of answers %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if kept.closes.Load() != 0 {
		t.Error("the copy was closed under a read")
	}
	close(kept.block)
	if err := <-done; err != nil {
		t.Errorf("the read under way: %v", err)
	}
	for wait := time.Now().Add(5 * time.Second); kept.closes.Load() == 0; {
		if time.Now().After(wait) {
			t.Fatal("the copy let go of is still open")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Its reader's close, later, closes nothing again.
	if err := f.Close(); err != nil {
		t.Errorf("the reader's close: %v", err)
	}
	if n := kept.closes.Load(); n != 1 {
		t.Errorf("the copy was closed %d times", n)
	}
	if got, err := read(g); err != nil || got != "nex" {
		t.Errorf("t2's copy reads %q, %v", got, err)
	}
	if _, err := roots.Open("t1", open("a.mkv")); !errors.Is(err, ErrUnreadable) {
		t.Errorf("an open on t1 lost: %v", err)
	}
	roots.Set("t1", rootOf("a.mkv", "the episode back"))
	h, err := roots.Open("t1", open("a.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := read(h); err != nil || got != "epi" {
		t.Errorf("t1's copy, back, reads %q, %v", got, err)
	}
	// Closed by its reader, a copy is no longer one the disk lets go of.
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	roots.Drop("t2")
	time.Sleep(50 * time.Millisecond)
	if n := other.closes.Load(); n != 1 {
		t.Errorf("t2's copy, closed by its reader, was closed %d times", n)
	}
}

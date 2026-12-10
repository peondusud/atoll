package writer

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"syscall"

	"github.com/peondusud/atoll/internal/fsx"
)

// ErrLetGo says that a file open to write through the view was let go of: its disk's check found it lost (LetGo).
var ErrLetGo = fmt.Errorf("its disk was lost, and the view let go of the file: %w", syscall.EIO)

// File is a file the view opened for writing, and for a new file in immediate mode the copies written in parallel
// that follow what is written to it (specs.md §12.3). A new file the view made moves to another disk when a write runs
// out of space, with view.move_on_enospc (specs.md §21.2): whatever reaches its handle holds mu shared, and the move
// holds it alone, so that nothing reaches the handle it leaves once it moved, and nothing is written meanwhile.
type File struct {
	fsx.WritableFile
	Disk, Path string
	par        *parallel

	mu sync.RWMutex
	// w, ctx and who are the writer, the context and the caller of the Create that made it, for a move: nil w for a
	// file that never moves. ctx is the create's, which no interrupt of the kernel's cancels.
	w   *Writer
	ctx context.Context
	who Caller
	// movable says that a write that runs out of space may still move it, under mu; again, that it was opened again to
	// be written, under the writer's mu; moves counts its moves, under mu.
	movable bool
	again   bool
	moves   int
	// held is the row of view_ops this handle holds open, holder its writer, heldCtx the context of the open that holds
	// it, which no interrupt of the kernel's cancels: 0 and nil for none (specs.md §21.2, flaw 10).
	held    int64
	holder  *Writer
	heldCtx context.Context
	// moving holds the rows of view_ops of its moves left planned, which the writer holds until it is closed, under mu:
	// the view's check every 30 s resolves none of them while the program holds the file open (specs.md §21.2, flaw 15).
	moving []int64
	// tracker is the writer that gave it, which LetGo reaches it through until its program closes it; lost says that it
	// was let go of, its descriptor closed, under mu.
	tracker *Writer
	lost    bool
}

// letGo lets go of the file when it is on a disk its check found lost (Writer.LetGo). A file on another disk written
// in parallel to that one drops its parts, whose descriptors are closed with them: the ordinary job makes its replicas.
func (f *File) letGo(disk string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lost {
		return
	}
	if f.Disk != disk {
		if f.par != nil && f.par.writesTo(disk) {
			f.par.abandon("a disk it was written to in parallel was lost")
		}
		return
	}
	f.lost, f.movable = true, false
	if f.par != nil {
		f.par.abandon("its disk was lost")
	}
	if err := f.WritableFile.Close(); err != nil && f.tracker != nil {
		f.tracker.log.Info("a file the view let go of did not close cleanly", "disk", f.Disk, "path", f.Path, "error", err)
	}
	if f.tracker != nil {
		f.tracker.log.Warn("the view let go of a file open to write on a disk lost: what reaches it fails with EIO",
			"disk", f.Disk, "path", f.Path)
	}
}

// OnDisk gives the disk the file is on now.
func (f *File) OnDisk() string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.Disk
}

// noRoom says that a disk had no room for a write: no block left, or the quota of its owner reached.
func noRoom(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}

// WriteAt writes to the original, then gives the parts what it took. A write the original's disk has no room for moves
// a new file to another disk, where it is made: what that write answers is what the program gets (specs.md §21.2).
func (f *File) WriteAt(data []byte, off int64) (int, error) {
	f.mu.RLock()
	if f.lost {
		f.mu.RUnlock()
		return 0, ErrLetGo
	}
	moves := f.moves
	n, err := f.WritableFile.WriteAt(data, off)
	if f.par != nil {
		if err != nil {
			f.par.abandon("a write to the original failed")
		} else {
			f.par.mirror(data[:n], off)
		}
	}
	tryMove := err != nil && noRoom(err) && f.w != nil && f.movable
	f.mu.RUnlock()
	if !tryMove {
		return n, err //nolint:wrapcheck // fsx says what failed
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lost {
		return n, err //nolint:wrapcheck // fsx says what failed
	}
	if f.moves == moves {
		if !f.movable {
			return n, err //nolint:wrapcheck // fsx says what failed
		}
		if moveErr := f.w.move(f, len(data)); moveErr != nil {
			f.w.log.Info("a file whose write ran out of space stays on its disk", "disk", f.Disk, "path", f.Path, "reason", moveErr)
			return n, err //nolint:wrapcheck // fsx says what failed
		}
	}
	// Moved, by this write or by one at the same time: the write is made where the file is now.
	return f.WritableFile.WriteAt(data, off) //nolint:wrapcheck // fsx says what failed
}

// Write is no write the parts can follow, as it names no place, and no write a move can make again on another disk,
// whose handle would not be at the same place: the file never moves from then on.
func (f *File) Write(data []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lost {
		return 0, ErrLetGo
	}
	f.movable = false
	if f.par != nil {
		f.par.abandon("written without a place")
	}
	return f.WritableFile.Write(data) //nolint:wrapcheck // fsx says what failed
}

// Truncate drops the parts: a file truncated while it is written is no new file written once.
func (f *File) Truncate(size int64) error {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.lost {
		return ErrLetGo
	}
	if f.par != nil {
		f.par.abandon("truncated")
	}
	return f.WritableFile.Truncate(size) //nolint:wrapcheck // fsx says what failed
}

// Flushed says what the close of one of a program's descriptors of the file answers, the file itself staying open
// until the last of them is closed: EIO for a file let go of, as what was written to it may not be on its disk, and
// nothing otherwise (specs.md §21.2). A call under way on the file ends first.
func (f *File) Flushed() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lost {
		return ErrLetGo
	}
	return nil
}

// Close closes the original, then ends the parts: the program closed the file. A move under way ends first. One let go
// of is closed already, its parts gone: its close answers EIO, as what was written to it may not be on its disk.
func (f *File) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tracker != nil {
		f.tracker.untrack(f)
	}
	size := int64(-1)
	if f.par != nil && !f.lost {
		if st, err := f.WritableFile.Info(); err == nil {
			size = st.Size
		}
	}
	var err error
	if f.lost {
		err = ErrLetGo
	} else {
		err = f.WritableFile.Close()
	}
	if f.par != nil && !f.lost {
		if err != nil {
			f.par.abandon("the original did not close cleanly")
		} else {
			f.par.release(size)
		}
	}
	f.movable = false
	if f.w != nil {
		f.w.closed(f)
		// Closed, a move it left planned is the view's check's to resolve.
		for _, id := range f.moving {
			f.w.release(id)
		}
		f.moving = nil
	}
	if f.holder != nil {
		f.holder.closeHandle(f.heldCtx, f.held)
		f.holder = nil
	}
	return err //nolint:wrapcheck // fsx says what failed
}

// closed forgets a file Create made, once closed.
func (w *Writer) closed(f *File) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.writing[f.Path] == f {
		delete(w.writing, f.Path)
	}
}

// What else reaches the handle, held shared.

func (f *File) ReadAt(data []byte, off int64) (int, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.lost {
		return 0, ErrLetGo
	}
	return f.WritableFile.ReadAt(data, off) //nolint:wrapcheck // fsx says what failed
}

func (f *File) Info() (fsx.Stat, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.lost {
		return fsx.Stat{}, ErrLetGo
	}
	return f.WritableFile.Info() //nolint:wrapcheck // fsx says what failed
}

func (f *File) Sync() error {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.lost {
		return ErrLetGo
	}
	return f.WritableFile.Sync() //nolint:wrapcheck // fsx says what failed
}

func (f *File) SetTimes(atime, mtime fsx.Time) error {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.lost {
		return ErrLetGo
	}
	return f.WritableFile.SetTimes(atime, mtime) //nolint:wrapcheck // fsx says what failed
}

func (f *File) SetMode(mode uint32) error {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.lost {
		return ErrLetGo
	}
	return f.WritableFile.SetMode(mode) //nolint:wrapcheck // fsx says what failed
}

func (f *File) SetOwner(uid, gid uint32) error {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.lost {
		return ErrLetGo
	}
	return f.WritableFile.SetOwner(uid, gid) //nolint:wrapcheck // fsx says what failed
}

func (f *File) DropCache() error {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.lost {
		return ErrLetGo
	}
	return f.WritableFile.DropCache() //nolint:wrapcheck // fsx says what failed
}

func (f *File) Xattrs(namespace string) (map[string][]byte, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.lost {
		return nil, ErrLetGo
	}
	return f.WritableFile.Xattrs(namespace) //nolint:wrapcheck // fsx says what failed
}

func (f *File) SetXattr(attr string, value []byte, flags int) error {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.lost {
		return ErrLetGo
	}
	return f.WritableFile.SetXattr(attr, value, flags) //nolint:wrapcheck // fsx says what failed
}

func (f *File) RemoveXattr(attr string) error {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.lost {
		return ErrLetGo
	}
	return f.WritableFile.RemoveXattr(attr) //nolint:wrapcheck // fsx says what failed
}

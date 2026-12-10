package fsx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// KeptLock is the lock of LockFile for a process that has the file open for other uses while it takes the lock and
// lets go of it, as the daemon has the catalog: its API reads it while a pass ends (specs.md §25). It is the same
// lock, an exclusive flock of the same file, which a command takes with LockFile, on a descriptor that stays open for
// as long as the process lives: let go of by LOCK_UN, tried again on the same descriptor. Closing a descriptor of a
// file drops every POSIX lock its process holds there, SQLite's own among them, and LockFile closes one at each try
// that fails and each time it lets go.
//
// A descriptor names a file, not a path: where the path names another file by the time the lock is had, as once a
// rebuild set the catalog aside, the lock is taken again on the file the path names, on a descriptor of its own. The
// one before is kept open, never closed, for the same reason: one descriptor more for each file the path took, and
// the room of a file set aside and then removed is given back when the process ends.
type KeptLock struct {
	path string
	// turn is the process's own: a descriptor's flock excludes other descriptors, not two holders of this one.
	turn chan struct{}
	file *os.File
	// left is the descriptors of the files the path named before.
	left []*os.File
	// locked, when set, is called once a lock is had and before the path is looked at again: a test's.
	locked func()
}

// NewKeptLock is the lock of the file at a path. Nothing is opened until it is first asked for.
func NewKeptLock(path string) *KeptLock {
	return &KeptLock{path: path, turn: make(chan struct{}, 1)}
}

// keptTries bounds the files a try follows the path to, one replaced by the next while it looks.
const keptTries = 8

// Wait takes the lock as WaitLockFile does, waiting while another process, or another holder in this one, has it:
// waiting is called once, then the lock is tried again until it is free or ctx is done. A file that is not there, or
// that cannot be opened, is an error at once, as it is for LockFile.
func (k *KeptLock) Wait(ctx context.Context, waiting func()) (release func(), err error) {
	said := false
	say := func() {
		if !said && waiting != nil {
			waiting()
		}
		said = true
	}
	select {
	case k.turn <- struct{}{}:
	default:
		say()
		select {
		case k.turn <- struct{}{}:
		case <-ctx.Done():
			return nil, fmt.Errorf("lock %q: %w", k.path, ctx.Err())
		}
	}
	err = k.try()
	if errors.Is(err, ErrBusy) {
		say()
		tick := time.NewTicker(lockRetry)
		defer tick.Stop()
		for errors.Is(err, ErrBusy) {
			select {
			case <-ctx.Done():
				<-k.turn
				return nil, fmt.Errorf("lock %q: %w", k.path, ctx.Err())
			case <-tick.C:
			}
			err = k.try()
		}
	}
	if err != nil {
		<-k.turn
		return nil, err
	}
	held := k.file
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = unix.Flock(int(held.Fd()), unix.LOCK_UN)
			<-k.turn
		})
	}, nil
}

// try takes the lock without waiting, on the file the path names now: ErrBusy when another process holds it. A path
// that cannot be looked at, or names nothing, is an error, and the descriptor held stays the one to try on: it is set
// aside only for another file found at the path, so that the descriptors kept grow by the files the path took alone.
func (k *KeptLock) try() error {
	for range keptTries {
		if k.file == nil {
			file, err := os.Open(k.path)
			if err != nil {
				return fmt.Errorf("lock %q: %w", k.path, err)
			}
			k.file = file
		}
		// Never the lock of a file the path no longer names: a rebuild holds that one to its end.
		same, err := k.names()
		if err != nil {
			return err
		}
		if !same {
			k.leave()
			continue
		}
		if err := unix.Flock(int(k.file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			if errors.Is(err, unix.EWOULDBLOCK) {
				return fmt.Errorf("lock %q: %w", k.path, ErrBusy)
			}
			return fmt.Errorf("lock %q: %w", k.path, err)
		}
		if k.locked != nil {
			k.locked()
		}
		// The path may have taken another file between the look and the lock.
		same, err = k.names()
		if same {
			return nil
		}
		_ = unix.Flock(int(k.file.Fd()), unix.LOCK_UN)
		if err != nil {
			return err
		}
		k.leave()
	}
	return fmt.Errorf("lock %q: %w", k.path, ErrBusy)
}

// names says whether the path names the file of the descriptor held: not, with the error, where either cannot be
// looked at.
func (k *KeptLock) names() (bool, error) {
	at, err := os.Stat(k.path)
	if err != nil {
		return false, fmt.Errorf("lock %q: %w", k.path, err)
	}
	held, err := k.file.Stat()
	if err != nil {
		return false, fmt.Errorf("lock %q: %w", k.path, err)
	}
	return os.SameFile(at, held), nil
}

// leave sets the descriptor aside, open, for a file the path no longer names.
func (k *KeptLock) leave() {
	k.left = append(k.left, k.file)
	k.file = nil
}

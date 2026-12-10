package fsx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func keptFile(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "catalog.db")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// busy says whether another descriptor finds the file's lock held.
func busy(t *testing.T, file string) bool {
	t.Helper()
	release, err := LockFile(file)
	if err == nil {
		release()
		return false
	}
	if !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	return true
}

// The kept lock is the lock of LockFile, which a command takes: held, a command finds it busy; let go of, free; and
// taken again on the same descriptor, never closed nor opened anew. Letting go twice lets go once.
func TestKeptLockIsTheLockOfLockFileOnOneDescriptor(t *testing.T) {
	file := keptFile(t)
	k := NewKeptLock(file)
	if k.file != nil {
		t.Error("a lock not asked for opened its file")
	}
	release, err := k.Wait(t.Context(), func() { t.Error("a free lock was waited for") })
	if err != nil {
		t.Fatal(err)
	}
	first := k.file
	if !busy(t, file) {
		t.Error("held, the lock is free for a command")
	}
	release()
	if busy(t, file) {
		t.Error("let go of, the lock is busy")
	}
	if _, err := first.Stat(); err != nil {
		t.Errorf("letting go closed the descriptor: %v", err)
	}
	again, err := k.Wait(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if k.file != first || len(k.left) != 0 {
		t.Errorf("taken again on another descriptor: %v, %d left", k.file != first, len(k.left))
	}
	// The first holder's way to let go, used again, lets go of nothing of the second's.
	release()
	if !busy(t, file) {
		t.Error("letting go twice let go of the next holder's lock")
	}
	again()
	if busy(t, file) {
		t.Error("let go of, the lock is busy")
	}
	// Exclusive: a shared lock of the file, another descriptor's, is waited for.
	shared, err := LockShared(file)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*lockRetry)
	defer cancel()
	if _, err := k.Wait(ctx, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("while another holds a shared lock of the file: %v", err)
	}
	shared()
}

// While a command holds the lock, the kept lock waits, says so once, and has it once it is free; asked to stop, it
// stops, and is there to take again.
func TestKeptLockWaitsForACommand(t *testing.T) {
	file := keptFile(t)
	k := NewKeptLock(file)
	command, err := LockFile(file)
	if err != nil {
		t.Fatal(err)
	}
	said := 0
	got := make(chan error, 1)
	var release func()
	// The descriptor the first try opened, read where the wait says it waits: in the wait's own goroutine, as only the
	// daemon's loop ever touches a kept lock, and read here once the wait has ended.
	var first *os.File
	go func() {
		var err error
		release, err = k.Wait(t.Context(), func() { said++; first = k.file })
		got <- err
	}()
	time.Sleep(3 * lockRetry)
	select {
	case err := <-got:
		t.Fatalf("the lock was had while a command held it: %v", err)
	default:
	}
	command()
	if err := <-got; err != nil || said != 1 {
		t.Fatalf("once free: %v, said %d times", err, said)
	}
	if first == nil || k.file != first || !busy(t, file) {
		t.Error("the lock had is not the one tried for, on its descriptor")
	}
	release()

	command, err = LockFile(file)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		_, err := k.Wait(ctx, nil)
		got <- err
	}()
	time.Sleep(lockRetry)
	cancel()
	if err := <-got; !errors.Is(err, context.Canceled) {
		t.Errorf("asked to stop: %v", err)
	}
	command()
	release, err = k.Wait(t.Context(), func() { t.Error("a free lock was waited for, once a wait for it was stopped") })
	if err != nil {
		t.Fatal(err)
	}
	release()
}

// One holder at a time in the process too: a descriptor's lock excludes other descriptors, not a second holder of this
// one. The second waits, says so once, and stops when asked, the first's lock still held.
func TestKeptLockHasOneHolderInItsProcess(t *testing.T) {
	file := keptFile(t)
	k := NewKeptLock(file)
	first, err := k.Wait(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	got := make(chan error, 1)
	go func() {
		_, err := k.Wait(ctx, nil)
		got <- err
	}()
	time.Sleep(lockRetry)
	cancel()
	if err := <-got; !errors.Is(err, context.Canceled) {
		t.Errorf("a second holder, asked to stop: %v", err)
	}
	if !busy(t, file) {
		t.Error("a second holder that gave up let go of the first's lock")
	}
	said := 0
	var second func()
	go func() {
		var err error
		second, err = k.Wait(t.Context(), func() { said++ })
		got <- err
	}()
	time.Sleep(lockRetry)
	select {
	case err := <-got:
		t.Fatalf("a second holder had the lock while the first held it: %v", err)
	default:
	}
	first()
	if err := <-got; err != nil || said != 1 {
		t.Fatalf("the second holder, once the first let go: %v, said %d times", err, said)
	}
	if !busy(t, file) {
		t.Error("the second holder holds nothing")
	}
	second()
}

// A file that is not there is an error at once, not a lock to wait for, and so is one that goes while another holds
// its lock; the lock is there to take once the file is.
func TestKeptLockOfAFileThatIsNotThere(t *testing.T) {
	file := filepath.Join(t.TempDir(), "catalog.db")
	k := NewKeptLock(file)
	if _, err := k.Wait(t.Context(), func() { t.Error("waited for a file that is not there") }); err == nil || errors.Is(err, ErrBusy) || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no file: %v", err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	release, err := k.Wait(t.Context(), nil)
	if err != nil {
		t.Fatalf("once the file is there: %v", err)
	}
	release()

	command, err := LockFile(file)
	if err != nil {
		t.Fatal(err)
	}
	defer command()
	got := make(chan error, 1)
	go func() {
		_, err := k.Wait(t.Context(), nil)
		got <- err
	}()
	time.Sleep(lockRetry)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-got:
		if err == nil || errors.Is(err, ErrBusy) || !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the file gone: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting for a file that is gone")
	}
	// The descriptor stays the one to try on, set aside only once another file is at the path.
	gone := k.file
	if len(k.left) != 0 || gone == nil {
		t.Errorf("the descriptor of the file that went: %d left, one held: %v", len(k.left), gone != nil)
	}
	if _, err := k.Wait(t.Context(), nil); !errors.Is(err, os.ErrNotExist) || len(k.left) != 0 || k.file != gone {
		t.Errorf("the file still gone: %v, %d left", err, len(k.left))
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	release, err = k.Wait(t.Context(), func() { t.Error("waited for the lock of the file that went, which a command holds") })
	if err != nil {
		t.Fatalf("once another file is there: %v", err)
	}
	if len(k.left) != 1 || k.left[0] != gone || !busy(t, file) {
		t.Errorf("the lock of the file now there: %d descriptors left", len(k.left))
	}
	if _, err := gone.Stat(); err != nil {
		t.Errorf("the descriptor of the file that went was closed: %v", err)
	}
	release()
}

// replace sets the file aside and puts another at its path, as a rebuild does of the catalog.
func replace(t *testing.T, file, aside string) {
	t.Helper()
	if err := os.Rename(file, aside); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// The lock is of the file the path names: once another file took the path, as a rebuild's catalog, the lock is taken
// on that one, whoever holds the one before, whose descriptor stays open.
func TestKeptLockFollowsThePathToAnotherFile(t *testing.T) {
	file := keptFile(t)
	aside := file + ".old"
	k := NewKeptLock(file)
	release, err := k.Wait(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	release()
	old := k.file
	// The rebuild holds the old catalog's lock to its end, past the swap.
	rebuild, err := LockFile(file)
	if err != nil {
		t.Fatal(err)
	}
	defer rebuild()
	replace(t, file, aside)
	release, err = k.Wait(t.Context(), func() { t.Error("waited for the lock of the file set aside") })
	if err != nil {
		t.Fatal(err)
	}
	if !busy(t, file) {
		t.Error("the lock held is not the one of the file at the path")
	}
	if k.file == old || len(k.left) != 1 || k.left[0] != old {
		t.Errorf("the descriptor of the file set aside: held still %v, %d left", k.file == old, len(k.left))
	}
	if _, err := old.Stat(); err != nil {
		t.Errorf("the descriptor of the file set aside was closed: %v", err)
	}
	release()
	if busy(t, file) {
		t.Error("let go of, the lock of the file at the path is busy")
	}
}

// The path takes another file between the look and the lock: the lock had is the old file's, let go of at once, and
// the new file's is taken. A path that keeps taking another is tried a few times, then waited for as a lock held.
func TestKeptLockLooksAgainOnceItHasTheLock(t *testing.T) {
	file := keptFile(t)
	k := NewKeptLock(file)
	swaps := 1
	k.locked = func() {
		if swaps > 0 {
			swaps--
			replace(t, file, file+".old")
		}
	}
	release, err := k.Wait(t.Context(), func() { t.Error("waited for the lock of the file set aside") })
	if err != nil {
		t.Fatal(err)
	}
	if !busy(t, file) || len(k.left) != 1 {
		t.Errorf("the lock held is the one of the file set aside: %d left", len(k.left))
	}
	if busy(t, file+".old") {
		t.Error("the lock of the file set aside is still held")
	}
	release()

	swaps = keptTries + 1
	said := 0
	release, err = k.Wait(t.Context(), func() { said++ })
	if err != nil {
		t.Fatal(err)
	}
	if said != 1 || swaps != 0 || len(k.left) != keptTries+2 || !busy(t, file) {
		t.Errorf("a path that took %d files: said %d times, %d swaps left, %d descriptors left", keptTries+1, said, swaps, len(k.left))
	}
	release()

	// The file leaves the path between the look and the lock, and nothing takes its place: an error, the lock had let
	// go of, and the descriptor kept as the one to try on.
	held, left := k.file, len(k.left)
	k.locked = func() {
		if err := os.Rename(file, file+".gone"); err != nil {
			t.Error(err)
		}
	}
	if _, err := k.Wait(t.Context(), nil); !errors.Is(err, os.ErrNotExist) || k.file != held || len(k.left) != left {
		t.Errorf("the file gone once the lock was had: %v, %d descriptors left, want %d", err, len(k.left), left)
	}
	if busy(t, file+".gone") {
		t.Error("the lock of the file that went is still held")
	}
}

// A holder that waits says so once: for its turn in the process, then for another process's lock.
func TestKeptLockSaysOnceThatItWaits(t *testing.T) {
	file := keptFile(t)
	k := NewKeptLock(file)
	first, err := k.Wait(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	said := 0
	got := make(chan error, 1)
	var second func()
	go func() {
		var err error
		second, err = k.Wait(t.Context(), func() { said++ })
		got <- err
	}()
	time.Sleep(lockRetry)
	// Another file takes the path, a command holding its lock: the second holder, its turn come, waits for that one.
	replace(t, file, file+".old")
	command, err := LockFile(file)
	if err != nil {
		t.Fatal(err)
	}
	first()
	time.Sleep(3 * lockRetry)
	select {
	case err := <-got:
		t.Fatalf("the second holder had the lock a command holds: %v", err)
	default:
	}
	command()
	if err := <-got; err != nil || said != 1 {
		t.Fatalf("the second holder: %v, said %d times", err, said)
	}
	if !busy(t, file) {
		t.Error("the second holder holds nothing")
	}
	second()
}

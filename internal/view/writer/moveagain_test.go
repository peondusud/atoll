package writer

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// A move that failed, its part removed and the move undone, leaves the file free to move: the program's next write that
// runs out of space moves it, once the other disk has room again (dropMove; specs.md §21.2).
func TestAFileMovesAfterAMoveThatFailed(t *testing.T) {
	b := moveBench(t, "", 500, 400)
	f := b.startNew()
	b.machine.setFail(b.mount["t2"], func(call, name string) error {
		if call == "write" && strings.HasSuffix(name, ".part") {
			return syscall.ENOSPC
		}
		return nil
	})
	b.full("t1", "new.mkv", syscall.ENOSPC)
	if _, err := f.WriteAt([]byte(second), int64(len(first))); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("the first write answers %v", err)
	}
	b.machine.setFail(b.mount["t2"], nil)
	if _, err := f.WriteAt([]byte(second), int64(len(first))); err != nil {
		t.Fatalf("the second write answers %v", err)
	}
	if f.OnDisk() != "t2" {
		t.Errorf("the file is on %s after the second write", f.OnDisk())
	}
	b.machine.setFail(b.mount["t1"], nil)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	b.w.Wait()
	if b.on("t2", "Films/new.mkv") != first+second {
		t.Errorf("t2 holds %q", b.on("t2", "Films/new.mkv"))
	}
	if got := b.moves(); !slices.Equal(got, []string{"t1>t2:undone:create:undone", "t1>t2:done:unlink:done"}) {
		t.Errorf("the moves: %v", got)
	}
}

// A file moved for room keeps its setgid bit where its owner could be given to the copy, as root gives it (restore):
// only an owner refused takes the bits setuid and setgid off.
func TestAMovedFileKeepsItsSetgidBit(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("giving the copy its owner needs root")
	}
	b := moveBench(t, "", 500, 400)
	f, _, err := b.w.Create(t.Context(), "Films/new.mkv", 0o2750, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte(first), 0); err != nil {
		t.Fatal(err)
	}
	if err := f.SetMode(0o2750); err != nil {
		t.Fatal(err)
	}
	b.full("t1", "new.mkv", syscall.ENOSPC)
	if _, err := f.WriteAt([]byte(second), int64(len(first))); err != nil {
		t.Fatalf("the write answers %v", err)
	}
	if f.OnDisk() != "t2" {
		t.Fatalf("the file is on %s", f.OnDisk())
	}
	b.machine.setFail(b.mount["t1"], nil)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	b.w.Wait()
	info, err := os.Stat(filepath.Join(b.mount["t2"], "media", "Films", "new.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSetgid == 0 || info.Mode().Perm() != 0o750 {
		t.Errorf("the moved file's mode: %v, want setgid and 0750", info.Mode())
	}
}

// A file moved for room leaves nothing in the full disk's trash once its copy left is purged from there: the folders its
// trash made go with it (purgeLeft, CleanTrash); and the log says nothing of a handle that did not close cleanly, the
// full disk's closing as it should (move).
func TestAMoveLeavesNothingInTheFullDisksTrash(t *testing.T) {
	b := moveBench(t, "", 500, 400)
	var logged lockedBuffer
	b.w.log = slog.New(slog.NewTextHandler(&logged, nil))
	f := b.startNew()
	b.full("t1", "new.mkv", syscall.ENOSPC)
	if _, err := f.WriteAt([]byte(second), int64(len(first))); err != nil {
		t.Fatalf("the write answers %v", err)
	}
	b.machine.setFail(b.mount["t1"], nil)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	b.w.Wait()
	if got := b.moves(); !slices.Equal(got, []string{"t1>t2:done:unlink:done"}) {
		t.Fatalf("the moves: %v", got)
	}
	var left []string
	trash := filepath.Join(b.mount["t1"], "Atoll", "trash")
	if err := filepath.WalkDir(trash, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path != trash {
			left = append(left, path[len(trash):])
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("the full disk's trash holds %v", left)
	}
	if text := logged.String(); strings.Contains(text, "did not close cleanly") {
		t.Errorf("the log:\n%s", text)
	}
}

// The trash of the full disk answers ENOSPC as the copy a move left goes, but that copy is gone from its path all the
// same, deleted there in that moment: nothing is removed at its path, where nothing of it is, and the table of §17.2
// settles the trash (leave, removeHere; specs.md §21.2).
func TestACopyLeftGoneAsItsTrashFailsIsNotRemovedAtItsPath(t *testing.T) {
	b := moveBench(t, "", 500, 400)
	f := b.startNew()
	at := filepath.Join(b.mount["t1"], "media", "Films", "new.mkv")
	fired := false
	b.machine.setFail(b.mount["t1"], func(c, n string) error {
		switch {
		case c == "write" && n == "new.mkv":
			return syscall.ENOSPC
		case c == "rename" && n == "new.mkv" && !fired:
			fired = true
			if err := os.Remove(at); err != nil {
				t.Error(err)
			}
			return syscall.ENOSPC
		}
		return nil
	})
	if _, err := f.WriteAt([]byte(second), int64(len(first))); err != nil {
		t.Fatal(err)
	}
	must(t, f.Close())
	b.w.Wait()
	if !fired {
		t.Fatal("the trash never ran")
	}
	if b.on("t1", "Films/new.mkv") != "absent" || b.on("t2", "Films/new.mkv") != first+second {
		t.Errorf("t1 %q, t2 %q", b.on("t1", "Films/new.mkv"), b.on("t2", "Films/new.mkv"))
	}
	if got := b.removedHere(); !slices.Equal(got, []bool{false}) {
		t.Errorf("removed at its path: %v", got)
	}
	// The move done, its trash undone: nothing went there, nothing is left planned.
	if got := b.moves(); !slices.Equal(got, []string{"t1>t2:done:trash:undone"}) || b.planned() != 0 {
		t.Errorf("the moves: %v, %d operations left planned", got, b.planned())
	}
}

// Stopped once the purge of the copy left in the full disk's trash was journaled, a move's reprise resolves that purge
// as a purge's reprise resolves one, undone with the copy kept in the trash, never as a removal at its path, where
// nothing of it is (repriseMove; specs.md §21.2).
func TestAMoveStoppedAtItsPurgeResolvesThePurge(t *testing.T) {
	b := moveBench(t, "", 500, 400)
	f := b.startNew()
	b.full("t1", "new.mkv", syscall.ENOSPC)
	if !b.stopAt("move-purge-journaled", func() { _, _ = f.WriteAt([]byte(second), int64(len(first))) }) {
		t.Fatal("no stop")
	}
	b.machine.setFail(b.mount["t1"], nil)
	if err := b.w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The purge not carried out is undone: the copy stays in the trash, which its retention empties.
	if got := b.moves(); !slices.Equal(got, []string{"t1>t2:done:unlink:undone"}) || b.planned() != 0 {
		t.Errorf("the moves: %v, %d operations left planned", got, b.planned())
	}
	var held []string
	for _, data := range b.trashed("t1") {
		held = append(held, data)
	}
	if !slices.Equal(held, []string{first}) {
		t.Errorf("t1's trash holds %q", held)
	}
}

// A move a reprise resolves says so in the log, and never that it stays planned (Reprise).
func TestAMoveTheRepriseResolvesSaysSoInTheLog(t *testing.T) {
	b := moveBench(t, "", 500, 400)
	var logged lockedBuffer
	b.w.log = slog.New(slog.NewTextHandler(&logged, nil))
	f := b.startNew()
	b.full("t1", "new.mkv", syscall.ENOSPC)
	if !b.stopAt("move-placed", func() { _, _ = f.WriteAt([]byte(second), int64(len(first))) }) {
		t.Fatal("no stop")
	}
	b.machine.setFail(b.mount["t1"], nil)
	if err := b.w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	text := logged.String()
	if !strings.Contains(text, "a file the view moved for room resolved after a stop") || strings.Contains(text, "a file the view moved for room stays planned") {
		t.Errorf("the log:\n%s", text)
	}
}

// Stopped once the trash of the copy a move left was journaled, a move whose reprise finds the trash with no room,
// though the copy is gone from its path all the same in that moment, is not left planned for want of room: nothing of
// it is at its path to wait there, and the table of §17.2 settles the trash (trashLeft, noRoomStays; specs.md §21.2).
func TestARepriseWhoseTrashFailsWithTheCopyGoneSettlesIt(t *testing.T) {
	b := moveBench(t, "", 500, 400)
	f := b.startNew()
	b.full("t1", "new.mkv", syscall.ENOSPC)
	if !b.stopAt("move-trash-journaled", func() { _, _ = f.WriteAt([]byte(second), int64(len(first))) }) {
		t.Fatal("no stop")
	}
	at := filepath.Join(b.mount["t1"], "media", "Films", "new.mkv")
	fired := false
	b.machine.setFail(b.mount["t1"], func(c, n string) error {
		if c == "rename" && n == "new.mkv" && !fired {
			fired = true
			if err := os.Remove(at); err != nil {
				t.Error(err)
			}
			return syscall.ENOSPC
		}
		return nil
	})
	if err := b.w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.machine.setFail(b.mount["t1"], nil)
	if !fired {
		t.Fatal("the trash never ran")
	}
	if got := b.moves(); !slices.Equal(got, []string{"t1>t2:done:trash:undone"}) || b.planned() != 0 {
		t.Errorf("the moves: %v, %d operations left planned", got, b.planned())
	}
}

// Stopped once the trash of the copy a move left was journaled, a move whose reprise cannot tell whether the trash holds
// that copy, its look there failing with EIO, stays planned: an error is never an answer, and the next reprise resolves
// it (trashLeft; specs.md §21.2).
func TestARepriseThatCannotLookInTheTrashLeavesTheMovePlanned(t *testing.T) {
	b := moveBench(t, "", 500, 400)
	f := b.startNew()
	b.full("t1", "new.mkv", syscall.ENOSPC)
	if !b.stopAt("move-trash-journaled", func() { _, _ = f.WriteAt([]byte(second), int64(len(first))) }) {
		t.Fatal("no stop")
	}
	fired := false
	b.machine.setFail(b.mount["t1"], func(c, n string) error {
		if c == "opendir" && n == "trash" && !fired {
			fired = true
			return syscall.EIO
		}
		return nil
	})
	if err := b.w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.machine.setFail(b.mount["t1"], nil)
	if !fired {
		t.Fatal("the look never ran")
	}
	if got := b.moves(); !slices.Equal(got, []string{"t1>t2:planned:trash:planned"}) || b.on("t1", "Films/new.mkv") != first {
		t.Errorf("after the failed look: %v, t1 %q", got, b.on("t1", "Films/new.mkv"))
	}
	if err := b.w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := b.moves(); !slices.Equal(got, []string{"t1>t2:done:trash:done"}) || b.planned() != 0 {
		t.Errorf("after the next reprise: %v, %d operations left planned", got, b.planned())
	}
}

// Stopped once the trash of the copy a move left was journaled, a move whose reprise sends that copy to the trash, where
// it is written to before the table of §17.2 looks at it, compares it with the look right before the move: no longer
// the copy, it goes back where it was (trashLeft, ResolveTrashNow; specs.md §17.2, §21.2).
func TestACopyEditedInTheTrashAtAReprisesGoesBack(t *testing.T) {
	b := moveBench(t, "", 500, 400)
	f := b.startNew()
	b.full("t1", "new.mkv", syscall.ENOSPC)
	if !b.stopAt("move-trash-journaled", func() { _, _ = f.WriteAt([]byte(second), int64(len(first))) }) {
		t.Fatal("no stop")
	}
	top := filepath.Join(b.mount["t1"], "Atoll", "trash")
	renamed, edited := false, false
	b.machine.setFail(b.mount["t1"], func(c, n string) error {
		switch {
		case c == "rename" && n == "new.mkv":
			renamed = true
		case renamed && !edited:
			_ = filepath.WalkDir(top, func(path string, e fs.DirEntry, err error) error {
				if err != nil || e.IsDir() || e.Name() != "new.mkv" {
					return err
				}
				edited = true
				g, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					return err
				}
				_, err = g.WriteString(" edited")
				return errors.Join(err, g.Close())
			})
		}
		return nil
	})
	if err := b.w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.machine.setFail(b.mount["t1"], nil)
	if !edited {
		t.Fatal("nothing was written in the trash")
	}
	if got := b.moves(); !slices.Equal(got, []string{"t1>t2:done:trash:undone"}) || b.planned() != 0 {
		t.Errorf("the moves: %v, %d operations left planned", got, b.planned())
	}
	if got := b.on("t1", "Films/new.mkv"); got != first+" edited" || len(b.trashed("t1")) != 0 {
		t.Errorf("t1 %q, its trash %v", got, b.trashed("t1"))
	}
}

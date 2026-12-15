package jobs

// The view's own operations around a rename of the view: its new name replaced or deleted through the view while a
// pass walks (flaw 87), and its old name held while it is left planned (flaw 88), as a deletion's is (flaw 89); and a
// folder's rename, whose files stay presented until their move is decided, and over which no removal goes (flaw 90).

import (
	"errors"
	"sync"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/view/writer"
)

// Flaw 87 of conformance/models/README.md (TLC, ViewMakeOnTheWay, 2026-12-13), the maintainer's remedy of 2026-12-14,
// "the view's trash is no undoing": a file renamed through the view on the
// disk that holds it alone, x to y, then replaced by the file of another disk renamed onto y. A pass begins once the
// replacement is journaled and before its copy goes to the trash: its walk of the first disk waits at y, a name of an
// operation of the view planned, and leaves the copy's clock as it was. The replacement then sends the copy at y to the
// trash and makes its rename; the pass's take-in reads the first rename as undone by a user, y no longer holding the
// inode it moved, and takes it in, the copy's row still at x, its clock not running: the view presents x, which no disk
// holds, until a later walk finds the copy gone. Now the rename waits, compared as any, the view presenting nothing at x.
func TestARenameWhoseNewNameTheViewReplacedFromAnotherDiskDuringAWalkIsNotPresentedAtItsOldName(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t2", "Films/x.mkv", "the film x")
	b.write("t1", "Shows/y.mkv", "the show y")
	b.scan(true)
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Films/x.mkv", "Films/y.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	journaled, proceed, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	var held, freed sync.Once
	b.at["trash-folders"] = func() { held.Do(func() { close(journaled); <-proceed }) }
	var replaced error
	b.at["taking-in"] = func() { freed.Do(func() { close(proceed); replaced = <-done }) }
	go func() { done <- w.Rename(t.Context(), "Shows/y.mkv", "Films/y.mkv", false, viewer) }()
	<-journaled
	b.pass()
	if replaced != nil {
		t.Fatalf("the replacement: %v", replaced)
	}
	if open := b.openViewOps(); len(open) != 1 || open[0].Kind != "replace" {
		t.Logf("open operations of the view after the pass: %+v", open)
	}
	if got := b.presented("Films/x.mkv"); got != "" {
		t.Errorf("after the pass the view presents Films/x.mkv from %s, which holds %q there", got, b.readMedia(got, "Films/x.mkv"))
	}
	for range 4 {
		b.now += settleNS + 60_000_000_000
		b.pass()
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
	}
	if got := b.text("SELECT group_concat(CAST(lpath AS TEXT), ' ') FROM files"); got != "Films/y.mkv" {
		t.Errorf("the catalog holds %s", got)
	}
}

// Flaw 87's form with the view's deletion in place of its replacement: Films/x renamed through the view to Films/y on
// t2, then Films/y deleted through the view, a pass beginning between the deletion's journal and its trash.
func TestARenameWhoseNewNameTheViewDeletedDuringAWalkIsNotPresentedAtItsOldName(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t2", "Films/x.mkv", "the film x")
	b.write("t1", "Shows/y.mkv", "the show y")
	b.scan(true)
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Films/x.mkv", "Films/y.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	journaled, proceed, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	var held, freed sync.Once
	b.at["trash-folders"] = func() { held.Do(func() { close(journaled); <-proceed }) }
	var deleted error
	b.at["taking-in"] = func() { freed.Do(func() { close(proceed); deleted = <-done }) }
	go func() { done <- w.Unlink(t.Context(), "Films/y.mkv", viewer) }()
	<-journaled
	b.pass()
	if deleted != nil {
		t.Fatalf("the deletion: %v", deleted)
	}
	if got := b.presented("Films/x.mkv"); got != "" {
		t.Errorf("after the pass the view presents Films/x.mkv from %s, which holds %q there", got, b.readMedia(got, "Films/x.mkv"))
	}
	for range 4 {
		b.now += settleNS + 60_000_000_000
		b.pass()
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
	}
	if got := b.text("SELECT group_concat(CAST(lpath AS TEXT), ' ') FROM files"); got != "Shows/y.mkv" {
		t.Errorf("the catalog holds %s", got)
	}
}

// Flaw 88 of conformance/models/README.md (TLC, ViewMakeOnTheWayLive, 2026-12-13), the maintainer's remedy of
// 2026-12-14, "hold the old name": a rename of the view, Shows/y to
// Films/y, left planned on the disk that holds Shows/y alone, its rename failing; through the view, which presents
// Shows/y as gone while that rename is planned, a user renames Films/x, on the other disk alone, onto Shows/y; the view's
// reprise then finds the first rename not made, and undoes it. Two files hold Shows/y, one on each disk: each pass
// decides the film's move path-taken and the show's copy ends conflict, both below their level, the view's second
// rename never taken in. Now the view refuses, EBUSY, to make, link or rename anything onto Shows/y until its reprise
// resolves the first rename.
func TestTheOldNameOfARenameOfTheViewLeftPlannedIsHeldUntilItsReprise(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t2", "Films/x.mkv", "the film x")
	b.write("t1", "Shows/y.mkv", "the show y")
	b.scan(true)
	w := b.viewOf()
	b.fail[b.dirs["t1"]] = func(call, _ string) error {
		if call == "rename" {
			return syscall.EIO
		}
		return nil
	}
	if err := w.Rename(t.Context(), "Shows/y.mkv", "Films/y.mkv", false, viewer); !errors.Is(err, ops.ErrDiskLost) {
		t.Fatalf("the first rename: %v, want one that stays planned", err)
	}
	b.fail[b.dirs["t1"]] = nil
	if got := b.presented("Shows/y.mkv"); got != "" {
		t.Fatalf("Shows/y.mkv presented from %q while its rename is planned", got)
	}
	if err := w.Rename(t.Context(), "Films/x.mkv", "Shows/y.mkv", false, viewer); !errors.Is(err, writer.ErrHeld) {
		t.Fatalf("the second rename: %v, want %v", err, writer.ErrHeld)
	}
	if _, _, err := w.Create(t.Context(), "Shows/y.mkv", 0o644, viewer); !errors.Is(err, writer.ErrHeld) {
		t.Errorf("a new file at the held name: %v, want %v", err, writer.ErrHeld)
	}
	if _, err := w.Mkdir(t.Context(), "Shows/y.mkv", 0o755, viewer); !errors.Is(err, writer.ErrHeld) {
		t.Errorf("a folder at the held name: %v, want %v", err, writer.ErrHeld)
	}
	if _, err := w.Link(t.Context(), "Films/x.mkv", "Shows/y.mkv", viewer); !errors.Is(err, writer.ErrHeld) {
		t.Errorf("a link at the held name: %v, want %v", err, writer.ErrHeld)
	}
	if err := w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := b.presented("Shows/y.mkv"); got != "t1" {
		t.Errorf("after the reprise Shows/y.mkv presented from %q, want t1", got)
	}
	for range 4 {
		b.pass()
		b.now += settleNS + 60_000_000_000
	}
	for _, v := range b.openViewOps() {
		t.Errorf("view op %d %s %s -> %s on %s, %s, not taken in", v.ID, v.Kind, v.Path, v.Path2, v.Disk, v.State)
	}
	if got := b.text("SELECT group_concat(CAST(lpath AS TEXT) || ':' || state, ' ') FROM (SELECT lpath, state FROM files ORDER BY lpath)"); got != "Films/x.mkv:ok Shows/y.mkv:ok" {
		t.Errorf("files %s, want both ok", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if got := b.readMedia(id, "Shows/y.mkv"); got != "the show y" {
			t.Errorf("%s holds %q at Shows/y.mkv, want the show", id, got)
		}
		if got := b.readMedia(id, "Films/x.mkv"); got != "the film x" {
			t.Errorf("%s holds %q at Films/x.mkv, want the film", id, got)
		}
	}
}

// Flaw 89 of conformance/models/README.md (found by a test, 2026-12-15), the maintainer's remedy of 2026-12-15, "hold the
// deleted name too": a deletion of the view left planned on t1, its trash failing, the view presents nothing at
// Shows/y. Before, a new file made there landed on t2, and once the reprise undid the deletion, the pass took it for a
// copy of the old one, never verified, hidden behind it until a scrub made a conflict. Now the view refuses, EBUSY, to
// make, link or rename anything onto Shows/y until its reprise resolves the deletion.
func TestTheNameOfADeletionOfTheViewLeftPlannedIsHeldUntilItsReprise(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "Shows/y.mkv", "the show y")
	b.write("t2", "Films/x.mkv", "the film x")
	b.scan(true)
	w := b.viewOf()
	b.fail[b.dirs["t1"]] = func(call, _ string) error {
		if call == "rename" {
			return syscall.EIO
		}
		return nil
	}
	if err := w.Unlink(t.Context(), "Shows/y.mkv", viewer); !errors.Is(err, ops.ErrDiskLost) {
		t.Fatalf("the deletion: %v, want one that stays planned", err)
	}
	b.fail[b.dirs["t1"]] = nil
	b.spaces = map[string][2]int64{b.dirs["t1"]: {1 << 30, 1 << 20}}
	if _, _, err := w.Create(t.Context(), "Shows/y.mkv", 0o644, viewer); !errors.Is(err, writer.ErrHeld) {
		t.Errorf("a new file at the held name: %v, want %v", err, writer.ErrHeld)
	}
	b.spaces = nil
	if err := w.Rename(t.Context(), "Films/x.mkv", "Shows/y.mkv", false, viewer); !errors.Is(err, writer.ErrHeld) {
		t.Errorf("a rename onto the held name: %v, want %v", err, writer.ErrHeld)
	}
	if _, err := w.Symlink(t.Context(), "Shows/y.mkv", "x", viewer); !errors.Is(err, writer.ErrHeld) {
		t.Errorf("a symbolic link at the held name: %v, want %v", err, writer.ErrHeld)
	}
	if err := w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := b.presented("Shows/y.mkv"); got != "t1" {
		t.Errorf("after the reprise Shows/y.mkv presented from %q, want t1", got)
	}
	for range 4 {
		b.pass()
		b.now += settleNS + 60_000_000_000
	}
	for _, v := range b.openViewOps() {
		t.Errorf("view op %d %s %s on %s, %s, not taken in", v.ID, v.Kind, v.Path, v.Disk, v.State)
	}
	if got := b.text("SELECT group_concat(CAST(lpath AS TEXT) || ':' || state, ' ') FROM (SELECT lpath, state FROM files ORDER BY lpath)"); got != "Films/x.mkv:ok Shows/y.mkv:ok" {
		t.Errorf("files %s, want both ok", got)
	}
}

// Flaw 90 of conformance/models/README.md (TLC, GateViewFoldersLive and four more, 2026-12-15, once the model's view
// presented nothing of a copy whose clock runs, as the code's does), the maintainer's remedy of 2026-12-15, "the view's
// rename explains the clock": a folder renamed through the view, A to B, on the
// two disks that hold it. The next walk of each disk finds its copies at B, not at their rows' names, and starts their
// clocks, moved; until a pass decides the move, settle later, the view presented nothing of them, B empty. Now the
// view presents them at B, its rename explaining their clocks.
func TestTheFilesOfAFolderRenamedThroughTheViewStayPresentedUntilTheirMoveIsDecided(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "A/x.mkv", "the film x")
	b.write("t2", "A/x.mkv", "the film x")
	b.scan(true)
	w := b.viewOf()
	if err := w.Rename(t.Context(), "A", "B", false, viewer); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		b.pass()
		if got := b.presented("B/x.mkv"); got == "" {
			t.Errorf("after pass %d the view presents nothing at B/x.mkv, which both disks hold", i+1)
		}
		b.now += settleNS + 60_000_000_000
	}
}

// Flaw 90, its lasting form: while B looked empty, B was removed through the view; its disks held the files, so the
// removal went on to them by a pass, which never found B empty: the removal was never taken in, the view presented
// nothing below B for good. Now B is not empty, and the remedy's guard, "no removal over a known file", refuses it
// whatever the view presents.
func TestAFolderRenamedThroughTheViewIsNotRemovedOverItsFiles(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "A/x.mkv", "the film x")
	b.write("t2", "A/x.mkv", "the film x")
	b.scan(true)
	w := b.viewOf()
	if err := w.Rename(t.Context(), "A", "B", false, viewer); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	var removed error
	b.at["taking-in"] = func() { once.Do(func() { removed = w.Rmdir(t.Context(), "B", viewer) }) }
	b.pass()
	if !errors.Is(removed, writer.ErrNotEmpty) {
		t.Errorf("the removal of B during the pass: %v, want %v", removed, writer.ErrNotEmpty)
	}
	for range 4 {
		b.now += settleNS + 60_000_000_000
		b.pass()
	}
	for _, v := range b.openViewOps() {
		t.Errorf("view op %d %s %s on %s, %s, not taken in", v.ID, v.Kind, v.Path, v.Disk, v.State)
	}
	if got := b.presented("B/x.mkv"); got == "" {
		t.Errorf("the view presents nothing at B/x.mkv, which t1 holds %q and t2 %q", b.readMedia("t1", "B/x.mkv"), b.readMedia("t2", "B/x.mkv"))
	}
}

// The guard of flaw 90's remedy, "no removal over a known file", alone: a folder whose files the view presents nothing
// of, their copies' clocks running gone, deleted directly on every disk a moment ago, is not removed through the view
// until a pass decides their deletion: the catalog still holds them below it.
func TestAFolderIsNotRemovedThroughTheViewOverAFileTheCatalogHoldsBelowIt(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "A/x.mkv", "the film x")
	b.write("t2", "A/x.mkv", "the film x")
	b.scan(true)
	for _, id := range []string{"t1", "t2"} {
		b.remove(id, "A/x.mkv")
	}
	b.pass()
	if got := b.presented("A/x.mkv"); got != "" {
		t.Fatalf("A/x.mkv presented from %q once its copies are gone", got)
	}
	w := b.viewOf()
	if err := w.Rmdir(t.Context(), "A", viewer); !errors.Is(err, writer.ErrNotEmpty) {
		t.Errorf("the removal of A while the catalog holds A/x.mkv: %v, want %v", err, writer.ErrNotEmpty)
	}
	for range 3 {
		b.now += settleNS + 60_000_000_000
		b.pass()
	}
	if err := w.Rmdir(t.Context(), "A", viewer); err != nil {
		t.Errorf("the removal of A once the deletion is decided: %v", err)
	}
}

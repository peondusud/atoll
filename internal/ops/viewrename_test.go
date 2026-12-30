package ops

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/layout"
)

// A rename of a file through Atoll's own view, on a disk whose driver has no RENAME_NOREPLACE, as ntfs-3g and
// lowntfs-3g, goes through <workdir>/tmp/ at the name of an operation of ops of its own, as a rename of Atoll's own
// does (specs.md §17.1, §21.2; the maintainer, 2026-12-10). It was a link, a look at the old name, then an unlink of
// that name: a file a program saved at it between the two was removed in silence, the rename said done.

func viewLike(string) (*fsx.Stat, error) { return &fsx.Stat{Mode: 0o755}, nil }

// viewsRename is the operation of ops a rename of the view from a to b names, the file at a its own.
func viewsRename(t *testing.T, mount string) *Op {
	t.Helper()
	return &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "a", Path2: "b", FileKey: keyAt(t, mount, "media/a")}
}

// resolving opens the disk again as ntfs-3g mounts it, which a reprise learns from the type of its mount, and resolves
// the rename there.
func resolving(t *testing.T, mount string, op *Op) (bool, error) {
	t.Helper()
	d := openAt(t, mount, asNTFS3G)
	d.driver = "fuseblk"
	return d.ResolveViewRename(op)
}

// A file a program saves at the old name right before that name goes stays at it, and the file renamed is at its new
// name: the save came after the rename, as on a driver whose rename takes the name in one step.
func TestAFileSavedAsAViewsRenameLetsGoOfItsNameStays(t *testing.T) {
	const saved = "a file saved at a"
	mount := newMount(t)
	put(t, mount, "media/a", "film")
	op := viewsRename(t, mount)
	fired := false
	d := openAt(t, mount, lettingGo("a", "7.part", func() { fired = true; save(t, mount, "media/a", saved) }))
	err := d.RenameUserThrough(op, viewLike, nil)
	switch {
	case !fired:
		t.Fatal("no call took the old name away")
	case err != nil:
		t.Errorf("the rename gave %v", err)
	}
	if !holding(mount, "media/a", saved) {
		t.Error("the file saved is not at its name")
	}
	if !holding(mount, "media/b", "film") {
		t.Error("the file renamed is not at its new name")
	}
	if !absent(mount, "Atoll/tmp/7.part") {
		t.Error("tmp/ keeps the operation's name")
	}
}

// On a driver that has the flag the rename is one call, and nothing goes through tmp/.
func TestAViewsRenameWithTheFlagIsOneCall(t *testing.T) {
	mount := newMount(t)
	put(t, mount, "media/a", "film")
	op := viewsRename(t, mount)
	var moves []string
	d := openAt(t, mount, func(call, name string) error {
		if call == "link" || call == "plainrename" || call == "unlink" || call == "rename" {
			moves = append(moves, call+" "+name)
		}
		return nil
	})
	if err := d.RenameUserThrough(op, viewLike, nil); err != nil {
		t.Fatal(err)
	}
	if len(moves) != 1 || moves[0] != "rename b" {
		t.Errorf("the rename made %q, want one rename", moves)
	}
	if !holding(mount, "media/b", "film") || !absent(mount, "media/a") || !absent(mount, "Atoll/tmp") {
		t.Error("the file is not at its new name alone, or tmp/ was made")
	}
}

// Whatever call stops such a rename, its reprise leaves the file renamed at one of its two names, the one it says, a
// file saved at the old name at that name, and nothing in tmp/.
func TestAViewsRenameThroughTmpStoppedAtEachCallIsResolved(t *testing.T) {
	const saved = "a file saved at a"
	run := func(at int) (mount string, op *Op, calls []string, fired bool) {
		mount = newMount(t)
		put(t, mount, "media/a", "film")
		op = viewsRename(t, mount)
		hook := lettingGo("a", "7.part", func() { fired = true; save(t, mount, "media/a", saved) })
		_ = openAt(t, mount, func(call, name string) error {
			if err := hook(call, name); err != nil {
				return err
			}
			if calls = append(calls, call+" "+name); len(calls) == at {
				return syscall.EIO
			}
			return nil
		}).RenameUserThrough(op, viewLike, nil)
		return mount, op, calls, fired
	}
	_, _, calls, fired := run(0)
	if !fired || len(calls) < 8 {
		t.Fatalf("the rename made %q, a file saved: %v", calls, fired)
	}
	for i, call := range calls {
		mount, op, _, fired := run(i + 1)
		done, err := resolving(t, mount, op)
		if err != nil {
			t.Errorf("call %d of %d (%s) failing: the reprise gave %v", i+1, len(calls), call, err)
			continue
		}
		atOld, atNew := holding(mount, "media/a", "film"), holding(mount, "media/b", "film")
		if atOld == atNew || atNew != done {
			t.Errorf("call %d of %d (%s) failing: done %v, the file at its old name %v, at its new name %v", i+1, len(calls), call, done, atOld, atNew)
		}
		if fired && !holding(mount, "media/a", saved) {
			t.Errorf("call %d of %d (%s) failing: the file saved is not at its name", i+1, len(calls), call)
		}
		if !absent(mount, "Atoll/tmp/7.part") {
			t.Errorf("call %d of %d (%s) failing: tmp/ keeps the operation's name", i+1, len(calls), call)
		}
	}
}

// What the rename took from the old name that is not the file waits in tmp/ while that name holds yet another file,
// and so does its reprise; once the name is free it goes back to it, and the rename is done.
func TestWhatAViewsRenameTookWaitsInTmpWhileItsNameIsTaken(t *testing.T) {
	const saved, later = "a file saved at a", "a file saved later at a"
	mount := newMount(t)
	put(t, mount, "media/a", "film")
	op := viewsRename(t, mount)
	taken := false
	hook := lettingGo("a", "7.part", func() { taken = true; save(t, mount, "media/a", saved) })
	err := openAt(t, mount, func(call, at string) error {
		if taken && call == "link" && at == "a" {
			// The name is taken again right before what was taken goes back to it.
			put(t, mount, "media/a", later)
		}
		return hook(call, at)
	}).RenameUserThrough(op, viewLike, nil)
	if !errors.Is(err, ErrWaitsInTmp) {
		t.Fatalf("the rename gave %v, want what it took waiting in tmp/", err)
	}
	if !holding(mount, "media/a", later) || !holding(mount, "Atoll/tmp/7.part", saved) || !holding(mount, "media/b", "film") {
		t.Fatal("a file is not where it must be: the later one at its name, the one taken in tmp/, the file renamed at its new name")
	}
	if _, err := resolving(t, mount, op); !errors.Is(err, ErrWaitsInTmp) {
		t.Fatalf("the reprise gave %v, want what the rename took still waiting", err)
	}
	if !holding(mount, "Atoll/tmp/7.part", saved) || !holding(mount, "media/a", later) {
		t.Fatal("the reprise moved a file while the name was taken")
	}
	if err := os.Remove(filepath.Join(mount, "media", "a")); err != nil {
		t.Fatal(err)
	}
	done, err := resolving(t, mount, op)
	if err != nil || !done {
		t.Fatalf("the reprise gave %v, done %v", err, done)
	}
	if !holding(mount, "media/a", saved) || !holding(mount, "media/b", "film") || !absent(mount, "Atoll/tmp/7.part") {
		t.Error("the file taken is not back at its name, or the file renamed not at its new name alone")
	}
}

// A rename that never ran is undone, and the reprise of an operation that is no rename is refused.
func TestTheRepriseOfAViewsRenameThatNeverRan(t *testing.T) {
	mount := newMount(t)
	put(t, mount, "media/a", "film")
	op := viewsRename(t, mount)
	done, err := resolving(t, mount, op)
	if err != nil || done {
		t.Errorf("the reprise gave %v, done %v, of a rename that never ran", err, done)
	}
	if !holding(mount, "media/a", "film") || !absent(mount, "media/b") {
		t.Error("the file is not at its old name alone")
	}
	trash := *op
	trash.Kind = catalog.OpTrash
	if _, err := resolving(t, mount, &trash); err == nil {
		t.Error("a move to the trash was resolved as a rename of the view")
	}
}

// A rename the view gave up, its row undone when a disk it needed was taken out, is a reprise's: whatever call stopped
// it, the file is at one of its two names, the operation ended as found, nothing is left in tmp/, and no row of a copy
// is written, as the view's journal no longer answers for the rename and the next walk reads the disk.
func TestAViewsRenameGivenUpIsSettledWithNoRowOfACopy(t *testing.T) {
	run := func(at int) (p *pool, op *Op, calls int) {
		p = newPool(t, func(mount string) { put(t, mount, "media/a", "film") })
		p.driver = "fuseblk"
		ctx := t.Context()
		v := &catalog.ViewOp{Kind: catalog.ViewRename, Disk: "t1", Path: "a", Path2: "b", FileKey: keyAt(t, p.mount, "media/a"), AtNS: repriseNow, ThroughTmp: true}
		if err := catalog.BeginViewOp(ctx, p.db, v); err != nil {
			t.Fatal(err)
		}
		op = &Op{ID: v.RenameOp, Disk: "t1", Kind: catalog.OpRename, Path: "a", Path2: "b", FileKey: v.FileKey}
		if at >= 0 {
			_ = p.disk(func(call, name string) error {
				if err := asNTFS3G(call, name); err != nil {
					return err
				}
				if calls++; calls == at {
					return syscall.EIO
				}
				return nil
			}).RenameUserThrough(op, viewLike, nil)
		}
		if _, err := p.db.ExecContext(ctx, "UPDATE view_ops SET state = 'undone' WHERE id = ?", v.ID); err != nil {
			t.Fatal(err)
		}
		return p, op, calls
	}
	_, _, calls := run(0)
	if calls < 8 {
		t.Fatalf("the rename made %d calls", calls)
	}
	for at := -1; at <= calls; at++ {
		p, op, _ := run(at)
		planned, err := catalog.PlannedOps(t.Context(), p.db)
		if err != nil || len(planned) != 1 || planned[0].ID != op.ID || !planned[0].GivenUp {
			t.Fatalf("call %d failing: a reprise is given %+v, %v; want the rename, given up", at, planned, err)
		}
		out, err := p.disk(asNTFS3G).Recover(t.Context(), p.db, planned, repriseNow+int64(time.Hour), retention)
		if err != nil {
			t.Errorf("call %d failing: the reprise gave %v", at, err)
			continue
		}
		atOld, atNew := holding(p.mount, "media/a", "film"), holding(p.mount, "media/b", "film")
		state := p.opState(op.ID)
		if atOld == atNew || atNew != (state == catalog.OpDone) || atOld != (state == catalog.OpUndone) || out.Finished != atNew {
			t.Errorf("call %d failing: the operation %s (finished %v), the file at its old name %v, at its new name %v", at, state, out.Finished, atOld, atNew)
		}
		if at == -1 && !atOld || at == 0 && !atNew {
			t.Errorf("call %d failing: a rename that never ran is undone, one that ran is done; the file at its new name: %v", at, atNew)
		}
		if !absent(p.mount, "Atoll/tmp/"+layout.PartName(op.ID)) {
			t.Errorf("call %d failing: tmp/ keeps the operation's name", at)
		}
		// A row said to sit at the new name of a file whose path is the old one is a copy Atoll's own rename left behind,
		// which the next pass renames back: the user's rename would be undone.
		if n := p.count("SELECT count(*) FROM copies WHERE old_lpath IS NOT NULL"); n != 0 {
			t.Errorf("call %d failing: %d copies said to sit at another name than their file's, want none, as no row of a copy is written", at, n)
		}
		if n := p.count("SELECT count(*) FROM files WHERE CAST(lpath AS TEXT) = 'a'"); n != 1 {
			t.Errorf("call %d failing: %d files at the old path in the catalog, want the one", at, n)
		}
		if n := p.count("SELECT count(*) FROM events WHERE kind LIKE 'op-%'"); n != 0 {
			t.Errorf("call %d failing: %d events of an operation, want none", at, n)
		}
	}
}

// The reprise of a view's rename makes durable what it settles, as a reprise of a rename does (specs.md §17.2): the way
// to the new name first, whatever it finds; then, of a rename it undoes, the file at its old name and the folders of
// both names; of one it finishes, tmp/ once the old name went through it, the file at its new name, whose own record
// lost a name, and the folder it left, that folder alone when the old name was gone already; and of one whose new name
// no longer holds the file at its last look, what an undone one syncs, after that.
func TestTheRepriseOfAViewsRenameSyncsItsNames(t *testing.T) {
	way := []string{"syncentry b", "sync E", "sync media", "sync "}
	for _, tc := range []struct {
		name string
		// linked: the file is at its new name too; moved: its old name went; emptied: the new name goes, around
		// Atoll, as the reprise lets go of the old one.
		linked, moved, emptied bool
		done                   bool
		want                   []string
	}{
		{"never ran", false, false, false, false, append(slices.Clone(way), "syncentry a", "sync D", "sync E")},
		{"linked at its new name", true, false, false, true, append(slices.Clone(way),
			"syncentry Atoll", "sync ", "syncentry tmp", "sync Atoll", "sync tmp", "syncentry b", "sync D")},
		// Nothing to let go of: the folder the old name left alone.
		{"at its new name alone", true, true, false, true, append(slices.Clone(way), "sync D")},
		// Undone after all: what both names hold then is made durable too.
		{"linked, its new name emptied before the last look", true, false, true, false, append(slices.Clone(way),
			"syncentry Atoll", "sync ", "syncentry tmp", "sync Atoll", "sync tmp", "syncentry b", "sync D", "syncentry a", "sync D", "sync E")},
	} {
		mount := newMount(t)
		put(t, mount, "media/D/a", "film")
		if err := os.MkdirAll(filepath.Join(mount, "media", "E"), 0o755); err != nil {
			t.Fatal(err)
		}
		op := &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "D/a", Path2: "E/b", FileKey: keyAt(t, mount, "media/D/a")}
		if tc.linked {
			if err := os.Link(filepath.Join(mount, "media", "D", "a"), filepath.Join(mount, "media", "E", "b")); err != nil {
				t.Fatal(err)
			}
		}
		if tc.moved {
			if err := os.Remove(filepath.Join(mount, "media", "D", "a")); err != nil {
				t.Fatal(err)
			}
		}
		var syncs []string
		emptied := !tc.emptied
		d := openAt(t, mount, func(call, name string) error {
			if strings.HasPrefix(call, "sync") {
				syncs = append(syncs, call+" "+name)
			}
			if call == "setmtime" && !emptied {
				emptied = true
				if err := os.Remove(filepath.Join(mount, "media", "E", "b")); err != nil {
					t.Error(err)
				}
			}
			return asNTFS3G(call, name)
		})
		d.driver = "fuseblk"
		done, err := d.ResolveViewRename(op)
		if err != nil || done != tc.done || !emptied {
			t.Errorf("%s: done %v, %v, emptied %v", tc.name, done, err, emptied)
		}
		if !slices.Equal(syncs, tc.want) {
			t.Errorf("%s: the syncs were\n%q, want\n%q", tc.name, syncs, tc.want)
		}
	}
}

// A rename of the view runs and is resolved only under an operation that is a rename, on the disk it opened; and a
// reprise that finished it looks at the new name once more: a file gone from it since is no rename done.
func TestAViewsRenameAsksFirst(t *testing.T) {
	mount := newMount(t)
	put(t, mount, "media/a", "film")
	op := viewsRename(t, mount)
	trash := *op
	trash.Kind = catalog.OpTrash
	if err := openAt(t, mount, asNTFS3G).RenameUserThrough(&trash, viewLike, nil); err == nil {
		t.Error("a rename of the view ran under a move to the trash")
	}
	if !holding(mount, "media/a", "film") || !absent(mount, "media/b") || !absent(mount, "Atoll/tmp") {
		t.Fatal("something moved")
	}
	for _, change := range []func(d *Disk){func(d *Disk) { d.mountID++ }, func(d *Disk) { d.dev++ }} {
		if err := os.Link(filepath.Join(mount, "media", "a"), filepath.Join(mount, "media", "b")); err != nil {
			t.Fatal(err)
		}
		d := openAt(t, mount, asNTFS3G)
		d.driver = "fuseblk"
		change(d)
		if done, err := d.ResolveViewRename(op); !errors.Is(err, ErrDiskLost) || done {
			t.Errorf("on a disk that is no longer the one opened: done %v, %v", done, err)
		}
		if !holding(mount, "media/a", "film") || !holding(mount, "media/b", "film") {
			t.Fatal("a name went on a disk that is no longer the one opened")
		}
		if err := os.Remove(filepath.Join(mount, "media", "b")); err != nil {
			t.Fatal(err)
		}
	}
	// The file linked at both names: the reprise lets go of the old one; the new one goes, around it, before its last
	// look.
	if err := os.Link(filepath.Join(mount, "media", "a"), filepath.Join(mount, "media", "b")); err != nil {
		t.Fatal(err)
	}
	gone := false
	d := openAt(t, mount, func(call, name string) error {
		if call == "setmtime" && !gone {
			gone = true
			if err := os.Remove(filepath.Join(mount, "media", "b")); err != nil {
				t.Error(err)
			}
		}
		return asNTFS3G(call, name)
	})
	d.driver = "fuseblk"
	if done, err := d.ResolveViewRename(op); err != nil || done || !gone {
		t.Errorf("the new name emptied before the last look: done %v, %v, emptied %v", done, err, gone)
	}
}

// A symbolic link is renamed through tmp/ as a file is, and whatever call stops it, its reprise leaves it at one of its
// two names, the one it says, and nothing in tmp/ (specs.md §21.2; conformance/models/README.md, flaw 118, the
// maintainer's remedy of 2026-12-19, "links renamed as files are").
func TestAViewsRenameOfASymbolicLinkStoppedAtEachCallIsResolved(t *testing.T) {
	leads := func(mount, rel string) bool {
		to, err := os.Readlink(filepath.Join(mount, filepath.FromSlash(rel)))
		return err == nil && to == "elsewhere"
	}
	run := func(at int) (mount string, op *Op, calls []string, err error) {
		mount = newMount(t)
		if err := os.Symlink("elsewhere", filepath.Join(mount, "media", "a")); err != nil {
			t.Fatal(err)
		}
		op = viewsRename(t, mount)
		err = openAt(t, mount, func(call, name string) error {
			if err := asNTFS3G(call, name); err != nil {
				return err
			}
			if calls = append(calls, call+" "+name); len(calls) == at {
				return syscall.EIO
			}
			return nil
		}).RenameUserThrough(op, viewLike, nil)
		return mount, op, calls, err
	}
	mount, _, calls, err := run(0)
	if err != nil || !leads(mount, "media/b") || !absent(mount, "media/a") || !absent(mount, "Atoll/tmp/7.part") {
		t.Fatalf("the rename of a link gave %v after %q", err, calls)
	}
	for i, call := range calls {
		mount, op, _, _ := run(i + 1)
		done, err := resolving(t, mount, op)
		atOld, atNew := leads(mount, "media/a"), leads(mount, "media/b")
		if err != nil || atOld == atNew || atNew != done || !absent(mount, "Atoll/tmp/7.part") {
			t.Errorf("call %d of %d (%s) failing: %v, done %v, the link at its old name %v, at its new name %v", i+1, len(calls), call, err, done, atOld, atNew)
		}
	}
	// On a driver that refuses the flag and that no operation names, as one not known to: a link, then an unlink.
	mount = newMount(t)
	if err := os.Symlink("elsewhere", filepath.Join(mount, "media", "a")); err != nil {
		t.Fatal(err)
	}
	if err := openAt(t, mount, asNTFS3G).RenameUser("a", "b", false, keyAt(t, mount, "media/a"), viewLike, nil); err != nil || !leads(mount, "media/b") || !absent(mount, "media/a") {
		t.Errorf("with no operation to go through: %v", err)
	}
	// A folder at that name is none of a file's rename.
	put(t, mount, "media/d/x", "x")
	if err := openAt(t, mount, nil).RenameUser("d", "e", false, keyAt(t, mount, "media/d"), viewLike, nil); !errors.Is(err, ErrGone) {
		t.Errorf("a folder renamed as a file: %v, want %v", err, ErrGone)
	}
}

// What a stop left in tmp/ of a link's rename, its two names free, goes to the new one; a rename of a copy of Atoll's
// own, which its row records, takes no symbolic link of its inode for that copy (specs.md §17.2).
func TestASymbolicLinkParkedByAViewsRenameGoesToItsNewName(t *testing.T) {
	mount := newMount(t)
	if err := os.MkdirAll(filepath.Join(mount, "Atoll", "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("elsewhere", filepath.Join(mount, "Atoll", "tmp", "7.part")); err != nil {
		t.Fatal(err)
	}
	key := keyAt(t, mount, "Atoll/tmp/7.part")
	op := &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "a", Path2: "b", FileKey: key}
	d := openAt(t, mount, nil)
	row := &renamedCopy{KnownCopy: &catalog.KnownCopy{FileKey: sql.NullString{String: key, Valid: true}}}
	if seen, _, err := d.seenRenamed(d.parkOf(op), op, row); err != nil || seen != SeenOther {
		t.Errorf("a link where a row records a copy is seen %q, %v", seen, err)
	}
	if done, err := resolving(t, mount, op); err != nil || !done {
		t.Errorf("the reprise gave %v, done %v", err, done)
	}
	// What is neither a file nor a link is none the view renamed, whatever its inode.
	if err := syscall.Mkfifo(filepath.Join(mount, "media", "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	pipe := &Op{ID: 8, Disk: "t1", Kind: catalog.OpRename, Path: "pipe", Path2: "c", FileKey: keyAt(t, mount, "media/pipe")}
	if seen, _, err := d.seenRenamed([]string{"media", "pipe"}, pipe, &renamedCopy{KnownCopy: &catalog.KnownCopy{}}); err != nil || seen != SeenOther {
		t.Errorf("a pipe is seen %q, %v", seen, err)
	}
	if to, err := os.Readlink(filepath.Join(mount, "media", "b")); err != nil || to != "elsewhere" || !absent(mount, "Atoll/tmp/7.part") {
		t.Errorf("the new name leads to %q, %v", to, err)
	}
}

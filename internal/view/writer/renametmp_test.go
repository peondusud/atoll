package writer

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/ops"
)

// A file's rename through Atoll's own view on a disk ntfs-3g or lowntfs-3g mounts, whose driver has no
// RENAME_NOREPLACE, runs under an operation of ops of its own, the file's old name going through <workdir>/tmp/ at
// that operation's name, as that of a rename of Atoll's own does (specs.md §17.1, §21.2; the maintainer, 2026-12-10;
// migration 0035). It was a link, a look at the old name, then an unlink of it: a file a program saved at that name
// between the two was removed, in silence, the rename done.

// asNTFS3G has the view hold a disk as ntfs-3g mounts it: its mount of the type fuseblk, which the handle reads when it
// is opened, and renameat2 refusing its flag there. more, when given, sees each call first and may fail it.
func (b *bench) asNTFS3G(disk string, more func(call, name string) error) {
	b.t.Helper()
	b.machine.fsType[b.mount[disk]] = "fuseblk"
	b.reopen(disk)
	b.machine.setFail(b.mount[disk], func(call, name string) error {
		if more != nil {
			if err := more(call, name); err != nil {
				return err
			}
		}
		if call == "rename" {
			return syscall.EINVAL
		}
		return nil
	})
}

// lettingGo gives a hook that runs fire once, right before the first call that takes the name away from the file the
// rename moved: the unlink of that name, or the rename of it into tmp/.
func lettingGo(name string, fire func()) func(call, at string) error {
	linked, done := false, false
	return func(call, at string) error {
		switch {
		case call == "link":
			linked = true
		case linked && !done && (call == "unlink" && at == name || call == "plainrename" && strings.HasSuffix(at, ".part")):
			done = true
			fire()
		}
		return nil
	}
}

// renameOps gives the operations of ops of the kind rename, as "disk:state", and how many rows of the view name one.
func (b *bench) renameOps() (ops []string, named int) {
	b.t.Helper()
	rows, err := b.w.db.QueryContext(b.t.Context(), "SELECT disk_id || ':' || state FROM ops WHERE kind = 'rename' ORDER BY id")
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			b.t.Fatal(err)
		}
		ops = append(ops, s)
	}
	if err := rows.Err(); err != nil {
		b.t.Fatal(err)
	}
	return ops, b.count("SELECT count(*) FROM view_ops v JOIN ops o ON o.id = v.rename_op_id")
}

// ntfs3gBench gives a bench whose Films/a.mkv the view presents from t2, an NTFS disk.
func ntfs3gBench(t *testing.T) *bench {
	t.Helper()
	b := newBench(t, "ntfs")
	if n := b.lookup("Films/a.mkv"); n == nil || n.Disk != "t2" {
		t.Fatalf("the original: %+v", n)
	}
	return b
}

// A file a program saves at the old name, around the view, right before that name goes, stays at it: the rename is
// done, the file at its new name, nothing in tmp/, and no event. On a driver that has the flag, the rename is one
// call and names no operation of ops.
func TestAFileSavedAsTheViewRenamesOnNTFS3GStays(t *testing.T) {
	const saved = "a film saved at the old name"
	b := ntfs3gBench(t)
	fired := false
	b.asNTFS3G("t2", lettingGo("a.mkv", func() { fired = true; b.saveOn("t2", "Films/a.mkv", saved) }))
	if err := b.w.Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, root); err != nil {
		t.Fatalf("the rename: %v", err)
	}
	if !fired {
		t.Fatal("no call took the old name away")
	}
	if got := b.on("t2", "Films/a.mkv"); got != saved {
		t.Errorf("the old name holds %q, want the file saved there", got)
	}
	if got := b.on("t2", "Films/b.mkv"); got != "from t2" {
		t.Errorf("the new name holds %q", got)
	}
	if got := b.inTmp("t2"); len(got) != 0 {
		t.Errorf("tmp/ of t2 holds %v", got)
	}
	if ops, named := b.renameOps(); !slices.Equal(ops, []string{"t2:done"}) || named != 1 {
		t.Errorf("the rename's operations: %v, %d named by the view's journal", ops, named)
	}
	if got := b.viewStates("rename"); !slices.Equal(got, []string{"done"}) {
		t.Errorf("the view's journal: %v", got)
	}
	if n := b.count("SELECT count(*) FROM events"); n != 0 {
		t.Errorf("%d events for a rename through the view", n)
	}

	// With the flag: one call, no operation of ops.
	e := newBench(t, "ntfs")
	if err := e.w.Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, root); err != nil {
		t.Fatal(err)
	}
	if ops, named := e.renameOps(); len(ops) != 0 || named != 0 {
		t.Errorf("with the flag, the rename's operations: %v, %d named", ops, named)
	}
	if got := e.viewStates("rename"); !slices.Equal(got, []string{"done"}) || e.on("t2", "Films/b.mkv") != "from t2" {
		t.Errorf("with the flag: journal %v, the new name %q", got, e.on("t2", "Films/b.mkv"))
	}

	// With the flag, a rename refused is undone as it failed: one call moved nothing, so nothing is settled after it,
	// and no folder is synced for it.
	f := newBench(t, "ntfs")
	refusedOnce := false
	var after []string
	f.machine.setFail(f.mount["t2"], func(call, name string) error {
		switch {
		case call == "rename" && !refusedOnce:
			refusedOnce = true
			return syscall.EPERM
		case refusedOnce && strings.HasPrefix(call, "sync"):
			after = append(after, call+" "+name)
		}
		return nil
	})
	if err := f.w.Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, root); !errors.Is(err, syscall.EPERM) || !refusedOnce || len(after) != 0 {
		t.Errorf("with the flag, a rename refused: %v, refused %v, then the syncs %q", err, refusedOnce, after)
	}
	if got := f.viewStates("rename"); !slices.Equal(got, []string{"undone"}) || f.on("t2", "Films/a.mkv") != "from t2" || f.on("t2", "Films/b.mkv") != "absent" {
		t.Errorf("with the flag, a rename refused: journal %v, the old name %q, the new %q", got, f.on("t2", "Films/a.mkv"), f.on("t2", "Films/b.mkv"))
	}
}

// Whatever call fails as such a rename runs, with a file saved at the old name as that name goes, the view's next
// start leaves the file renamed at exactly one of its names, the one its journal says, the file saved at the old
// name, nothing planned and nothing in tmp/.
func TestAViewsRenameOnNTFS3GStoppedAtEachCallIsResolved(t *testing.T) {
	const saved = "a film saved at the old name"
	run := func(at int) (b *bench, calls int, fired bool, err error) {
		b = ntfs3gBench(t)
		hook := lettingGo("a.mkv", func() { fired = true; b.saveOn("t2", "Films/a.mkv", saved) })
		b.asNTFS3G("t2", func(call, name string) error {
			if err := hook(call, name); err != nil {
				return err
			}
			if calls++; calls == at {
				return syscall.EIO
			}
			return nil
		})
		err = b.w.Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, root)
		return b, calls, fired, err
	}
	_, calls, fired, err := run(0)
	if err != nil || !fired || calls < 8 {
		t.Fatalf("the rename made %d calls, a file saved: %v, %v", calls, fired, err)
	}
	for at := 1; at <= calls; at++ {
		b, _, fired, err := run(at)
		// A disk that cannot be relied on resolves nothing at once: what was journaled stays planned for the reprise.
		if lost := errors.Is(err, ops.ErrDiskLost); lost && len(b.viewStates("rename")) == 1 && !slices.Equal(b.viewStates("rename"), []string{"planned"}) {
			t.Errorf("call %d of %d failing: the disk lost, the journal says %v before any reprise", at, calls, b.viewStates("rename"))
		}
		b.asNTFS3G("t2", nil)
		if err := b.w.Reprise(t.Context()); err != nil {
			t.Fatalf("call %d of %d failing: the reprise: %v", at, calls, err)
		}
		atOld, atNew := b.on("t2", "Films/a.mkv"), b.on("t2", "Films/b.mkv")
		states := b.viewStates("rename")
		ops, named := b.renameOps()
		switch {
		case len(states) == 0 && len(ops) == 0:
			// Failed before its journal: nothing ran.
			if atOld != "from t2" || atNew != "absent" {
				t.Errorf("call %d of %d failing: nothing journaled, the old name %q, the new %q", at, calls, atOld, atNew)
			}
			continue
		case len(states) != 1 || len(ops) != 1 || named != 1:
			t.Errorf("call %d of %d failing: the journal %v, the operations %v, %d named", at, calls, states, ops, named)
			continue
		}
		moved := atNew == "from t2"
		if want := map[bool]string{true: "done", false: "undone"}[moved]; states[0] != want || ops[0] != "t2:"+want {
			t.Errorf("call %d of %d failing: the journal says %v and %v, the new name holding %q", at, calls, states, ops, atNew)
		}
		if moved == (atOld == "from t2") || !moved && atNew != "absent" {
			t.Errorf("call %d of %d failing: the old name holds %q, the new %q", at, calls, atOld, atNew)
		}
		if fired && atOld != saved {
			t.Errorf("call %d of %d failing: the old name holds %q, want the file saved there", at, calls, atOld)
		}
		if got := b.inTmp("t2"); len(got) != 0 {
			t.Errorf("call %d of %d failing: tmp/ of t2 holds %v", at, calls, got)
		}
		if b.planned() != 0 {
			t.Errorf("call %d of %d failing: %d operations left planned", at, calls, b.planned())
		}
	}
}

// A rename refused once it began, by a file another program put at the new name since the view's check, is resolved at
// once: nothing moved, nothing in tmp/, the rename and its operation undone, the caller told.
func TestAViewsRenameOnNTFS3GRefusedIsUndoneAtOnce(t *testing.T) {
	b := ntfs3gBench(t)
	put := false
	b.asNTFS3G("t2", func(call, _ string) error {
		if call == "link" && !put {
			put = true
			mustWrite(t, filepath.Join(b.mount["t2"], "media", "Films", "b.mkv"), "another film")
		}
		return nil
	})
	err := b.w.Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, root)
	if err == nil || !put {
		t.Fatalf("the rename onto a name taken since its check: %v, a file put: %v", err, put)
	}
	if b.on("t2", "Films/a.mkv") != "from t2" || b.on("t2", "Films/b.mkv") != "another film" {
		t.Errorf("the old name holds %q, the new %q", b.on("t2", "Films/a.mkv"), b.on("t2", "Films/b.mkv"))
	}
	if got := b.inTmp("t2"); len(got) != 0 {
		t.Errorf("tmp/ of t2 holds %v", got)
	}
	if ops, _ := b.renameOps(); !slices.Equal(ops, []string{"t2:undone"}) || !slices.Equal(b.viewStates("rename"), []string{"undone"}) {
		t.Errorf("the operations %v, the journal %v", ops, b.viewStates("rename"))
	}
}

// What the rename took from the old name that is not the file it renamed waits in tmp/ while yet another file holds
// that name: the rename is made, and answers so; its rows stay planned, for the view's reprise, which puts the file
// back once the name is free.
func TestWhatAViewsRenameTookOnNTFS3GWaitsForItsName(t *testing.T) {
	const saved, later = "a film saved at the old name", "a film saved there later"
	b := ntfs3gBench(t)
	taken := false
	hook := lettingGo("a.mkv", func() { taken = true; b.saveOn("t2", "Films/a.mkv", saved) })
	b.asNTFS3G("t2", func(call, name string) error {
		if taken && call == "link" && name == "a.mkv" {
			// The name is taken again right before what was taken goes back to it.
			mustWrite(t, filepath.Join(b.mount["t2"], "media", "Films", "a.mkv"), later)
		}
		return hook(call, name)
	})
	if err := b.w.Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, root); err != nil {
		t.Fatalf("the rename, made, whose old name waits: %v", err)
	}
	waits := func(when string) {
		t.Helper()
		if b.on("t2", "Films/b.mkv") != "from t2" || b.on("t2", "Films/a.mkv") != later {
			t.Fatalf("%s: the new name holds %q, the old %q", when, b.on("t2", "Films/b.mkv"), b.on("t2", "Films/a.mkv"))
		}
		if got := b.inTmp("t2"); len(got) != 1 || !strings.HasSuffix(got[0], ".part") {
			t.Fatalf("%s: tmp/ of t2 holds %v, want the file taken", when, got)
		}
		if ops, _ := b.renameOps(); !slices.Equal(ops, []string{"t2:planned"}) || !slices.Equal(b.viewStates("rename"), []string{"planned"}) {
			t.Fatalf("%s: the operations %v, the journal %v, want both planned", when, ops, b.viewStates("rename"))
		}
	}
	waits("after the rename")
	b.asNTFS3G("t2", nil)
	if err := b.w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	waits("after a reprise, the name still taken")
	if err := os.Remove(filepath.Join(b.mount["t2"], "media", "Films", "a.mkv")); err != nil {
		t.Fatal(err)
	}
	if err := b.w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	if b.on("t2", "Films/a.mkv") != saved || b.on("t2", "Films/b.mkv") != "from t2" || len(b.inTmp("t2")) != 0 {
		t.Errorf("once the name is free: the old name %q, the new %q, tmp/ %v", b.on("t2", "Films/a.mkv"), b.on("t2", "Films/b.mkv"), b.inTmp("t2"))
	}
	if ops, _ := b.renameOps(); !slices.Equal(ops, []string{"t2:done"}) || !slices.Equal(b.viewStates("rename"), []string{"done"}) {
		t.Errorf("once the name is free: the operations %v, the journal %v", ops, b.viewStates("rename"))
	}
}

// A replacement whose rename is made on such a disk runs that rename under an operation of ops too, beside the move to
// the trash of the copy it replaces: a file saved at the old name as it goes stays, when the view's next start makes
// the rename too; a replacement stopped once its name in tmp/ is linked is finished by that start, under the same
// operation; and one whose old name waits in tmp/ stays planned while the name is taken.
func TestAReplacementOnNTFS3GGoesThroughTmp(t *testing.T) {
	const saved = "a film saved at the old name"
	// Films/new.mkv, made through the view on t1, is replaced by Films/a.mkv, which the view presents from t2.
	replacing := func(t *testing.T) *bench {
		t.Helper()
		b := ntfs3gBench(t)
		b.create("Films/new.mkv", "new")
		if n := b.lookup("Films/new.mkv"); n == nil || n.Disk != "t1" {
			t.Fatalf("the file replaced: %+v", n)
		}
		return b
	}
	check := func(t *testing.T, b *bench, old string) {
		t.Helper()
		if b.on("t2", "Films/new.mkv") != "from t2" || b.on("t2", "Films/a.mkv") != old || b.on("t1", "Films/new.mkv") != "absent" {
			t.Errorf("t2 holds %q at the new name and %q at the old, t1 %q at the new", b.on("t2", "Films/new.mkv"), b.on("t2", "Films/a.mkv"), b.on("t1", "Films/new.mkv"))
		}
		if got := texts(b.trashed("t1")); !slices.Equal(got, []string{"new"}) {
			t.Errorf("the trash of t1 holds %v, want the copy replaced", got)
		}
		if got := b.inTmp("t2"); len(got) != 0 {
			t.Errorf("tmp/ of t2 holds %v", got)
		}
		state, disk, opDisk := b.replacement()
		if ops, named := b.renameOps(); state != "done" || disk != "t2" || opDisk != "t1" || !slices.Equal(ops, []string{"t2:done"}) || named != 1 {
			t.Errorf("the replacement %s on %s, its trash on %s, its rename's operations %v, %d named", state, disk, opDisk, ops, named)
		}
		if b.planned() != 0 {
			t.Errorf("%d operations left planned", b.planned())
		}
	}
	t.Run("a file saved as the old name goes", func(t *testing.T) {
		b := replacing(t)
		fired := false
		b.asNTFS3G("t2", lettingGo("a.mkv", func() { fired = true; b.saveOn("t2", "Films/a.mkv", saved) }))
		if err := b.w.Rename(t.Context(), "Films/a.mkv", "Films/new.mkv", false, root); err != nil || !fired {
			t.Fatalf("the replacement: %v, a file saved: %v", err, fired)
		}
		check(t, b, saved)
	})
	t.Run("stopped once its name in tmp/ is linked", func(t *testing.T) {
		b := replacing(t)
		b.asNTFS3G("t2", nil)
		if !b.stopAt("tmp-linked", func() { _ = b.w.Rename(t.Context(), "Films/a.mkv", "Films/new.mkv", false, root) }) {
			t.Fatal("the replacement never linked its name in tmp/")
		}
		if state, _, _ := b.replacement(); state != "planned" || len(b.inTmp("t2")) != 1 {
			t.Fatalf("stopped: the replacement %s, tmp/ of t2 %v", state, b.inTmp("t2"))
		}
		if err := b.w.Reprise(t.Context()); err != nil {
			t.Fatal(err)
		}
		check(t, b, "absent")
	})
	t.Run("its old name waiting in tmp/", func(t *testing.T) {
		b := replacing(t)
		taken := false
		hook := lettingGo("a.mkv", func() { taken = true; b.saveOn("t2", "Films/a.mkv", saved) })
		b.asNTFS3G("t2", func(call, name string) error {
			if taken && call == "link" && name == "a.mkv" {
				mustWrite(t, filepath.Join(b.mount["t2"], "media", "Films", "a.mkv"), "later")
			}
			return hook(call, name)
		})
		if err := b.w.Rename(t.Context(), "Films/a.mkv", "Films/new.mkv", false, root); err != nil {
			t.Fatalf("the replacement, made, whose old name waits: %v", err)
		}
		if state, _, _ := b.replacement(); state != "planned" || b.on("t2", "Films/new.mkv") != "from t2" || len(b.inTmp("t2")) != 1 {
			t.Fatalf("the replacement %s, the new name %q, tmp/ %v", state, b.on("t2", "Films/new.mkv"), b.inTmp("t2"))
		}
		// A start while the name is still taken ends nothing: the file that waits would stay in tmp/ for good.
		b.asNTFS3G("t2", nil)
		_ = b.w.Reprise(t.Context())
		if state, _, _ := b.replacement(); state != "planned" || len(b.inTmp("t2")) != 1 || b.on("t2", "Films/a.mkv") != "later" {
			t.Fatalf("a start with the name still taken: the replacement %s, tmp/ %v, the old name %q", state, b.inTmp("t2"), b.on("t2", "Films/a.mkv"))
		}
		if err := os.Remove(filepath.Join(b.mount["t2"], "media", "Films", "a.mkv")); err != nil {
			t.Fatal(err)
		}
		if err := b.w.Reprise(t.Context()); err != nil {
			t.Fatal(err)
		}
		check(t, b, saved)
	})
	t.Run("made by the next start, a file saved as the old name goes", func(t *testing.T) {
		b := replacing(t)
		refused := false
		b.asNTFS3G("t2", func(call, _ string) error {
			if call == "link" && !refused {
				refused = true
				return syscall.EIO
			}
			return nil
		})
		if err := b.w.Rename(t.Context(), "Films/a.mkv", "Films/new.mkv", false, root); !errors.Is(err, ops.ErrDiskLost) || !refused {
			t.Fatalf("the replacement whose rename its disk refuses: %v, refused %v", err, refused)
		}
		if state, _, _ := b.replacement(); state != "planned" || b.on("t2", "Films/a.mkv") != "from t2" || !slices.Equal(texts(b.trashed("t1")), []string{"new"}) {
			t.Fatalf("the replacement %s, the old name %q, the trash of t1 %v", state, b.on("t2", "Films/a.mkv"), texts(b.trashed("t1")))
		}
		fired := false
		b.asNTFS3G("t2", lettingGo("a.mkv", func() { fired = true; b.saveOn("t2", "Films/a.mkv", saved) }))
		if err := b.w.Reprise(t.Context()); err != nil || !fired {
			t.Fatalf("the next start: %v, a file saved: %v", err, fired)
		}
		check(t, b, saved)
	})
}

// A call that fails as such a rename runs, on a disk that is still there, leaves nothing to a reprise: the rename is
// resolved at once, the file at exactly one of its names, the one its journal and the caller are told, and nothing in
// tmp/ nor planned. A failure that says the disk cannot be relied on, a sync's, resolves nothing, as with the disk lost
// right after any failure: the rows stay planned for the reprise, and the caller is told of the disk. What cannot be
// resolved on a disk that is there stays planned too, the caller told the first failure unless the rename is made.
func TestAViewsRenameOnNTFS3GThatFailsIsResolvedAtOnce(t *testing.T) {
	const (
		alone   = iota // the one failure
		lost           // every call after it fails as a disk that left does
		refused        // nothing in tmp/ can be looked at after it, on a disk that is there
	)
	var failed string // the call that failed in the last run
	run := func(at, then int) (b *bench, calls int, err error) {
		b = ntfs3gBench(t)
		b.asNTFS3G("t2", func(call, name string) error {
			calls++
			switch {
			case calls == at:
				failed = call
				return syscall.EPERM
			case then == lost && at > 0 && calls > at:
				return syscall.EIO
			case then == refused && at > 0 && calls > at && call == "stat" && strings.HasSuffix(name, ".part"):
				return syscall.EACCES
			}
			return nil
		})
		err = b.w.Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, root)
		return b, calls, err
	}
	_, calls, err := run(0, alone)
	if err != nil || calls < 8 {
		t.Fatalf("the rename made %d calls, %v", calls, err)
	}
	resolved, left, waits, unresolved := 0, 0, 0, 0
	for at := 1; at <= calls; at++ {
		b, _, err := run(at, alone)
		atOld, atNew := b.on("t2", "Films/a.mkv"), b.on("t2", "Films/b.mkv")
		states := b.viewStates("rename")
		rows, _ := b.renameOps()
		moved := atNew == "from t2"
		if strings.HasPrefix(failed, "sync") && len(states) == 1 && !errors.Is(err, ops.ErrDiskLost) {
			t.Errorf("call %d of %d, a %s, failing: the caller told %v, the journal says %v: a sync that fails says the disk cannot be relied on, and nothing is resolved on it",
				at, calls, failed, err, states)
		}
		if errors.Is(err, ops.ErrDiskLost) {
			// Nothing resolved: both rows wait for the reprise, and the file is at one of its names at least.
			if !slices.Equal(states, []string{"planned"}) || !slices.Equal(rows, []string{"t2:planned"}) || !moved && atOld != "from t2" {
				t.Errorf("call %d of %d failing, the disk not relied on: the journal says %v and %v, the old name holds %q, the new %q", at, calls, states, rows, atOld, atNew)
			}
			waits++
			continue
		}
		if moved == (atOld == "from t2") || moved != (err == nil) {
			t.Errorf("call %d of %d failing: the old name holds %q, the new %q, the caller told %v", at, calls, atOld, atNew, err)
		}
		if want := map[bool]string{true: "done", false: "undone"}[moved]; len(states) > 1 || len(states) == 1 && (states[0] != want || !slices.Equal(rows, []string{"t2:" + want})) {
			t.Errorf("call %d of %d failing: the journal says %v and %v, the new name holding %q", at, calls, states, rows, atNew)
		}
		if got := b.inTmp("t2"); len(got) != 0 || b.planned() != 0 {
			t.Errorf("call %d of %d failing: tmp/ of t2 holds %v, %d operations planned", at, calls, got, b.planned())
		}
		if len(states) == 1 && err != nil {
			resolved++
		}
		first := err
		// The same failure, the disk lost right after it.
		b, _, err = run(at, lost)
		if states := b.viewStates("rename"); len(states) == 1 && err != nil {
			rows, _ := b.renameOps()
			if !errors.Is(err, ops.ErrDiskLost) || states[0] != "planned" || !slices.Equal(rows, []string{"t2:planned"}) {
				t.Errorf("call %d of %d failing, the disk then lost: the caller told %v, the journal %v and %v", at, calls, err, states, rows)
			}
			left++
		}
		// The same failure, and what it left cannot be resolved, no look in tmp/ answering on a disk that is there: the
		// rows stay planned, and the caller is answered by what the new name holds: success when it holds the file, and
		// otherwise the rename's own error, the one it was told alone, not what kept it from being resolved.
		b, _, err = run(at, refused)
		if states := b.viewStates("rename"); slices.Equal(states, []string{"planned"}) && !errors.Is(err, ops.ErrDiskLost) {
			moved := b.on("t2", "Films/b.mkv") == "from t2"
			if moved != (err == nil) || !moved && first != nil && !errors.Is(err, syscall.EPERM) {
				t.Errorf("call %d of %d failing, then no look in tmp/: the new name holds the file %v, the caller told %v, and alone %v", at, calls, moved, err, first)
			}
			if !moved && first != nil {
				unresolved++
			}
		}
	}
	if resolved == 0 || left == 0 || waits == 0 || unresolved == 0 {
		t.Errorf("%d failures resolved at once, %d left planned of a disk lost, %d of a disk not relied on, %d not resolved and not made: the cases never ran",
			resolved, left, waits, unresolved)
	}
}

package ops

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// The reprise of a folder made like another, of extended attributes given, of a disk's operations among others', of a
// name that disagrees with its file's record and of a purge of chunks; what the names left of a file record (specs.md
// §16.1, §17.1, §17.2, §17.4).

// A folder made below the root like another, its inode journaled, then stopped before it took that one's mode and
// owner, takes them at the reprise, while it holds nothing, and is recorded as it is then: a private folder of someone's
// stays private on this disk (specs.md §17.2, §17.4).
func TestTheRepriseGivesAFolderTheModeOfTheOneItStandsFor(t *testing.T) {
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)
	p := newPool(t, func(mount string) {
		put(t, mount, "media/Films/a", "film")
		if err := os.Mkdir(filepath.Join(mount, "media", "Model"), 0o700); err != nil {
			t.Fatal(err)
		}
	})
	model := statAt(t, p.mount, "media/Model")
	like := LikeOf(&model)
	if like.Mode != int64(model.Mode) || like.UID == nil || *like.UID != int64(model.Uid) || like.GID == nil || *like.GID != int64(model.Gid) {
		t.Fatalf("what a folder like it takes: %+v", like)
	}
	op, err := catalog.BeginMkdir(t.Context(), p.db, "t1", "Films/New", like, repriseNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(p.mount, "media", "Films", "New"), 0o755); err != nil {
		t.Fatal(err)
	}
	made := statAt(t, p.mount, "media/Films/New")
	if err := catalog.SetCreateKey(t.Context(), p.db, op, keyOf(&made)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.recover(); err != nil || p.opState(op.ID) != "done" {
		t.Fatalf("%v, the operation %s", err, p.opState(op.ID))
	}
	st := statAt(t, p.mount, "media/Films/New")
	if st.Mode != model.Mode || st.Uid != model.Uid || st.Gid != model.Gid {
		t.Errorf("the folder is %o, %d:%d, where the one it stands for is %o, %d:%d", st.Mode, st.Uid, st.Gid, model.Mode, model.Uid, model.Gid)
	}
	if p.count("SELECT count(*) FROM entries WHERE lpath = CAST('Films/New' AS BLOB) AND kind = 'dir' AND mode = ?", int64(st.Mode)) != 1 {
		t.Error("the folder is not recorded as it is")
	}
}

// Extended attributes given to a copy that a stop left unrecorded: nothing says which reached it, so the operation is
// undone, for the pass to compare them again; with an op-undone event when the copy is no longer the one its row says
// (specs.md §17.2).
func TestTheRepriseOfExtendedAttributesGiven(t *testing.T) {
	for _, edited := range []bool{false, true} {
		p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", "film") })
		row := p.copyRow("Films/a")
		op, err := catalog.BeginXattr(t.Context(), p.db, "t1", "Films/a", row.FileKey.String, repriseNow)
		if err != nil {
			t.Fatal(err)
		}
		if edited {
			writeInPlace(t, filepath.Join(p.mount, "media", "Films", "a"), "a longer film")
		}
		if _, err := p.recover(); err != nil || p.opState(op.ID) != "undone" {
			t.Fatalf("edited %v: %v, the operation %s", edited, err, p.opState(op.ID))
		}
		warned := p.count("SELECT count(*) FROM events WHERE kind = 'op-undone' AND json_extract(data, '$.op') = ?", op.ID) == 1
		if warned != edited {
			t.Errorf("edited %v: warned %v", edited, warned)
		}
	}
}

// The reprise of a disk resolves its own operations alone, wherever another disk's come in the list it is given.
func TestTheRepriseOfADiskLeavesAnothersOperations(t *testing.T) {
	p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", "film") })
	op := p.beginTrash("Films/a", p.copyRow("Films/a"))
	other := Op{ID: op.ID + 100, Disk: "t2", Kind: catalog.OpTrash, Path: "Films/a", Path2: "2026-01-01/101/Films/a", FileKey: op.FileKey}
	if _, err := p.disk(nil).Recover(t.Context(), p.db, []Op{other, *op}, repriseNow, retention); err != nil || p.opState(op.ID) != "undone" {
		t.Errorf("%v, the operation %s", err, p.opState(op.ID))
	}
}

// A name a reprise drops that its driver answers with ENOENT while a look still finds it, as ntfs3 does once a device
// failed between the syncs of a move's two folders, is a name and its file's record that disagree: the operation stays
// planned, counted, for a repair of the volume to settle (specs.md §17.2).
func TestARepriseCountsTheNamesThatDisagree(t *testing.T) {
	p := newPool(t, func(mount string) {
		put(t, mount, "media/Films/a", "film")
		put(t, mount, "media/Films/other", "x")
	})
	row := p.copyRow("Films/a")
	op := p.beginTrash("Films/a", row)
	if _, err := p.disk((&killedBefore{after: "link", call: "unlink", driver: asNTFS3G}).fail).ToTrash(op, row); !errors.Is(err, errKilled) {
		t.Fatalf("not killed with both names: %v", err)
	}
	planned, err := catalog.PlannedOps(t.Context(), p.db)
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.disk(func(call, name string) error {
		if call == "unlink" && name == "a" {
			return syscall.ENOENT
		}
		return nil
	}).Recover(t.Context(), p.db, planned, repriseNow, retention)
	if !errors.Is(err, ErrNamesDisagree) || out.Disagree != 1 || p.opState(op.ID) != "planned" {
		t.Errorf("%v, %d disagree, the operation %s", err, out.Disagree, p.opState(op.ID))
	}
	if !holding(p.mount, "media/Films/a", "film") || !holding(p.mount, "Atoll/trash/2026-01-01/1/Films/a", "film") {
		t.Error("a name went")
	}
}

// A purge of the chunks a repair left in the trash, which nobody else writes, goes on at the reprise and ends, whatever
// it removed before: the chunks gone, the entry with them (specs.md §16.1, §17).
func TestTheRepriseOfAPurgeOfChunks(t *testing.T) {
	p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", "film") })
	repair, _ := p.rotted([]byte("fi1m"), []int64{0})
	d := p.disk(nil)
	st := statAt(t, p.mount, "media/Films/a")
	if err := d.SaveChunk(repair, 0, []byte("fi1m"), &st); err != nil {
		t.Fatal(err)
	}
	if err := d.LeaveRepair(t.Context(), p.db, repair, repriseNow); err != nil {
		t.Fatal(err)
	}
	entry, ok, err := catalog.TrashEntryOfOp(t.Context(), p.db, "Films/a", repair.ID)
	if err != nil || !ok {
		t.Fatalf("no entry: %v", err)
	}
	op, err := catalog.BeginFromTrash(t.Context(), p.db, catalog.OpUnlink, &entry, repriseNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.recover(); err != nil || p.opState(op.ID) != "done" {
		t.Fatalf("%v, the operation %s", err, p.opState(op.ID))
	}
	if !absent(p.mount, "Atoll/trash/"+entry.TrashPath) || p.count("SELECT count(*) FROM trash") != 0 {
		t.Error("the chunks, or their entry, stay")
	}
}

// What the names of a file that stay record once one goes comes from the first of them still there, past those gone.
func TestTheNamesLeftOfAFileAreLookedForPastThoseGone(t *testing.T) {
	p := newPool(t, func(mount string) {
		put(t, mount, "media/Films/a", "film")
		link(t, mount, "media/Films/a", "media/Films/b")
	})
	key := keyAt(t, p.mount, "media/Films/a")
	if err := os.Remove(filepath.Join(p.mount, "media", "Films", "a")); err != nil {
		t.Fatal(err)
	}
	links, err := p.disk(nil).LinksLeft(t.Context(), p.db, key, sql.NullInt64{})
	st := statAt(t, p.mount, "media/Films/b")
	if err != nil || links == nil || links.Nlink != 1 || links.CtimeNS != TimeOf(st.Ctime).Int64 {
		t.Errorf("%+v, %v", links, err)
	}
}

// The undoing of a rename touches nothing of the trash, whatever its target reads as there: its second path is a
// logical path, and the folders of the trash are for the operations that move to it (specs.md §17.1).
func TestTheUndoingOfARenameLeavesTheTrash(t *testing.T) {
	p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", "film") })
	if err := os.MkdirAll(filepath.Join(p.mount, "Atoll", "trash", "2026-01-01", "9"), 0o700); err != nil {
		t.Fatal(err)
	}
	op, err := catalog.BeginRename(t.Context(), p.db, "t1", "Films/a", "2026-01-01/9/a", p.copyRow("Films/a").FileKey.String, repriseNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.disk(nil).Undo(t.Context(), p.db, op, false, repriseNow); err != nil || p.opState(op.ID) != "undone" {
		t.Fatalf("%v, the operation %s", err, p.opState(op.ID))
	}
	if absent(p.mount, "Atoll/trash/2026-01-01/9") {
		t.Error("a folder of the trash went")
	}
}

// A folder made below the root, its inode journaled, then gone and another made at its name before the reprise, is
// someone else's there: the operation is undone with a warning, and that folder is left as it is (specs.md §17.2,
// §17.4).
func TestTheRepriseOfAFolderMadeFindsAnother(t *testing.T) {
	p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", "film") })
	op, err := catalog.BeginMkdir(t.Context(), p.db, "t1", "Films/New", LikeOf(nil), repriseNow)
	if err != nil {
		t.Fatal(err)
	}
	full := filepath.Join(p.mount, "media", "Films", "New")
	if err := os.Mkdir(full, FolderMode); err != nil {
		t.Fatal(err)
	}
	made := statAt(t, p.mount, "media/Films/New")
	if err := catalog.SetCreateKey(t.Context(), p.db, op, keyOf(&made)); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(full, full+".was"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(full, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := p.recover(); err != nil || p.opState(op.ID) != "undone" {
		t.Fatalf("%v, the operation %s", err, p.opState(op.ID))
	}
	if got := p.count("SELECT count(*) FROM events WHERE kind = 'op-undone' AND json_extract(data, '$.op') = ?", op.ID); got != 1 {
		t.Errorf("%d warnings", got)
	}
	if got := statAt(t, p.mount, "media/Films/New").Mode & 0o777; got != 0o700 {
		t.Errorf("the other folder is %o", got)
	}
}

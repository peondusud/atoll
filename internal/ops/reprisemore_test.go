package ops

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// The reprise of a folder made like another, and of extended attributes given (specs.md §17.2, §17.4).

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

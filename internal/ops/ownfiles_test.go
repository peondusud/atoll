package ops

import (
	"maps"
	"strconv"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/watch"
)

// What a walk of Atoll's own folders finds of the inodes a walk of the root no longer found (specs.md §15.5, §21.2,
// invariant 11).

// What Atoll's own view sent to the trash for a deletion is a user's deletion, through the view, never an interrupted
// operation of Atoll's: a walk of the trash, which the journal cannot answer for once it holds something the journal
// does not name, leaves it out, at the top of its operation's folder as below it; what a move of Atoll's own goes on to
// be found, and so does a file below a folder that names no operation, whatever the view journaled without one, as a
// symlink it deleted, and one below a folder of chunks, whatever its number is in the journal: a disk that came with
// its work folder holds numbers of another catalog (specs.md §21.2).
func TestOwnFilesLeaveOutWhatTheViewDeleted(t *testing.T) {
	p := newPool(t, func(mount string) {
		put(t, mount, "media/a", "deleted at the top")
		put(t, mount, "media/Films/b", "deleted below")
		put(t, mount, "media/Films/c", "moved by Atoll")
	})
	d := p.disk(nil)
	keys := map[string]string{}
	deletions := map[string]int64{}
	for _, path := range []string{"a", "Films/b"} {
		row := p.copyRow(path)
		keys[path] = row.FileKey.String
		op, err := catalog.BeginViewTrash(t.Context(), p.db, &catalog.ViewOp{Kind: catalog.ViewUnlink, Disk: "t1", Path: path, FileKey: row.FileKey.String, AtNS: repriseNow},
			&catalog.TrashStart{Disk: "t1", Path: path, FileKey: row.FileKey.String, Size: row.Size, Reason: "deleted", NowNS: repriseNow,
				ExpiresNS: AddRetention(repriseNow, retention)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.ToTrash(op, row); err != nil {
			t.Fatal(err)
		}
		deletions[path] = op.ID
	}
	keys["Films/c"] = p.copyRow("Films/c").FileKey.String
	p.trashed("Films/c")
	if err := catalog.BeginViewOp(t.Context(), p.db, &catalog.ViewOp{Kind: catalog.ViewUnlink, Disk: "t1", Path: "a symlink", AtNS: repriseNow}); err != nil {
		t.Fatal(err)
	}
	// Something no operation of the journal names: the trash is walked.
	put(t, p.mount, "Atoll/trash/2026-01-01/notes/x", "a stranger")
	keys["notes"] = keyAt(t, p.mount, "Atoll/trash/2026-01-01/notes/x")
	// Chunks below the number of a deletion of the view: no deletion of the view's, which holds a file, never chunks.
	chunk := "Atoll/trash/2026-01-01/" + strconv.FormatInt(deletions["a"], 10) + ".chunks/Films/z/00000000"
	put(t, p.mount, chunk, "a chunk")
	keys["chunk"] = keyAt(t, p.mount, chunk)
	asked := map[string]bool{}
	for _, key := range keys {
		asked[key] = true
	}
	out, err := d.OwnFiles(t.Context(), p.db, asked, watch.Unbounded)
	if err != nil {
		t.Fatal(err)
	}
	if len(out[keys["a"]]) != 0 || len(out[keys["Films/b"]]) != 0 || len(out[keys["Films/c"]]) != 1 || len(out[keys["notes"]]) != 1 {
		t.Errorf("found %d, %d, %d and %d", len(out[keys["a"]]), len(out[keys["Films/b"]]), len(out[keys["Films/c"]]), len(out[keys["notes"]]))
	}
	if deletions["a"] == 0 || len(out[keys["chunk"]]) != 1 {
		t.Errorf("the chunk below the number %d of a deletion of the view: found %d times, want 1", deletions["a"], len(out[keys["chunk"]]))
	}
}

// A walk of tmp/ finds each inode asked for, whatever comes before it that is not asked for: the folder is listed in the
// order its disk gives, so each part in turn is the one not asked for.
func TestOwnFilesWalkPastWhatIsNotAsked(t *testing.T) {
	p := newPool(t, nil)
	parts := []string{"3.part", "4.part", "5.part"}
	keys := map[string]string{}
	for _, name := range parts {
		put(t, p.mount, "Atoll/tmp/"+name, name)
		keys[name] = keyAt(t, p.mount, "Atoll/tmp/"+name)
	}
	d := p.disk(nil)
	for _, left := range parts {
		asked := map[string]bool{}
		for name, key := range keys {
			asked[key] = name != left
		}
		maps.DeleteFunc(asked, func(_ string, ask bool) bool { return !ask })
		out, err := d.OwnFiles(t.Context(), p.db, asked, watch.Unbounded)
		if err != nil {
			t.Fatal(err)
		}
		for name, key := range keys {
			if found := len(out[key]); found != map[bool]int{true: 0, false: 1}[name == left] {
				t.Errorf("%s left out: %s found %d times", left, name, found)
			}
		}
	}
}

// A folder of the trash whose id is past those a name moves the counter to, and which a rebuild listed again under an
// id the catalog gave, is one the journal answers for, by its place: nothing is walked there, as below the folder of an
// operation of its own id. One that no entry lists is not, and the trash is walked (specs.md §9, §15.5; the review of
// 2026-12-09 of scrutineer's fixes, its finding 1).
func TestOwnFilesKnowAFolderARebuildListedUnderAnotherID(t *testing.T) {
	p := newPool(t, nil)
	folder := "2025-12-31/" + strconv.FormatInt(catalog.MaxID, 10)
	put(t, p.mount, "Atoll/trash/"+folder+"/Films/x", "newer")
	entry := catalog.FoundTrash{OpID: catalog.MaxID, Path: "Films/x", TrashPath: folder + "/Films/x", Size: 5,
		FileKey: keyAt(t, p.mount, "Atoll/trash/"+folder+"/Films/x"), DeletedNS: repriseNow, ExpiresNS: AddRetention(repriseNow, retention)}
	if _, err := catalog.ListTrashRenumbered(t.Context(), p.db, []catalog.RenumberedTrash{{Disk: "t1", FoundTrash: entry}}); err != nil {
		t.Fatal(err)
	}
	put(t, p.mount, "Atoll/trash/"+folder+"/Films/beside", "beside")
	beside := keyAt(t, p.mount, "Atoll/trash/"+folder+"/Films/beside")
	d := p.disk(nil)
	if out, err := d.OwnFiles(t.Context(), p.db, map[string]bool{beside: true}, watch.Unbounded); err != nil || len(out[beside]) != 0 {
		t.Errorf("beside an entry listed under another id: %+v, %v", out, err)
	}
	stranger := "Atoll/trash/2025-12-31/" + strconv.FormatInt(catalog.MaxNamedID+1, 10) + "/Films/y"
	put(t, p.mount, stranger, "stranger")
	key := keyAt(t, p.mount, stranger)
	if out, err := d.OwnFiles(t.Context(), p.db, map[string]bool{key: true}, watch.Unbounded); err != nil || len(out[key]) != 1 {
		t.Errorf("below a folder past them that no entry lists: %+v, %v", out, err)
	}
}

// The journal names where each operation put a file: what is no longer there, as the target of a rename undone, is
// passed for the next name, a move of it to the trash since (specs.md §15.5).
func TestOwnFilesLookPastAPlaceTheFileLeft(t *testing.T) {
	p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", "film") })
	key := p.copyRow("Films/a").FileKey.String
	rename, err := catalog.BeginRename(t.Context(), p.db, "t1", "Films/a", "Films/b", key, repriseNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Undo(t.Context(), p.db, rename, false, repriseNow); err != nil {
		t.Fatal(err)
	}
	p.trashed("Films/a")
	out, err := p.disk(nil).OwnFiles(t.Context(), p.db, map[string]bool{key: true}, watch.Unbounded)
	if err != nil || len(out[key]) != 1 {
		t.Errorf("%+v, %v", out, err)
	}
}

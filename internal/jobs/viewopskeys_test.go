package jobs

import (
	"strconv"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A folder's rename through the view made on t1 alone, whose new name a user then gives to a file on t1, a file the
// filesystem gives the inode the journal names for the folder (viewFolderMoves, missedOn; specs.md §21.2): no folder
// stands at the new name, and t2, which missed the rename, keeps its folder at the old name; the rename is taken in.
// The inode given again is written into the journal by hand, as a filesystem that reuses inodes would leave it.
func TestAFolderRenameOfTheViewWhoseNewNameAUserGaveAFileIsNotFollowed(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.mkdir(id, "Shows/D")
		b.write(id, "a.mkv", "a")
	}
	b.scan(true)
	b.now += 60_000_000_000
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call == "rename" && name == "E" {
			return syscall.EIO
		}
		return nil
	}
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	if err := b.viewOf().Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.fail[b.dirs["t2"]] = nil
	if !b.exists("t1", "media/Shows/E") || !b.exists("t2", "media/Shows/D") {
		t.Fatalf("the rename is not made on t1 alone: t1 %v, t2 %v", b.tree("t1", "media", 0), b.tree("t2", "media", 0))
	}
	b.remove("t1", "Shows/E")
	b.write("t1", "Shows/E", "a file")
	b.exec("UPDATE view_ops SET file_key = ? WHERE kind = 'rename'", strconv.FormatUint(b.inode("t1", "Shows/E"), 10))
	b.pass()
	if !b.exists("t2", "media/Shows/D") || b.exists("t2", "media/Shows/E") {
		t.Errorf("t2 followed a rename whose new name holds a file: %v", b.tree("t2", "media", 0))
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// A file's rename through the view is no folder's, whatever folder its new name holds (viewFolderMoves): the journal
// names a file's rename from Shows/D to Shows/E on t1 by the inode of the folder t1 holds at Shows/E, written by hand
// as a filesystem that reuses inodes would leave it, and t2's folder at Shows/D stays where it is.
func TestAFilesRenameOfTheViewIsNoFoldersRename(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.mkdir("t1", "Shows/E")
	b.write("t2", "Shows/D/x.mkv", "x")
	b.scan(true)
	b.now += 60_000_000_000
	v := &catalog.ViewOp{Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", FileKey: strconv.FormatUint(b.inode("t1", "Shows/E"), 10), AtNS: b.now}
	if err := catalog.BeginViewOp(t.Context(), b.db, v); err != nil {
		t.Fatal(err)
	}
	if err := catalog.FinishViewOp(t.Context(), b.db, v, catalog.OpDone, false, b.now); err != nil {
		t.Fatal(err)
	}
	b.pass()
	if !b.exists("t2", "media/Shows/D/x.mkv") || b.exists("t2", "media/Shows/E") {
		t.Errorf("t2's folder followed a file's rename: %v", b.tree("t2", "media", 0))
	}
}

// A file's rename through the view is taken in by the pass that decides it, whatever the view journals at its names
// since that pass began: only a folder's rename waits for those (missedViewOps, underWay; specs.md §21.2). Films/a.mkv
// on t1 and t2, renamed through the view to Films/b.mkv; while the pass that decides it runs, the view journals another
// operation at Films/b.mkv, which the next pass takes in.
func TestAFilesRenameOfTheViewIsTakenInPastAnOperationJournaledSince(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Films/a.mkv", "the film")
	}
	b.scan(true)
	b.now += 60_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.at["decided"] = func() {
		b.exec("INSERT INTO view_ops(kind, disk_id, lpath, folder, state, at_ns) VALUES ('create', 't1', CAST('Films/b.mkv' AS BLOB), 0, 'done', ?)", b.now)
	}
	for range 3 {
		if b.at["decided"] == nil {
			break
		}
		b.pass()
		b.now += 31_000_000_000
	}
	if b.at["decided"] != nil {
		t.Fatal("no pass decided the rename")
	}
	if open := b.openViewOps(); len(open) != 1 || open[0].Kind != catalog.ViewCreate {
		t.Errorf("the open operations of the view: %+v", open)
	}
	if got := b.filesOf(); got != "Films/b.mkv" {
		t.Errorf("the catalog holds %s, not Films/b.mkv", got)
	}
}

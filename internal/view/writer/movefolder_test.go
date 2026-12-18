package writer

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/ops"
)

// A folder at a moved file's path on the disk it went to is never the copy the move placed there, though its inode,
// size and times were the ones given: a file is (targetHolds; specs.md §21.2, flaw 17).
func TestAFolderAtAMovedFilesPathIsNoCopyItPlaced(t *testing.T) {
	b := moveBench(t, "", 500, 400)
	if err := os.MkdirAll(filepath.Join(b.mount["t2"], "media", "Shows"), 0o755); err != nil {
		t.Fatal(err)
	}
	var st fsx.Stat
	if err := b.w.handles.Use("t2", func(d *ops.Disk) error {
		var err error
		st, _, err = d.StatRoot("Shows")
		return err //nolint:wrapcheck // a test
	}); err != nil {
		t.Fatal(err)
	}
	if st.Kind != fsx.KindDir || st.Ino == 0 {
		t.Fatalf("Shows: %+v", st)
	}
	if b.w.targetHolds(&catalog.ViewOp{Kind: catalog.ViewMove, Disk: "t2", Disk2: "t1", Path: "Shows"}, &st) {
		t.Error("a folder taken for the copy the move placed")
	}
}

// A move stopped with its create left planned, whose path on the disk it went to holds a folder by the time it starts
// again, the inode its create journaled now that folder's, is undone: the folder is no copy the move placed there
// (repriseMoveCreate; specs.md §21.2).
func TestAMoveWhosePlacedCopyIsNowAFolderIsUndone(t *testing.T) {
	b := moveBench(t, "", 500, 400)
	f := b.startNew()
	b.full("t1", "new.mkv", syscall.ENOSPC)
	if !b.stopAt("move-placed", func() { _, _ = f.WriteAt([]byte(second), int64(len(first))) }) {
		t.Fatal("no stop")
	}
	b.machine.setFail(b.mount["t1"], nil)
	at := filepath.Join(b.mount["t2"], "media", "Films", "new.mkv")
	if err := os.Remove(at); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(at, 0o755); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(at)
	if err != nil {
		t.Fatal(err)
	}
	ino := info.Sys().(*syscall.Stat_t).Ino
	b.exec(`UPDATE ops SET file_key = '` + strconv.FormatUint(ino, 10) + `' WHERE id = (SELECT op_id FROM view_ops WHERE kind = 'move')`)
	if err := b.w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := b.moves(); !slices.Equal(got, []string{"t1>t2:undone:create:undone"}) {
		t.Errorf("the moves: %v", got)
	}
}

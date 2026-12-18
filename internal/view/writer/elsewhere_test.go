package writer

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/ops"
)

// Flaw 106 of conformance/models/README.md, the maintainer's remedy of 2026-12-18, "elsewhere": something new the view
// makes at a name it presents nothing at goes to another disk when the one placement picks holds something there, as
// the copy of a file deleted through the view that waits for its pass, or a file no pass recorded yet; each try is
// undone, nothing made. A disk that holds something that is no folder at the name of a folder above it is left out
// alike. Only when every disk holds the name is the path taken, as before. A file's rename onto such a name on its own
// disk answers ErrNameLeftThere, EXDEV, and a hard link ErrCrossDisk, EXDEV too, neither the path taken, EEXIST.
func TestSomethingNewGoesWhereItsNameIsFree(t *testing.T) {
	b := newBenchWith(t, "ext4", "", 500, 400)
	left := func(disk, path, text string) {
		mustWrite(t, filepath.Join(b.mount[disk], "media", filepath.FromSlash(path)), text)
	}
	left("t1", "Films/b.mkv", "left on t1")
	f, _, err := b.w.Create(t.Context(), "Films/b.mkv", 0o644, root)
	if err != nil {
		t.Fatalf("a new file at a name t1 holds: %v", err)
	}
	_ = f.Close()
	if f.OnDisk() != "t2" || b.on("t1", "Films/b.mkv") != "left on t1" {
		t.Errorf("the new file is on %s, t1 holds %q", f.OnDisk(), b.on("t1", "Films/b.mkv"))
	}
	left("t1", "Films/c", "left on t1")
	if n, err := b.w.Mkdir(t.Context(), "Films/c", 0o755, root); err != nil || n.Disk != "t2" {
		t.Errorf("a new folder at a name t1 holds: %+v, %v", n, err)
	}
	left("t1", "Films/d", "left on t1")
	if n, err := b.w.Symlink(t.Context(), "Films/d", "a.mkv", root); err != nil || n.Disk != "t2" {
		t.Errorf("a new symbolic link at a name t1 holds: %+v, %v", n, err)
	}
	// The view presents Shows, a folder of t2's; t1 holds a file at its name.
	if err := os.MkdirAll(filepath.Join(b.mount["t2"], "media", "Shows"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := b.w.db.ExecContext(t.Context(), `INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by)
		VALUES (CAST('Shows' AS BLOB), 't2', 'dir', 493, 5, 'user')`); err != nil {
		t.Fatal(err)
	}
	left("t1", "Shows", "a file at a folder's name")
	if n, err := b.w.Mkdir(t.Context(), "Shows/E", 0o755, root); err != nil || n.Disk != "t2" {
		t.Errorf("below a folder whose name t1 holds a file at: %+v, %v", n, err)
	}
	left("t1", "Films/e.mkv", "left on t1")
	left("t2", "Films/e.mkv", "left on t2")
	if _, _, err := b.w.Create(t.Context(), "Films/e.mkv", 0o644, root); !errors.Is(err, ops.ErrPathTaken) {
		t.Errorf("a new file at a name every disk holds: %v, want the path taken", err)
	}
	if got := b.count("SELECT count(*) FROM view_ops WHERE state = 'undone' AND lpath = CAST('Films/e.mkv' AS BLOB)"); got != 2 {
		t.Errorf("%d tries undone at a name every disk holds, want one a disk", got)
	}
	if got := b.count("SELECT count(*) FROM view_ops WHERE state = 'undone'"); got != 6 {
		t.Errorf("%d tries undone in all, want 6", got)
	}

	// The view presents a.mkv from t2, its oldest copy; t2 holds a file at f.mkv the view does not present.
	left("t2", "Films/f.mkv", "left on t2")
	err = b.w.Rename(t.Context(), "Films/a.mkv", "Films/f.mkv", false, root)
	if !errors.Is(err, ErrNameLeftThere) || errors.Is(err, ops.ErrPathTaken) {
		t.Errorf("a rename onto a name its disk holds: %v, want %v alone", err, ErrNameLeftThere)
	}
	if b.on("t2", "Films/a.mkv") != "from t2" || b.on("t2", "Films/f.mkv") != "left on t2" {
		t.Errorf("the rename refused changed t2: a.mkv %q, f.mkv %q", b.on("t2", "Films/a.mkv"), b.on("t2", "Films/f.mkv"))
	}
	_, err = b.w.Link(t.Context(), "Films/a.mkv", "Films/f.mkv", root)
	if !errors.Is(err, ErrCrossDisk) || errors.Is(err, ops.ErrPathTaken) {
		t.Errorf("a hard link onto a name its disk holds: %v, want %v alone", err, ErrCrossDisk)
	}
	if _, err := os.Lstat(filepath.Join(b.mount["t1"], "media", "Films", "f.mkv")); err == nil {
		t.Error("the rename or the link went to t1")
	}
}

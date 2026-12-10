package ops

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/layout"
)

// A file already where the trash wants this one stays, and so does the copy: a move to the trash replaces nothing, and
// its failure is the disk's, neither a copy gone nor a disk lost (specs.md §17.1). No command reaches it by a folder
// that was there before it: such a folder is named by an id the catalog has not given, the sign of a catalog older
// than its disk, which is refused as the disk is opened (§9, the scenario prune-trash-taken). What is left is a file
// put there between that look and the move, which this stands for.
func TestAMoveToTheTrashWhosePlaceIsTaken(t *testing.T) {
	p := newPool(t, func(mount string) { put(t, mount, "media/Films/a", "film") })
	row := p.copyRow("Films/a")
	op := p.beginTrash("Films/a", row)
	taken := filepath.Join(p.mount, "Atoll", layout.TrashFolder, filepath.FromSlash(op.Path2))
	if err := os.MkdirAll(filepath.Dir(taken), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(taken, []byte("foreign"), 0o644); err != nil {
		t.Fatal(err)
	}
	moved, err := p.disk(nil).ToTrash(op, row)
	if err == nil || errors.Is(err, ErrGone) || errors.Is(err, ErrDiskLost) {
		t.Fatalf("moved %+v, error %v: want a failure that is neither the copy gone nor the disk lost", moved, err)
	}
	if got, err := os.ReadFile(taken); err != nil || string(got) != "foreign" {
		t.Errorf("the file that was there holds %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(p.mount, "media", "Films", "a")); err != nil {
		t.Errorf("the copy left its path: %v", err)
	}
}

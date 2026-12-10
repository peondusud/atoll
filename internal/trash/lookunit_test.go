package trash

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/watch"
)

// A folder at a copy's path is not the copy, whatever its numbers: a filesystem hands an inode out again, and a row
// that says the size, the times and the inode the folder has says nothing of a file (unchanged; specs.md §15.10).
func TestAFolderAtACopysPathIsNotTheCopy(t *testing.T) {
	b := newBench(t)
	full := filepath.Join(b.dirs["t3"], "media", "a")
	if err := os.Remove(full); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(full, 0o755); err != nil {
		t.Fatal(err)
	}
	st := statOf(t, full)
	found, err := watch.FileFrom("a", &st)
	if err != nil {
		t.Fatal(err)
	}
	row := &catalog.CopyRow{Disk: "t3"}
	row.Size.Int64, row.Size.Valid = found.Size, true
	row.MtimeNS.Int64, row.MtimeNS.Valid = found.MtimeNS, true
	row.CtimeNS.Int64, row.CtimeNS.Valid = found.CtimeNS, true
	row.FileKey.String, row.FileKey.Valid = found.FileKey, true
	if !watch.Unchanged(&found, &catalog.KnownCopy{Size: row.Size, MtimeNS: row.MtimeNS, CtimeNS: row.CtimeNS, FileKey: row.FileKey}) {
		t.Fatal("the row does not say the folder's numbers")
	}
	s := b.opened()
	if same, err := s.unchanged(t.Context(), "a", row); same || err != nil {
		t.Errorf("a folder read as the copy its row says: %v, %v", same, err)
	}
}

// An entry on a disk the session holds nothing of collides with no name: only the names of an NTFS disk collide, and
// nothing says that disk is one (collides; specs.md §15.7).
func TestAnEntryOnADiskTheSessionDoesNotHoldCollidesWithNothing(t *testing.T) {
	b := newBench(t)
	s := b.opened()
	if taken, err := s.collides(t.Context(), &catalog.TrashEntry{Disk: "t9", Path: "a"}); taken || err != nil {
		t.Errorf("an entry on a disk of no slot: %v, %v", taken, err)
	}
}

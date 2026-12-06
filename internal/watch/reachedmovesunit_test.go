package watch

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/disks"
)

// A folder renamed is read as renamed whatever new folders beside it no rename may be read from (moveFolders; specs.md
// §15.12): forty folders with no row, each at a name an operation left planned, say nothing, and hide nothing of D's
// rename to E. The walk's map gives them in any order, E's new name among them.
func TestFoldersAtPlannedNamesHideNoRename(t *testing.T) {
	b := newBench(t, "t1")
	b.write("t1", "D/x", "x")
	b.scan(Options{})
	media := filepath.Join(b.dirs["t1"], "media")
	if err := os.Rename(filepath.Join(media, "D"), filepath.Join(media, "E")); err != nil {
		t.Fatal(err)
	}
	var planned []string
	for i := range 40 {
		name := fmt.Sprintf("u%02d", i)
		if err := os.Mkdir(filepath.Join(media, name), 0o755); err != nil {
			t.Fatal(err)
		}
		planned = append(planned, name)
	}
	r, err := LookAtDisk(t.Context(), b.db, b.config, b, &b.config.Disks[0], disks.Verdict{State: disks.Online}, b.now, &Look{Planned: planned})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.FolderMoves, []FolderMove{{From: "D", To: "E"}}) {
		t.Errorf("folder moves: %+v", r.FolderMoves)
	}
}

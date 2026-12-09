package watch

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/disks"
)

// Flaw 54 of conformance/models/README.md, the maintainer's remedy of 2026-12-07, "put-off-waits": a walk that reads a
// folder's old name as waiting, a name of an operation left planned, puts its move off (waited-move) and reports it,
// from its old name to its new, so that a folder's rename of the view between those names waits for it; its clocks are
// left as they are, the debounce counted from the walk that finds the move. The next walk, the name no longer waiting,
// finds the move and reports none put off.
func TestAWalkReportsTheFolderMovesItPutsOff(t *testing.T) {
	b := newBench(t, "t1")
	b.write("t1", "d/x", "x")
	b.write("t1", "f/y", "y")
	b.scan(Options{})
	media := filepath.Join(b.dirs["t1"], "media")
	for _, names := range [][2]string{{"d", "e"}, {"f", "g"}} {
		if err := os.Rename(filepath.Join(media, names[0]), filepath.Join(media, names[1])); err != nil {
			t.Fatal(err)
		}
	}
	r, err := LookAtDisk(t.Context(), b.db, b.config, b, &b.config.Disks[0], disks.Verdict{State: disks.Online}, b.now, &Look{Planned: []string{"d"}, ViewPlanned: []string{"d"}, Write: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := []FolderMove{{From: "d", To: "e"}}; !slices.Equal(r.PutOff, want) {
		t.Errorf("moves put off: %+v, not %+v", r.PutOff, want)
	}
	if want := []FolderMove{{From: "f", To: "g"}}; !slices.Equal(r.FolderMoves, want) {
		t.Errorf("folder moves: %+v, not %+v", r.FolderMoves, want)
	}
	b.now += 10_000_000_000
	r, err = LookAtDisk(t.Context(), b.db, b.config, b, &b.config.Disks[0], disks.Verdict{State: disks.Online}, b.now, &Look{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.PutOff) != 0 {
		t.Errorf("moves put off once d no longer waits: %+v", r.PutOff)
	}
	if !slices.Contains(r.FolderMoves, FolderMove{From: "d", To: "e"}) {
		t.Errorf("folder moves once d no longer waits: %+v", r.FolderMoves)
	}
}

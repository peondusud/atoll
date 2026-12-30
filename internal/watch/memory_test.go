package watch

import (
	"database/sql"
	"testing"
	"unsafe"

	"github.com/peondusud/atoll/internal/catalog"
)

// What a plan of the whole pool remembers of each file is held for every file at once, beside the plan's own (solver's
// TestAPlanHoldsLittleForEachFile): a word more costs 1.5 MiB on 200,000 files, within the 200 MB of specs.md §26.
func TestASettleRemembersLittleOfEachFile(t *testing.T) {
	if size := unsafe.Sizeof(settled{}); size > 48 {
		t.Errorf("settled: %d bytes, for 48 at most", size)
	}
}

func TestAWalkRemembersAWordOfACopyBesideItsFile(t *testing.T) {
	var r Report
	if size := unsafe.Sizeof(r.Beside[0]); size > 8 {
		t.Errorf("%d bytes for each copy found at the path of a file, every one of a disk on a first pass, for 8 at most", size)
	}
}

// A plan remembers a file's update only when its row changed, and allocates nothing for one that did not: every file
// of every pass goes through it, and an update of 112 bytes for each was 22 MB at 200,000 files, of a pass with
// nothing to do (specs.md §26).
func TestRememberingAnUnchangedFileAllocatesNothing(t *testing.T) {
	row := catalog.FileRow{ID: 3, Size: 5, MtimeNS: 7, ReplicasTarget: 1, Mode: "immediate", State: "ok",
		Original: sql.NullString{String: "t1", Valid: true}}
	same := catalog.FileUpdate{ID: row.ID, Size: row.Size, MtimeNS: row.MtimeNS, ReplicasTarget: row.ReplicasTarget, Mode: row.Mode,
		State: row.State, Original: row.Original}
	var entry settled
	if allocs := testing.AllocsPerRun(100, func() { entry = remember(&row, same) }); allocs != 0 {
		t.Errorf("remembering a file whose row did not change allocated %v times", allocs)
	}
	if entry.update != nil || entry.id != row.ID || entry.state != row.State {
		t.Errorf("an unchanged file is remembered as %+v", entry)
	}

	changed := same
	changed.Size++
	entry = remember(&row, changed)
	if entry.update == nil || *entry.update != changed {
		t.Fatalf("a changed file is remembered with the update %+v, for %+v", entry.update, changed)
	}
	// Its own copy: what the plan keeps does not move with the caller's.
	changed.Size++
	if entry.update.Size != row.Size+1 {
		t.Errorf("the update remembered moved with the caller's: size %d", entry.update.Size)
	}
}

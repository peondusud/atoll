package jobs

import (
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/watch"
)

// Whether a folder renamed on t1 waits for t1's own copy of D/x.mkv below its old name, gone or moved for a minute,
// past deletes.debounce (ownWaits; specs.md §15.6, §15.12): a copy gone waits while the tripped guard holds t1's
// deletions, and only then; a copy moved never waits for the guard, which holds deletions alone.
func TestWhatAFolderRenamedWaitsForOfItsOwnDisk(t *testing.T) {
	for _, tc := range []struct {
		name    string
		verdict solver.CopyVerdict
		guard   bool
		want    bool
	}{
		{"a copy gone, the guard holding", solver.VerdictGone, true, true},
		{"a copy gone, no guard", solver.VerdictGone, false, false},
		{"a copy moved, the guard holding", solver.VerdictMoved, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "D/x.mkv", "x")
			}
			b.scan(true)
			id := b.fileID("D/x.mkv")
			b.exec("UPDATE copies SET gone_ns = ?, gone_kind = ? WHERE file_id = ? AND disk_id = 't1'", b.now-int64(time.Minute), string(tc.verdict), id)
			p := unitPass(t, b, nil)
			p.now, p.debounce = b.now, 10*time.Second
			p.seen["t1"] = []watch.CopySeen{{FileID: id, Verdict: tc.verdict, Target: "E/x.mkv"}}
			if tc.guard {
				p.guards["t1"] = &guardState{read: &catalog.GuardRead{}, tripped: true}
			}
			waits, err := p.ownWaits(t.Context(), "t1", "D")
			if err != nil {
				t.Fatal(err)
			}
			if waits != tc.want {
				t.Errorf("waits: %v, want %v", waits, tc.want)
			}
		})
	}
}

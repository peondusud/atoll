package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/watch"
)

// Which of t1's copies below a folder renamed on it, D, cannot leave it, and so hold it back for nothing (cannotLeave;
// specs.md §15.12): one a decision of this pass put at its target below it, which never sat in the folder renamed, its
// file there or its row left behind its file there (the maintainer's remedy, 2026-12-04, "follow"). Not one found moved
// to another name in the folder, whose move is still to decide, nor one found moved out of it, nor one replaced by a
// regular file, which holds the folder as one at its path does (the maintainer's remedy, 2026-12-06, stays-by-file).
// One replaced by no file, its folder a link now, holds nothing back: nothing was made anew at its name.
func TestWhichCopiesCannotLeaveAFolder(t *testing.T) {
	for _, tc := range []struct {
		name    string
		path    string // the file's path now
		place   string // t1's copy's place, "" at the file's path
		verdict solver.CopyVerdict
		regular bool // of one replaced: by a regular file
		target  string
		want    int64
	}{
		{"replaced by a regular file", "D/x.mkv", "", solver.VerdictReplaced, true, "", 0},
		{"replaced by no file, a link at its folder's name", "D/x.mkv", "", solver.VerdictReplaced, false, "", 1},
		{"put at its target by a decision, its file there", "D/y.mkv", "", solver.VerdictMoved, false, "D/y.mkv", 1},
		{"put at its target by a decision, behind its file", "E/x.mkv", "D/y.mkv", solver.VerdictMoved, false, "D/y.mkv", 1},
		{"moved to another name in the folder", "D/x.mkv", "", solver.VerdictMoved, false, "D/z.mkv", 0},
		{"moved out of the folder", "D/x.mkv", "", solver.VerdictMoved, false, "Other/x.mkv", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "D/x.mkv", "x")
			}
			b.scan(true)
			id := b.fileID("D/x.mkv")
			b.exec("UPDATE files SET lpath = CAST(? AS BLOB) WHERE id = ?", tc.path, id)
			if tc.place != "" {
				b.exec("UPDATE copies SET old_lpath = CAST(? AS BLOB) WHERE file_id = ? AND disk_id = 't1'", tc.place, id)
			}
			p := unitPass(t, b, nil)
			p.seen["t1"] = []watch.CopySeen{{FileID: id, Verdict: tc.verdict, Target: tc.target, Regular: tc.regular}}
			count, err := p.cannotLeave(t.Context(), "t1", "D")
			if err != nil {
				t.Fatal(err)
			}
			if count != tc.want {
				t.Errorf("cannot leave: %d, want %d", count, tc.want)
			}
		})
	}
}

package jobs

import "testing"

// Flaw 53 of conformance/models/README.md, closed by the maintainer's remedies of 2026-12-06, "waited-move" and
// "own-since": the code's test of a trace TLC gave once observation 10's remedy was in (FlawViewWaitedOldName).
// Shows/D/x.mkv on t1 and t2; the view renames Shows/D to Shows/E on both, makes a folder at Shows/D on t1, fails to
// remove it there, the disk lost, and makes one again on t2. A pass begins with the removal planned, and walks Shows/D
// on t1 as a name that waits (watch.Look.Planned): the folder the rename moved, found at Shows/E, gets no entry of its
// own there while that name waits (waited-move), and below the view's own folders at Shows/D only what the catalog took
// in there after the rename counts as the view's (own-since). Before, the rename was taken in while the catalog still
// held Shows/D/x.mkv, which neither disk held there, and the view presented the file where it could not be opened, for
// a pass. Nothing was lost.
func TestAPassThatBeganWithARemovalPlannedTakesTheRenameInAfterItsFiles(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spare bool
		when  string
	}{
		{"resolved during the pass", false, "during"},
		{"resolved during the pass, which spared t2", true, "during"},
		{"resolved after the pass", false, "after"},
		{"resolved after the pass, which spared t2", true, "after"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rmdirLostMadePast(t, tc.spare, tc.when)
		})
	}
}

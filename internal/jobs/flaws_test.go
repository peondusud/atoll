//go:build flaws

package jobs

import "testing"

// Flaw 51 of conformance/models/README.md, open: the code's test of a trace TLC gave on 2026-12-05 while observation
// 1's remedy was checked (FlawChainMissedSplit). Other/D holds a file on t1 and t2; the view renames it to Other/F on
// both, then to Other/E, made on t1, t2 failing it. t2's copy at Other/F, a name the chain passed, reads as a user's
// move, no rename of the view putting it there at the chain's end (viewMoved), and the solver lists both targets, the
// view's Other/E and Other/F (solver.wanted): the file splits in two, Other/E/e1.mkv t1's copy alone, and
// Other/F/e1.mkv t2's. Flaw 23's rename of t2's folder on to Other/E, which each later pass gives, would carry t2's
// copy onto the other file's path, and goes (landsBadly). Nothing is lost. It fails until the maintainer's remedy is
// in.
func TestFlawADiskThatMissedALaterRenameOfAChainSplitsTheFile(t *testing.T) {
	b := missedLater(t)
	b.passes(8)
	b.heldOnceAt("Other/E", "Other/D", "Other/F")
}

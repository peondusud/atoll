package jobs

import "testing"

// Flaw 49 of conformance/models/README.md, fixed on 2026-12-06 with the maintainer's remedy, caught-up-behind: TLC gave
// it on 2026-12-05 while observation 1's remedy was checked, no view needed in the code. Other/D holds a file on t1 and
// t2; a user renames t1's folder to Other/E directly while t2 is away, and the file follows there, t2's copy behind at
// Other/D. Once t2 is back, a user renames t2's folder to Other/E by hand, and t1's on to Other/F: the next pass finds
// t2's copy at its file's path, caught up, and t1's moved to Other/F. That is the file's one move, which every disk
// follows (specs.md §15.12): the copy caught up names no target of its own, and follows behind. Before, the solver
// listed the file's own path among the targets the copies moved to, by the copy's position (solver.wanted), and the
// file split in two, Other/E/e1.mkv t2's copy alone, and Other/F/e1.mkv t1's.
func TestACopyCaughtUpByHandAndAUserRenameElsewhereKeepTheFileWhole(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Other/D/e1.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	b.gone[b.dirs["t2"]] = true
	b.rename("t1", "Other/D", "Other/E")
	b.passes(3)
	if got := b.filesOf(); got != "Other/E/e1.mkv" {
		t.Fatalf("the catalog holds %s, not Other/E/e1.mkv", got)
	}
	delete(b.gone, b.dirs["t2"])
	b.rename("t2", "Other/D", "Other/E")
	b.rename("t1", "Other/E", "Other/F")
	b.passes(8)
	if got := b.filesOf(); got != "Other/F/e1.mkv" {
		t.Errorf("the catalog holds %s, not Other/F/e1.mkv", got)
	}
	if got := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST(? AS BLOB) AND c.old_lpath IS NULL",
		"Other/F/e1.mkv"); got != 2 {
		t.Errorf("the catalog holds %d copies of Other/F/e1.mkv at its path, not 2", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Other/F/e1.mkv") || b.exists(id, "media/Other/E") || b.exists(id, "media/Other/D") {
			t.Errorf("%s does not hold Other/F/e1.mkv alone: %s", id, b.tree(id, "media", 0))
		}
	}
}

package jobs

import (
	"context"
	"slices"
	"sync"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/trash"
)

// Observation 1 of 2026-12-05, found by the tests of viewops.go's mutants (TODO.md), the maintainer's remedy that day:
// follow t1's direct rename. Other/D holds a file on t1 and t2; the view renames it to Other/B on both, then a user
// renames t1's folder directly to Other/C, before any pass. Every disk that holds the folder follows a folder a user
// renamed directly on one disk (specs.md §15.12): t2's folder goes to Other/C too, and the catalog holds the file once,
// there. Before, it ended split for good: Other/B/e1.mkv, t2's copy alone, and Other/C/e1.mkv, t1's alone.
func TestAFolderRenamedThroughTheViewThenDirectlyOnOneDiskIsFollowedByEveryDisk(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Other/D/e1.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Other/D", "Other/B", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.rename("t1", "Other/B", "Other/C")
	b.passes(8)
	if got := b.filesOf(); got != "Other/C/e1.mkv" {
		t.Errorf("the catalog holds %s, not Other/C/e1.mkv", got)
	}
	if got := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST(? AS BLOB) AND c.old_lpath IS NULL",
		"Other/C/e1.mkv"); got != 2 {
		t.Errorf("the catalog holds %d copies of Other/C/e1.mkv at its path, not 2", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Other/C/e1.mkv") || b.exists(id, "media/Other/B") || b.exists(id, "media/Other/D") {
			t.Errorf("%s does not hold Other/C/e1.mkv alone: %s, Other/B %v, Other/D %v", id, b.tree(id, "media", 0),
				b.exists(id, "media/Other/B"), b.exists(id, "media/Other/D"))
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// The same, the user renaming t2's folder directly, the disk walked after the one the view renamed first.
func TestAFolderRenamedThroughTheViewThenDirectlyOnTheOtherDiskIsFollowedByEveryDisk(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Other/D/e1.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Other/D", "Other/B", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.rename("t2", "Other/B", "Other/C")
	b.passes(8)
	if got := b.filesOf(); got != "Other/C/e1.mkv" {
		t.Errorf("the catalog holds %s, not Other/C/e1.mkv", got)
	}
	if got := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST(? AS BLOB) AND c.old_lpath IS NULL",
		"Other/C/e1.mkv"); got != 2 {
		t.Errorf("the catalog holds %d copies of Other/C/e1.mkv at its path, not 2", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Other/C/e1.mkv") || b.exists(id, "media/Other/B") || b.exists(id, "media/Other/D") {
			t.Errorf("%s does not hold Other/C/e1.mkv alone: %s, Other/B %v, Other/D %v", id, b.tree(id, "media", 0),
				b.exists(id, "media/Other/B"), b.exists(id, "media/Other/D"))
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// pastPool makes two disks, each with Other/D/e1.mkv, scanned, and gives each view's rename in turn to both.
func pastPool(t *testing.T, renames ...[2]string) *bench {
	t.Helper()
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Other/D/e1.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	for _, r := range renames {
		if err := w.Rename(t.Context(), r[0], r[1], false, viewer); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

// heldOnceAt says that the catalog holds Other/D/e1.mkv's file once, at path, with a copy there on each disk, and each
// disk that one alone of Other/'s folders, every operation of the view taken in.
func (b *bench) heldOnceAt(path string, gone ...string) {
	b.t.Helper()
	if got := b.filesOf(); got != path+"/e1.mkv" {
		b.t.Errorf("the catalog holds %s, not %s/e1.mkv", got, path)
	}
	if got := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST(? AS BLOB) AND c.old_lpath IS NULL",
		path+"/e1.mkv"); got != 2 {
		b.t.Errorf("the catalog holds %d copies of %s/e1.mkv at its path, not 2", got, path)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/"+path+"/e1.mkv") {
			b.t.Errorf("%s does not hold %s/e1.mkv: %s", id, path, b.tree(id, "media", 0))
		}
		for _, name := range gone {
			if b.exists(id, "media/"+name) {
				b.t.Errorf("%s still holds %s: %s", id, name, b.tree(id, "media", 0))
			}
		}
	}
	if open := b.openViewOps(); len(open) != 0 {
		b.t.Errorf("operations of the view not taken in: %+v", open)
	}
}

// Observation 1's remedy past a chain: the view renames Other/D to Other/B, then Other/B to Other/E, on both disks,
// and a user renames t1's folder on to Other/C directly. t2 follows from the end of the chain, Other/E, in one rename
// (specs.md §15.12).
func TestAFolderRenamedTwiceThroughTheViewThenDirectlyIsFollowedFromTheEndOfTheChain(t *testing.T) {
	b := pastPool(t, [2]string{"Other/D", "Other/B"}, [2]string{"Other/B", "Other/E"})
	before := b.inodeOf("t2", "Other/E")
	b.rename("t1", "Other/E", "Other/C")
	b.passes(8)
	b.heldOnceAt("Other/C", "Other/B", "Other/D", "Other/E")
	if got := b.inodeOf("t2", "Other/C"); got != before {
		t.Errorf("t2's Other/C is the inode %d, not its folder renamed, %d", got, before)
	}
}

// The same, the view's second rename taking the folder back to Other/D, its chain's end its old name: a user's rename
// of t1's folder from there, on to Other/C, is followed by t2 from Other/D.
func TestAFolderRenamedThroughTheViewAndBackThenDirectlyIsFollowedByEveryDisk(t *testing.T) {
	b := pastPool(t, [2]string{"Other/D", "Other/B"}, [2]string{"Other/B", "Other/D"})
	before := b.inodeOf("t2", "Other/D")
	b.rename("t1", "Other/D", "Other/C")
	b.passes(8)
	b.heldOnceAt("Other/C", "Other/B", "Other/D")
	if got := b.inodeOf("t2", "Other/C"); got != before {
		t.Errorf("t2's Other/C is the inode %d, not its folder renamed, %d", got, before)
	}
}

// A folder a user makes at the end of the view's chain on the disk they renamed its folder on from there is theirs, and
// stays: t2 follows the rename, its own folder at Other/B going to Other/C, and t1's new Other/B stays as it is.
func TestAFolderAUserMakesWhereTheyRenamedTheViewsFolderFromStays(t *testing.T) {
	b := pastPool(t, [2]string{"Other/D", "Other/B"})
	b.rename("t1", "Other/B", "Other/C")
	b.mkdir("t1", "Other/B")
	made := b.inodeOf("t1", "Other/B")
	b.passes(8)
	if got := b.filesOf(); got != "Other/C/e1.mkv" {
		t.Errorf("the catalog holds %s, not Other/C/e1.mkv", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Other/C/e1.mkv") || b.exists(id, "media/Other/D") {
			t.Errorf("%s does not hold Other/C/e1.mkv alone: %s", id, b.tree(id, "media", 0))
		}
	}
	if got := b.inodeOf("t1", "Other/B"); got != made {
		t.Errorf("t1's Other/B is the inode %d, not the folder the user made, %d", got, made)
	}
	if b.exists("t2", "media/Other/B") {
		t.Error("t2 still holds Other/B")
	}
}

// A dry run lists the rename that follows a folder renamed past the view's rename on the other disk, as the real pass
// after it makes it (specs.md §15.12).
func TestADryRunListsTheRenameThatFollowsAFolderRenamedPastTheView(t *testing.T) {
	b := pastPool(t, [2]string{"Other/D", "Other/B"})
	b.rename("t1", "Other/B", "Other/C")
	b.passes(1)
	b.now += 600_000_000_000
	dry, err := Run(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	after, err := Run(t.Context(), b.db, b.config, b, true)
	if err != nil {
		t.Fatal(err)
	}
	listed := func(ops []Operation, outcome string) bool {
		return slices.Contains(ops, Operation{Disk: "t2", Kind: KindFolder, Path: "Other/B", To: "Other/C", Outcome: outcome})
	}
	if !listed(dry.Operations, OutcomeToRename) {
		t.Errorf("the dry run lists %+v", dry.Operations)
	}
	if !listed(after.Operations, trash.OutcomeRenamed) {
		t.Errorf("the real pass makes %+v", after.Operations)
	}
	if !slices.Equal(dry.Decisions, after.Decisions) {
		t.Errorf("the dry run decides %+v, the real pass %+v", dry.Decisions, after.Decisions)
	}
}

// missedLater makes Other/D/e1.mkv on t1 and t2, renamed through the view to Other/F on both, then to Other/E, made on
// t1, t2 failing it (EIO, standing for the disk lost at its turn): t1 holds the folder at Other/E, the chain's end, and
// t2 at Other/F, a name the chain passed.
func missedLater(t *testing.T) *bench {
	t.Helper()
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Other/D/e1.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Other/D", "Other/F", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call == "rename" && name == "E" {
			return syscall.EIO
		}
		return nil
	}
	if err := w.Rename(t.Context(), "Other/F", "Other/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail[b.dirs["t2"]] = nil
	if !b.exists("t1", "media/Other/E/e1.mkv") || !b.exists("t2", "media/Other/F/e1.mkv") {
		t.Fatalf("t1 does not hold the folder at Other/E and t2 at Other/F: t1 %s, t2 %s", b.tree("t1", "media", 2), b.tree("t2", "media", 2))
	}
	if err := w.Reprise(t.Context()); err != nil {
		t.Fatal(err)
	}
	return b
}

// A disk that missed a later rename of the view's chain holds its folder at a name the chain passed, which is no
// user's rename past the view (TLC, liveness, FlawViewFolderBackThenOnLive, 2026-12-05, once observation 1's remedy
// was built): t1, which made the chain, keeps its folder at Other/E, where the view presents it. Before, t2's folder
// at Other/F read as renamed past the view, and the pass renamed t1's back to Other/F, as t2's went on to Other/E. What
// t2's copy then does is flaw 51's (TestFlawADiskThatMissedALaterRenameOfAChainSplitsTheFile).
func TestADiskThatMissedALaterRenameOfTheChainIsNoRenamePastTheView(t *testing.T) {
	b := missedLater(t)
	for range 4 {
		b.passes(1)
		if !b.exists("t1", "media/Other/E/e1.mkv") || b.exists("t1", "media/Other/F") {
			t.Fatalf("t1 does not hold its folder at Other/E alone: %s", b.tree("t1", "media", 2))
		}
	}
}

// The trace TLC found in ViewNamesMadePast on 2026-12-05, once observation 1's remedy was built, which the code never
// followed (a modeling mistake, conformance/models/README.md). The view renames Other/D to Other/E on both disks, then
// back to Other/D: made on t1, held at its rename on t2 through a pass, which finds t2's folder at Other/E, then refused
// there (EIO, standing for the disk lost at its turn). During the next pass, as it walks t2, the view renames Other/D
// to Other/E again, on t1 alone, and once the walks ran, as the pass looks at t2's folder, back to Other/D, made on t1,
// t2 failing it again. t2's folder at Other/E, the rename back's old name, reads as renamed past the view from its
// chain's end, Other/D (readPast), and no later rename of the view holds a rename of t1's folder there, as they are the
// same as the first two. The model decided t2's folder all the same, and renamed t1's to Other/E, where the view
// presents nothing (ViewReadable). The code's folder waits for t2's copy below its old name (decideFolder, MadeBelow),
// whose file the renames journaled since the pass began hold to the next pass (touchedSince), which reads them: t1
// keeps its folder at Other/D, and t2's follows it back there (flaw 23's rename back).
func TestAFolderFoundRenamedWaitsForItsFileThatTheViewTouchedSince(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Other/D/e1.mkv", "the episode")
	}
	b.scan(true)
	b.now += 60_000_000_000
	w := b.viewOf()
	if err := w.Rename(t.Context(), "Other/D", "Other/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	held := false
	at, release := make(chan struct{}), make(chan struct{})
	back := make(chan error, 1)
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call != "rename" || name != "D" {
			return nil
		}
		mu.Lock()
		first := !held
		held = true
		mu.Unlock()
		if first {
			close(at)
			<-release
		}
		return syscall.EIO
	}
	go func() { back <- w.Rename(context.WithoutCancel(t.Context()), "Other/E", "Other/D", false, viewer) }()
	select {
	case <-at:
	case err := <-back:
		t.Fatalf("the rename back ended before its rename on t2: %v", err)
	}
	b.pass()
	// t2's copy found moved by that pass, due by the next.
	b.now += 600_000_000_000
	close(release)
	if err := thirdOf(t, back); err != nil {
		t.Fatal(err)
	}
	b.fail[b.dirs["t2"]] = nil
	if !b.exists("t1", "media/Other/D/e1.mkv") || !b.exists("t2", "media/Other/E/e1.mkv") {
		t.Fatalf("t1 does not hold the folder at Other/D and t2 at Other/E: t1 %s, t2 %s", b.tree("t1", "media", 2), b.tree("t2", "media", 2))
	}
	looks, inside := 0, false
	b.walkFail[b.dirs["t2"]] = func(string, string) error {
		if looks > 0 {
			return nil
		}
		looks = 1
		if err := w.Rename(t.Context(), "Other/D", "Other/E", false, viewer); err != nil {
			t.Errorf("the third rename: %v", err)
		}
		b.fail[b.dirs["t2"]] = func(call, name string) error {
			switch {
			case inside && call == "rename" && name == "D":
				return syscall.EIO
			case inside || call != "stat" || name != "E":
				return nil
			}
			// The second look at Other/E once the walks ran: readPast's, after viewFolderMoves's.
			if looks++; looks == 3 {
				inside = true
				if err := w.Rename(t.Context(), "Other/E", "Other/D", false, viewer); err != nil {
					t.Errorf("the fourth rename: %v", err)
				}
				inside = false
			}
			return nil
		}
		return nil
	}
	b.pass()
	b.walkFail[b.dirs["t2"]] = nil
	b.fail[b.dirs["t2"]] = nil
	if looks != 3 {
		t.Fatalf("the pass looked at t2's Other/E %d times once walked, not 2", looks-1)
	}
	if !b.exists("t1", "media/Other/D/e1.mkv") || b.exists("t1", "media/Other/E") {
		t.Fatalf("t1 does not hold its folder at Other/D alone: %s", b.tree("t1", "media", 2))
	}
	b.passes(6)
	b.heldOnceAt("Other/D", "Other/E")
}

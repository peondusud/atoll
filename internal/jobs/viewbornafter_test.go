package jobs

import (
	"errors"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/ops"
)

// A folder a user makes at the old name of a folder's rename through the view, directly on a disk that held none of
// that folder, before a pass takes the rename in, did not miss it: it stays where the user made it, with what they put
// in it, and the rename is taken in (specs.md §21.2; the second flaw candidate of 2026-12-04, TODO.md). Before, the
// walk that recorded the new folder made it read as one that missed the rename, and the same pass moved it, the
// user's file with it, to the new name.
func TestAFolderMadeAtTheOldNameAfterAViewRenameStaysThere(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Other/k.mkv", "k")
	b.mkdir("t2", "Shows")
	b.scan(true)
	b.now += 60_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.write("t2", "Shows/D/new.mkv", "the user's new file")
	b.passes(4)
	if !b.exists("t2", "media/Shows/D/new.mkv") || b.exists("t2", "media/Shows/E") {
		t.Error("t2's new folder left Shows/D, where its user made it")
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") || b.exists("t1", "media/Shows/D") {
		t.Error("t1's folder is not at Shows/E, where the view renamed it")
	}
	if got, want := b.filesOf(), "Other/k.mkv, Shows/D/new.mkv, Shows/E/e1.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("the view's rename is not taken in: %+v", open)
	}
}

// A folder a user made at the old name directly on a disk before the view renamed the folder, which no walk had
// recorded, made that disk no holder: the view renames the folder on t1 alone, and t2's stays where its user made it.
// The take-in leaves it out of what it compares, and takes the rename in; TLC's trace, the remedy's comparison taken
// out, never took it in (specs.md §21.2, "Journal the holders"; conformance/models/README.md).
func TestAFolderMadeAtTheOldNameBeforeAViewRenameNoWalkRecordedStaysThere(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Other/k.mkv", "k")
	b.scan(true)
	b.now += 60_000_000_000
	b.mkdir("t2", "Shows/D")
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.passes(4)
	if !b.exists("t2", "media/Shows/D") || b.exists("t2", "media/Shows/E") {
		t.Error("t2's folder left Shows/D, where its user made it")
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") || b.exists("t1", "media/Shows/D") {
		t.Error("t1's folder is not at Shows/E, where the view renamed it")
	}
	if got, want := b.filesOf(), "Other/k.mkv, Shows/E/e1.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("the view's rename is not taken in: %+v", open)
	}
}

// Only a disk that held the folder makes a folder's rename of the view moot by a folder at its old name again. A user
// makes Shows/D/sub directly on t2, which held none of Shows/D, before a pass takes the rename in: the catalog holds no
// copy of t2 below Shows/D, as a moot rename asks of a disk other than the rename's. Taken in as moot, the next pass
// read t1's move as a user's own rename, which every disk follows, and t2's folder went to Shows/E/sub, a folder's
// job carrying it; TLC's trace, the remedy's holders taken out of the moot take-in (specs.md §21.2, "Journal the
// holders"; conformance/models/README.md).
func TestAViewRenameIsMadeMootOnlyByItsHolders(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Other/k.mkv", "k")
	b.scan(true)
	b.now += 60_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.mkdir("t2", "Shows/D/sub")
	b.passes(4)
	if !b.exists("t2", "media/Shows/D/sub") || b.exists("t2", "media/Shows/E") {
		t.Error("t2's folder left Shows/D, where its user made it")
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") || b.exists("t1", "media/Shows/D") {
		t.Error("t1's folder is not at Shows/E, where the view renamed it")
	}
	if got, want := b.filesOf(), "Other/k.mkv, Shows/E/e1.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("the view's rename is not taken in: %+v", open)
	}
}

// A folder a user makes again at the old name on the disk the view renamed the folder on makes that rename moot, and
// the pass takes it in as it is; but only once the catalog records that folder there. Before, the first pass took the
// rename in while its walk had found the folder the view renamed moved, its copy's clock not yet due, and the next
// pass read that move as a user's own rename, which every disk follows: t2's folder, made at the old name by a user,
// went to the new name with their file (specs.md §21.2, "Journal the holders").
func TestAViewRenameMadeMootWaitsForItsMoveToBeDecided(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Other/k.mkv", "k")
	b.mkdir("t2", "Shows")
	b.scan(true)
	b.now += 60_000_000_000
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.write("t1", "Shows/D/mine.mkv", "a folder made again at the old name")
	b.write("t2", "Shows/D/new.mkv", "the user's new file")
	b.passes(6)
	if !b.exists("t2", "media/Shows/D/new.mkv") || b.exists("t2", "media/Shows/E") {
		t.Error("t2's new folder left Shows/D, where its user made it")
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") || !b.exists("t1", "media/Shows/D/mine.mkv") {
		t.Error("t1 does not hold the view's folder at Shows/E and the user's at Shows/D")
	}
	if got, want := b.filesOf(), "Other/k.mkv, Shows/D/mine.mkv, Shows/D/new.mkv, Shows/E/e1.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("the view's rename is not taken in: %+v", open)
	}
}

// A copy Atoll makes below the old name on a disk that held none of the folder, a replica whose job read its source
// before the view renamed the folder and lands after, is not a user's: it follows its file to the new name, as a copy
// behind its file's rename does, and the rename is taken in (specs.md §21.2).
func TestAReplicaLandingBelowTheOldNameAfterAViewRenameFollowsItsFile(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 1\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.scan(true)
	b.now += 60_000_000_000
	var renamed error
	b.at["verified"] = func() { renamed = b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer) }
	b.replicate("Shows/D/e1.mkv", ReplicateOptions{Now: true})
	if renamed != nil {
		t.Fatal(renamed)
	}
	if !b.exists("t1", "media/Shows/E/e1.mkv") || !b.exists("t2", "media/Shows/D/e1.mkv") {
		t.Fatal("the view did not rename the folder on t1 alone before the replica landed on t2")
	}
	if got := b.text("SELECT group_concat(disk_id) FROM view_holders"); got != "t1" {
		t.Fatalf("the rename's holders are %q, not t1", got)
	}
	b.passes(6)
	for _, id := range []string{"t1", "t2"} {
		if !b.exists(id, "media/Shows/E/e1.mkv") || b.exists(id, "media/Shows/D") {
			t.Errorf("%s does not hold the file at Shows/E alone", id)
		}
	}
	if got, want := b.filesOf(), "Shows/E/e1.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("the view's rename is not taken in: %+v", open)
	}
}

// Observation 8 of conformance/models/README.md, found on 2026-12-04 by ViewNames.tla's EventuallySettled, which the
// code does not have: a folder renamed through the view onto a name a user took on one holder, made on another.
// Shows/D on t1 with a file, and an empty Shows/D a user made on t2, which a walk recorded; then a user makes Shows/E,
// with a file, on t1. The view renames Shows/D to Shows/E: t1 refuses, Shows/E taken there, and t2 makes it. In the
// model, the folder's job that t1 then gets is refused pass after pass, and the rename is never taken in. In the code,
// a folder's job that cannot run whole goes, and t1's copies follow one by one: its file joins the user's in
// Shows/E, its old folder left empty, and the rename is taken in.
func TestAFolderRenamedThroughTheViewOntoANameAUserTookOnAHolderIsTakenIn(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/x.mkv", "the episode")
	b.write("t2", "Other/k.mkv", "k")
	b.mkdir("t2", "Shows/D")
	b.scan(true)
	b.now += 60_000_000_000
	b.write("t1", "Shows/E/mine.mkv", "the user's")
	if err := b.viewOf().Rename(t.Context(), "Shows/D", "Shows/E", false, viewer); err != nil {
		t.Fatal(err)
	}
	if !b.exists("t2", "media/Shows/E") || !b.exists("t1", "media/Shows/D/x.mkv") {
		t.Fatalf("the rename is not made on t2 alone: %+v", b.openViewOps())
	}
	b.passes(4)
	if !b.exists("t1", "media/Shows/E/x.mkv") || !b.exists("t1", "media/Shows/E/mine.mkv") || b.exists("t1", "media/Shows/D/x.mkv") {
		t.Error("t1 does not hold its file and the user's at Shows/E")
	}
	if got, want := b.filesOf(), "Other/k.mkv, Shows/E/mine.mkv, Shows/E/x.mkv"; got != want {
		t.Errorf("the catalog holds %s, not %s", got, want)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("the view's rename is not taken in: %+v", open)
	}
}

// Flaw 39 of conformance/models/README.md, fixed with the maintainer's remedy of 2026-12-04 (writer.renameFolder,
// specs.md §21.2): a folder's rename through the view that its first holder refuses, while another holder is lost
// before the view looked at its folder there, ends at once, undone. Shows/D on t1 with a file, and an empty Shows/D a
// user made on t2, which a walk recorded; then a user makes Shows/E on t1. The view renames Shows/D to Shows/E: t1
// refuses, Shows/E taken there, and t2 is lost once t1's rename was tried. No rename was tried on t2, skipped as a
// disk the view holds no handle on, and no holder made it: the caller is told what t1 answered, nothing stays planned,
// and the walks wait at none of its names. Before, the rename stayed planned of t1, never lost, and the view's check
// for a disk back, which finds t2, resolves only what t2 left planned: it stayed planned until atoll mount started
// again.
func TestAFolderRenameThroughTheViewRefusedWhileAHolderIsLostIsUndoneAtOnce(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/x.mkv", "the episode")
	b.write("t2", "Other/k.mkv", "k")
	b.mkdir("t2", "Shows/D")
	b.scan(true)
	b.now += 60_000_000_000
	b.mkdir("t1", "Shows/E")
	w := b.viewOf()
	b.fail[b.dirs["t1"]] = func(call, _ string) error {
		if call == "rename" {
			b.fail[b.dirs["t2"]] = func(string, string) error { return syscall.EIO }
			b.gone[b.dirs["t2"]] = true
		}
		return nil
	}
	err := w.Rename(t.Context(), "Shows/D", "Shows/E", false, viewer)
	b.fail[b.dirs["t1"]] = nil
	b.fail[b.dirs["t2"]] = nil
	b.gone[b.dirs["t2"]] = false
	if !errors.Is(err, ops.ErrPathTaken) || errors.Is(err, ops.ErrDiskLost) {
		t.Errorf("the rename answers %v, not what t1 answered alone", err)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Fatalf("the view's rename is left open: %+v", open)
	}
	b.passes(4)
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("operations of the view open after the passes: %+v", open)
	}
	if !b.exists("t1", "media/Shows/D/x.mkv") || !b.exists("t1", "media/Shows/E") || !b.exists("t2", "media/Shows/D") ||
		b.exists("t2", "media/Shows/E") {
		t.Errorf("a folder moved: t1 %s, t2 %s", b.tree("t1", "media", 1), b.tree("t2", "media", 1))
	}
	if got := b.filesOf(); got != "Other/k.mkv, Shows/D/x.mkv" {
		t.Errorf("the catalog holds %s", got)
	}
}

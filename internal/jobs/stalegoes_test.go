package jobs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/watch"
)

// staleAway replicates a to t2, then takes away the disk other than edit, edits a on edit, at the same size, which
// the read hashes, and reads it: the copy away is stale, its trash job to make it again queued, and the file's hash
// the new version's.
func staleAway(t *testing.T, edit, away string) *bench {
	t.Helper()
	b := replicatePool(t)
	b.now += settleNS
	b.pass()
	if b.read("t2", "a") != "content" || b.text("SELECT created_by FROM copies WHERE disk_id = 't2'") != "atoll" {
		t.Fatal("no replica of Atoll's on t2")
	}
	b.gone[b.dirs[away]] = true
	pastTick()
	b.write(edit, "a", "changed")
	b.now = b.ctimeOf(edit, "a") + settleNS
	out := b.passNames(edit, watch.Named{Path: "a"})
	if len(out.ToRead) == 1 {
		b.readChanged(out.ToRead, b.now+60_000_000_000)
	}
	if got := b.text("SELECT state FROM copies WHERE disk_id = ?", away); got != "stale" {
		t.Fatalf("%s's copy %q, not stale", away, got)
	}
	if n := b.count("SELECT count(*) FROM files WHERE blake3 IS NOT NULL"); n != 1 {
		t.Fatal("the file's hash unknown: nothing could give a stale copy's entry the new version's")
	}
	return b
}

// deleteCurrent deletes a on edit, the current version, while the disk of the stale copy is away, then brings that
// disk back and lets the passes run.
func (b *bench) deleteCurrent(edit, away string) {
	b.remove(edit, "a")
	b.passNames(edit, watch.Named{Path: "a", Deleted: true})
	b.now += 30_000_000_000
	b.passOn()
	if got := b.text("SELECT COALESCE(group_concat(dst_disk || ' ' || reason), '') FROM jobs WHERE kind = 'trash'"); got != away+" deleted" {
		b.t.Errorf("the trash jobs: %q, not %s's of the deletion", got, away)
	}
	delete(b.gone, b.dirs[away])
	for range 3 {
		b.now += 60_000_000_000
		b.pass()
	}
}

// trashedOf checks that a's copy on a disk went to the trash for the deletion of its file, as content, with no hash,
// and that the file is gone.
func (b *bench) trashedOf(disk, content string) {
	b.t.Helper()
	if n := b.count("SELECT count(*) FROM files"); n != 0 {
		b.t.Errorf("%d files left: copies %s", n, b.text("SELECT COALESCE(group_concat(disk_id || ' ' || state || ' ' || created_by), '') FROM copies"))
	}
	entry := b.text("SELECT COALESCE(max(CAST(trash_path AS TEXT)), '') FROM trash WHERE disk_id = ? AND reason = 'deleted'", disk)
	if entry == "" {
		b.t.Fatalf("%s's copy is not in the trash: entries %s", disk, b.text("SELECT COALESCE(group_concat(disk_id || ' ' || reason), '') FROM trash"))
	}
	if data, err := os.ReadFile(filepath.Join(b.dirs[disk], "Atoll", "trash", filepath.FromSlash(entry))); err != nil || string(data) != content {
		b.t.Errorf("%s's trash at %s: %q, %v, not %q", disk, entry, data, err, content)
	}
	if n := b.count("SELECT count(*) FROM trash WHERE disk_id = ? AND blake3 IS NOT NULL", disk); n != 0 {
		b.t.Errorf("%s's entry holds the file's hash, which describes the version that went", disk)
	}
}

// Flaw 61 of conformance/models/README.md, fixed with the maintainer's remedy of 2026-12-08, stale-goes: the model
// Attribution's trace (FlawAttrStaleLeftLive) in the code. A user edits Atoll's replica on t2 directly, which the read
// takes in as a modification, the original on t1 stale, its trash job to make it again from t2 queued, t1 away. The
// user then deletes t2's copy, the current version. Before, the copy left on t1, stale, made by its user and verified
// no more, was no peer (solver.isDeletion), and the file was kept, t2's row dropped; back, t1's trash job had nothing to
// make the copy again from, and went (jobs.jobStands): the copy stayed stale for good, never presented by Atoll's own
// view, never made again, never deleted, while mergerfs presented the version the user had replaced. Now the stale
// copy goes with its file, to the trash.
func TestAStaleCopyLeftAloneGoesWithItsFile(t *testing.T) {
	b := staleAway(t, "t2", "t1")
	b.deleteCurrent("t2", "t1")
	b.trashedOf("t1", "content")
}

// A stale copy of Atoll's left when the user deletes the current version is a peer (solver.isDeletion), and went with
// its file before the remedy too, its entry in the trash given the file's hash, which describes the version that went:
// a restore of it to another disk then failed its check against that hash, and a purge for room could take it for a
// version held elsewhere. Its entry holds no hash now, as an overwrite's (flaw 61 of conformance/models/README.md).
func TestAStaleReplicaDeletedWithItsFileKeepsNoHashInTheTrash(t *testing.T) {
	b := staleAway(t, "t1", "t2")
	if got := b.text("SELECT created_by FROM copies WHERE disk_id = 't2'"); got != "atoll" {
		t.Fatalf("t2's stale copy made by %s, not Atoll", got)
	}
	b.deleteCurrent("t1", "t2")
	b.trashedOf("t2", "content")
}

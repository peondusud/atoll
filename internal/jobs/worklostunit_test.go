package jobs

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/trash"
)

// What a pass does on the disks after one it found lost as it opened it to work there (work; specs.md §10, §15.12):
// t1, walked, fails its confirmation once the pass opens it to follow the rename made on t3; its rename waits, and t2,
// after it, follows the rename all the same.
func TestADiskLostAsAPassOpensItHoldsNoOtherBack(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "a", "x")
	}
	b.scan(true)
	b.rename("t3", "a", "b")
	b.pass()
	b.now += 30_000_000_000
	b.unread[b.dirs["t1"]] = true
	b.pass()
	if !b.exists("t2", "media/b") || b.exists("t2", "media/a") {
		t.Error("t2 did not follow the rename")
	}
	if !b.exists("t1", "media/a") {
		t.Error("t1, lost, was written to")
	}
}

// What a pass lists of the trash jobs of a disk it cannot write to (reportJobsUnavailable; specs.md §15.12): a job
// canceled says nothing, nor one of a file the disk holds no copy of, and the job after them is still listed as
// waiting for the disk.
func TestTrashJobsWithNothingToListHideNoneAfterThem(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a.mkv", "the first")
		b.write(id, "b.mkv", "the second")
	}
	b.write("t1", "c.mkv", "t1's alone")
	b.scan(true)
	p := unitPass(t, b, nil)
	jobs := []catalog.TrashJob{
		{ID: 1, FileID: b.fileID("a.mkv"), Src: "t1", Dst: "t2", Reason: "deleted", State: catalog.JobCanceled},
		{ID: 2, FileID: b.fileID("c.mkv"), Src: "t1", Dst: "t2", Reason: "deleted", State: catalog.JobQueued},
		{ID: 3, FileID: b.fileID("b.mkv"), Src: "t1", Dst: "t2", Reason: "deleted", State: catalog.JobQueued},
	}
	if err := p.reportJobsUnavailable(t.Context(), "t2", jobs); err != nil {
		t.Fatal(err)
	}
	listed := trashesOf(p.out)
	if len(listed) != 1 || listed[0].Path != "b.mkv" || listed[0].Outcome != OutcomeUnavailable {
		t.Errorf("listed: %+v", listed)
	}
}

// What a pass makes of a copy behind its file's name that someone else renamed on its disk, t2, after the catalog
// recorded it behind (renameOne; specs.md §15.12): the rename is already there, and only the catalog follows.
func TestARenameMadeSinceTheWalkIsAlreadyThere(t *testing.T) {
	b := pool(t)
	b.rename("t1", "a", "b")
	b.gone[b.dirs["t2"]] = true
	b.pass()
	b.now += 30_000_000_000
	b.pass()
	delete(b.gone, b.dirs["t2"])
	rows, err := catalog.PendingRenames(t.Context(), b.db, "t2", "", 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("t2's renames: %+v, %v", rows, err)
	}
	b.rename("t2", "a", "b")
	p := unitPass(t, b, nil)
	handle, err := p.session.Handle(t.Context(), "t2")
	if err != nil || handle == nil {
		t.Fatalf("t2's handle: %v", err)
	}
	at := slices.IndexFunc(b.config.Disks, func(d config.Disk) bool { return d.ID == "t2" })
	got, err := p.renameOne(t.Context(), &b.config.Disks[at], handle, &rows[0])
	if err != nil {
		t.Fatal(err)
	}
	if got != OutcomeAlready {
		t.Errorf("outcome %q, want %q", got, OutcomeAlready)
	}
}

// What a dry run lists of the trash jobs queued for a disk (queuedTrashes; specs.md §15.12): nothing of a job
// canceled, nor of one of a file the disk holds no copy of, and the job after them is listed all the same.
func TestADryRunListsTheTrashJobAfterOnesWithNothingToList(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a.mkv", "the first")
		b.write(id, "b.mkv", "the second")
	}
	b.write("t1", "c.mkv", "t1's alone")
	b.scan(true)
	for _, job := range []struct{ path, state string }{
		{"a.mkv", catalog.JobCanceled}, {"c.mkv", catalog.JobQueued}, {"b.mkv", catalog.JobQueued},
	} {
		b.exec("INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state, reason) VALUES ('trash', ?, 't1', 't2', ?, 'deleted')",
			b.fileID(job.path), job.state)
	}
	p := newPass(b.db, b.config, b, false, nil, nil)
	session, err := trash.Open(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	p.session = session
	at := slices.IndexFunc(b.config.Disks, func(d config.Disk) bool { return d.ID == "t2" })
	listed, err := p.queuedTrashes(t.Context(), &b.config.Disks[at], true)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Path != "b.mkv" {
		t.Errorf("listed: %+v", listed)
	}
}

// What a dry run lists of a copy behind its file's name that its guard counted as one a refused rename would send to
// the trash, once its rename waits for another reason than a refusal, a file of another at its target (listOn; specs.md
// §15.3, §15.12): the rename waiting, and nothing sent to the trash.
func TestADryRunSendsToTheTrashNoCopyWhoseRenameWaitsUnrefused(t *testing.T) {
	b := pool(t)
	b.rename("t1", "a", "b")
	b.gone[b.dirs["t2"]] = true
	b.pass()
	b.now += 30_000_000_000
	b.pass()
	delete(b.gone, b.dirs["t2"])
	b.write("t2", "b", "another file")
	rows, err := catalog.PendingRenames(t.Context(), b.db, "t2", "", 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("t2's renames: %+v, %v", rows, err)
	}
	p := newPass(b.db, b.config, b, false, nil, nil)
	session, err := trash.Open(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	p.session = session
	p.guards["t2"] = &guardState{read: &catalog.GuardRead{}, wishes: map[int64]bool{rows[0].FileID: true}}
	handle, err := p.session.Handle(t.Context(), "t2")
	if err != nil || handle == nil {
		t.Fatalf("t2's handle: %v", err)
	}
	plan := p.planOf("t2")
	plan.renames = rows
	at := slices.IndexFunc(b.config.Disks, func(d config.Disk) bool { return d.ID == "t2" })
	if err := p.listOn(t.Context(), &b.config.Disks[at], handle, plan); err != nil {
		t.Fatal(err)
	}
	if listed := trashesOf(p.out); len(listed) != 0 {
		t.Errorf("sent to the trash: %+v", listed)
	}
	if got := outcomeOf(p.out, KindRename, "a"); got != trash.OutcomePathTaken {
		t.Errorf("the rename: %q", got)
	}
}

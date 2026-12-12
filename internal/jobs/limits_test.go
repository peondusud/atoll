package jobs

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/trash"
	"github.com/peondusud/atoll/internal/watch"
)

// The limits the fix of flaws 1 and 2 left on 2026-11-19 (DONE.md, "The two flaws TLC found, fixed"; TODO.md, "After
// the two flaws TLC found"), looked at again on 2026-12-02 and remedied as the maintainer chose that day.

// filesLine says each file with its copies, by path then disk: path:disk/state/created_by, and @ where a copy sits
// while it has not followed its file's rename.
func (b *bench) filesLine() string {
	b.t.Helper()
	return b.text(`SELECT COALESCE(group_concat(line, ' '), '') FROM (
		SELECT CAST(f.lpath AS TEXT) || ':' || c.disk_id || '/' || c.state || '/' || c.created_by || COALESCE('@' || CAST(c.old_lpath AS TEXT), '') AS line
		FROM files f JOIN copies c ON c.file_id = f.id ORDER BY f.lpath, c.disk_id)`)
}

// jobsLine says each job, by id: kind:target/state.
func (b *bench) jobsLine() string {
	b.t.Helper()
	return b.text(`SELECT COALESCE(group_concat(line, ' '), '') FROM (
		SELECT kind || ':' || COALESCE(dst_disk, '') || '/' || state AS line FROM jobs ORDER BY id)`)
}

// holding says which disks hold a name under media/, by id.
func (b *bench) holding(path string) string {
	b.t.Helper()
	out := ""
	for _, id := range []string{"t1", "t2", "t3"} {
		if _, ok := b.dirs[id]; ok && b.exists(id, "media/"+path) {
			out += id + " "
		}
	}
	return out
}

// awayThenReadOnly leaves the copy of a on t2 at its name, its operation planned and its job running, as the disk was
// lost after the rename, then brings t2 back read-only, as ext4's errors=remount-ro or a hibernated NTFS volume brings
// it: a pass and a scan can walk it, and no reprise can write to it.
func (b *bench) awayThenReadOnly() {
	b.t.Helper()
	b.awayWithAJobRunning(leftPlanned[1].leave)
	delete(b.gone, b.dirs["t2"])
	b.ro[b.dirs["t2"]] = true
}

// The control of TestAScanLeavesARunningJobForItsReprise: with no scan, a file whose copy's job runs, its disk back
// read-only, waits for its decisions as on a disk away (TestAFileWithAJobRunningWaitsForItsDeletion): the user deleted
// its other copy, and once the disk can be written the reprise finishes the copy, which the deletion then reaches.
func TestAFileWithAJobRunningOnAReadOnlyDiskWaitsForItsDeletion(t *testing.T) {
	b := replicatePool(t)
	b.awayThenReadOnly()
	b.remove("t1", "a")
	for range 3 {
		if out := b.settle(); len(out.Decisions) != 0 {
			t.Fatalf("decided with a job running: %+v", out.Decisions)
		}
	}
	b.running()
	delete(b.ro, b.dirs["t2"])
	b.settle()
	b.now += settleNS
	b.settle()
	if got := b.filesLine(); got != "" {
		t.Errorf("the files are %s", got)
	}
	if got := b.holding("a"); got != "" {
		t.Errorf("a is on %s", got)
	}
	if got := b.count("SELECT count(*) FROM trash WHERE disk_id = 't2' AND reason = 'deleted'"); got != 1 {
		t.Errorf("%d copies in the trash of t2", got)
	}
}

// The second limit of the fix of flaws 1 and 2 for atoll conflicts resolve (TODO.md, 2026-11-19): a job whose operation
// is left planned on a disk the resolve can read and not write. Its part not yet at its name, the look found nothing at
// the path and dropped the pending copy as a copy gone (DropCopy); at its name, the look brought the pending copy's row
// to what is there (RefreshCopy). Either way the resolve took the running job's pending copy in hand, where specs.md
// §14.1 leaves it to the reprise. Such a copy is now as one on a disk that cannot be reached: it stays, reported
// disk-unavailable, and so does the conflict, until a resolve once the reprise has said what stands there (specs.md
// §15.7, the maintainer's remedy, 2026-12-02); kept, nothing moves. Once the disk can be written and a pass has run its
// reprise, the resolve run again ends the conflict: the copy the job made there is one like any, or the job undone left
// none, and the version kept is copied again. A copy kept that the reprise undid is no longer there to keep, and both
// versions stay, but on t2: the copy of the other version on t3, a user copy first seen after its file and never
// verified, is set aside while t1's holds the file, and counts toward no level (adopted-pending, specs.md §7, §13.4), so
// that the pass makes t2's copy again from t1, the version t2 held, which the resolve run again keeps.
func TestAResolveLeavesThePendingCopyOfAJobLeftPlanned(t *testing.T) {
	const kept, other = "content", "another version"
	for _, tc := range []struct {
		point, keep string
		files       string
		holds       map[string]string
	}{
		{"verified", "t1", "a:t1/ok/user a:t2/ok/atoll", map[string]string{"t1": kept, "t2": kept}},
		{"verified", "t3", "a:t1/ok/atoll a:t3/ok/user", map[string]string{"t1": other, "t3": other}},
		{"verified", "t2", "a:t1/ok/atoll a:t2/ok/atoll", map[string]string{"t1": kept, "t2": kept}},
		{"source-synced", "t1", "a:t1/ok/user a:t2/ok/atoll", map[string]string{"t1": kept, "t2": kept}},
		{"source-synced", "t3", "a:t1/ok/atoll a:t3/ok/user", map[string]string{"t1": other, "t3": other}},
		{"source-synced", "t2", "a:t1/ok/atoll a:t2/ok/atoll", map[string]string{"t1": kept, "t2": kept}},
	} {
		point, keep := tc.point, tc.keep
		t.Run(point+", keep "+keep, func(t *testing.T) {
			b := newBench(t, "t1", "t2", "t3")
			b.write("t1", "a", "content")
			b.scan(false)
			b.replicateStopping("a", point)
			if got := b.jobsLine(); got != "replicate:t2/running" {
				t.Fatalf("the jobs are %s", got)
			}
			b.ro[b.dirs["t2"]] = true
			b.write("t3", "a", "another version")
			if _, err := watch.Scan(t.Context(), b.db, b.config, b, watch.Options{Disk: "t3"}); err != nil {
				t.Fatal(err)
			}
			b.now += 60_000_000_000
			if got := b.text("SELECT state FROM files"); got != "conflict" {
				t.Fatalf("the file is %s", got)
			}
			sum, outcomes := b.resolve("a", keep)
			if sum.Resolved || outcomes["t2"] != trash.OutcomeDiskUnavailable {
				t.Errorf("resolved %v, outcomes %v", sum.Resolved, outcomes)
			}
			if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't2' AND state = 'pending' AND size IS NULL AND file_key IS NULL"); got != 1 {
				t.Errorf("the pending copy is not as it was: %s", b.filesLine())
			}
			if got := b.jobsLine() + " " + b.text("SELECT state FROM files"); got != "replicate:t2/running conflict" {
				t.Errorf("after the resolve: %s", got)
			}
			delete(b.ro, b.dirs["t2"])
			b.settle()
			state := "conflict"
			if b.count("SELECT count(*) FROM copies WHERE disk_id = ?", keep) == 1 {
				if sum, outcomes = b.resolve("a", keep); !sum.Resolved {
					t.Errorf("run again, not resolved: %v", outcomes)
				}
				state = "ok"
			}
			b.now += settleNS
			b.settle()
			if got := b.filesLine() + " " + b.text("SELECT state FROM files"); got != tc.files+" "+state {
				t.Errorf("at the end: %s", got)
			}
			for _, id := range []string{"t1", "t2", "t3"} {
				if got := ""; b.exists(id, "media/a") {
					if got = b.read(id, "a"); got != tc.holds[id] {
						t.Errorf("%s holds %q", id, got)
					}
				} else if tc.holds[id] != "" {
					t.Errorf("%s holds nothing", id)
				}
			}
			if got := b.jobsLine() + b.text("SELECT COALESCE(group_concat(id), '') FROM ops WHERE state = 'planned'"); got != "" {
				t.Errorf("left: %s", got)
			}
		})
	}
}

// The limit of the fix of flaws 1 and 2 for atoll trash restore --to (TODO.md, 2026-11-19). It recorded the copy it
// makes from the look after its syncs, where a copy's job takes the change time of the look right after the rename
// (specs.md §14.2, flaw 1): a write into the copy between the two, the width of three syncs, was taken for the copy, so
// that no look read it as an edit, it reached no other copy, and the next --full made the file a conflict. The copy is
// now recorded from the look right after its rename (specs.md §17.4, the maintainer's remedy, 2026-12-02): such a write
// reads as an edit at the next look, a modification, and reaches the other copy, whose version before goes to the trash.
func TestARestoreToReadsAWriteAfterItsRenameAsAnEdit(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "a", "x")
	}
	b.scan(true)
	s, err := trash.Open(t.Context(), b.db, b.config, b, true)
	if err != nil {
		t.Fatal(err)
	}
	var pruned []trash.PruneItem
	if _, err := s.Prune(t.Context(), func(i *trash.PruneItem) error { pruned = append(pruned, *i); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if len(pruned) != 1 || pruned[0].Disk != "t3" || pruned[0].Outcome != trash.OutcomeTrashed {
		t.Fatalf("%+v", pruned)
	}
	// t1's copy goes behind Atoll's back, and the entry of t3's trash is restored there; the user writes into it once
	// it has its name, before the restore's syncs, until its change time moves, as it may not within a clock tick.
	b.remove("t1", "a")
	b.at["moved"] = func() { b.changeAgain("t1", "a", "y") }
	s, err = trash.Open(t.Context(), b.db, b.config, b, true)
	if err != nil {
		t.Fatal(err)
	}
	var outcomes []string
	if _, err := s.RestoreTo(t.Context(), "a", "t1", func(i *trash.EntryItem) error { outcomes = append(outcomes, i.Outcome); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if len(outcomes) != 1 || outcomes[0] != trash.OutcomeRestored || b.read("t1", "a") != "y" {
		t.Fatalf("%v; t1 holds %q", outcomes, b.read("t1", "a"))
	}
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't1' AND created_by = 'user' AND verified_ns IS NULL AND ctime_ns <> ?", b.ctimeOf("t1", "a")); got != 1 {
		t.Errorf("t1's row is the look after the write: %s", b.filesLine())
	}
	b.now = b.ctimeOf("t1", "a") + settleNS
	out := b.pass()
	if !slices.Contains(out.Decisions, Decision{Path: "a", Kind: "modified"}) {
		t.Errorf("the write did not read as a modification: %+v, %+v", out.Decisions, out.Operations)
	}
	if b.read("t2", "a") != "y" {
		t.Errorf("t2 holds %q", b.read("t2", "a"))
	}
	if got := b.count("SELECT count(*) FROM trash WHERE disk_id = 't2' AND reason = 'overwritten'"); got != 1 {
		t.Errorf("%d versions before in t2's trash", got)
	}
	b.scan(true)
	if got := b.text("SELECT state FROM files"); got != "ok" {
		t.Errorf("the file is %s", got)
	}
	if b.read("t1", "a") != "y" || b.read("t2", "a") != "y" {
		t.Errorf("t1 holds %q, t2 %q", b.read("t1", "a"), b.read("t2", "a"))
	}
}

// The copy an atoll trash restore puts back in place, on its entry's own disk, is no copy a restore to another disk
// made: set aside as that one is, a user copy no read has verified beside the file's other copies, and written into,
// it is a conflict as any copy set aside, every version kept where it is (specs.md §7, §15.4). The maintainer's
// decision of 2026-12-10 keeps a write an edit for the copy --to makes alone; whether the one put back in place
// follows it is his to confirm.
func TestARestoreInPlaceWrittenIntoWhileSetAsideIsAConflict(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "a", "x")
	}
	b.scan(true)
	s, err := trash.Open(t.Context(), b.db, b.config, b, true)
	if err != nil {
		t.Fatal(err)
	}
	var pruned []trash.PruneItem
	if _, err := s.Prune(t.Context(), func(i *trash.PruneItem) error { pruned = append(pruned, *i); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if len(pruned) != 1 || pruned[0].Disk != "t3" || pruned[0].Outcome != trash.OutcomeTrashed {
		t.Fatalf("%+v", pruned)
	}
	if s, err = trash.Open(t.Context(), b.db, b.config, b, true); err != nil {
		t.Fatal(err)
	}
	var outcomes []string
	if _, err := s.Restore(t.Context(), "a", func(i *trash.EntryItem) error { outcomes = append(outcomes, i.Outcome); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if len(outcomes) != 1 || outcomes[0] != trash.OutcomeRestored {
		t.Fatalf("%v", outcomes)
	}
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't3' AND created_by = 'user' AND verified_ns IS NULL AND state = 'ok'"); got != 1 {
		t.Fatalf("t3's copy is not a user copy no read has verified: %s", b.filesLine())
	}
	b.changeAgain("t3", "a", "y")
	b.pass()
	b.now = max(b.now, b.ctimeOf("t3", "a")+settleNS)
	out := b.pass()
	if !slices.Contains(out.Decisions, Decision{Path: "a", Kind: "conflict"}) {
		t.Errorf("the write did not read as a conflict: %+v, %+v", out.Decisions, out.Operations)
	}
	if got := b.text("SELECT state FROM files"); got != "conflict" {
		t.Errorf("the file is %s", got)
	}
	if b.read("t1", "a") != "x" || b.read("t2", "a") != "x" || b.read("t3", "a") != "y" {
		t.Errorf("t1 holds %q, t2 %q, t3 %q", b.read("t1", "a"), b.read("t2", "a"), b.read("t3", "a"))
	}
	if got := b.count("SELECT count(*) FROM trash WHERE reason = 'overwritten'"); got != 0 {
		t.Errorf("%d versions sent to a trash as overwritten, want none", got)
	}
}

// The first limit of the fix of flaws 1 and 2 (TODO.md, 2026-11-19). A copy left planned at its name, Atoll killed once
// the copy has its name or its disk lost then, and the user renames the file's other copy before the reprise finishes
// it: the reprise records the copy first seen now, at or after the time the clock of the copy that moved began. The
// decision Rename took it for a file made at the old name since the file left it, and parted it as a file of its own,
// which the plan then copied back to the disk the user renamed it on: two files, four copies. A copy Atoll made follows
// its file whenever it was first seen (specs.md §15.12, the maintainer's remedy, 2026-12-02): one file at b, its copy
// on t2 renamed there.
func TestARenameReachesACopyItsRepriseFinishes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		leave func(b *bench)
		away  bool
	}{
		{"killed at moved", func(b *bench) { b.replicateStopping("a", "moved") }, false},
		{"killed at source-synced", func(b *bench) { b.replicateStopping("a", "source-synced") }, false},
		{"lost after the rename", leftPlanned[1].leave, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := replicatePool(t)
			tc.leave(b)
			if tc.away {
				b.gone[b.dirs["t2"]] = true
			}
			b.rename("t1", "a", "b")
			for range 2 {
				b.settle()
			}
			delete(b.gone, b.dirs["t2"])
			b.settle()
			b.now += settleNS
			b.settle()
			if got := b.filesLine(); got != "b:t1/ok/user b:t2/ok/atoll" {
				t.Errorf("the files are %s", got)
			}
			if got := b.holding("a"); got != "" {
				t.Errorf("the old name is back on %s", got)
			}
			if got := b.holding("b"); got != "t1 t2 " {
				t.Errorf("b is on %s", got)
			}
		})
	}
}

// The same with no crash and no disk lost, found on 2026-12-02 while the first limit was looked at again. A file with
// two copies, a third wanted; the user renames one of them directly on its disk. The pass that first finds it moved
// decides nothing yet, as its clock waits the debounce, and runs the copy the plan wants from the copy that did not move,
// at the file's path in the catalog, the old one: that copy is first seen then, at or after the time the clock began.
// The next pass's Rename parted it as a file of its own, which the plan copied to every disk: the old name was back on
// all three, beside the new. It follows its file now, as any copy Atoll made (specs.md §15.12): one file at b, on the
// three disks.
func TestARenameReachesACopyMadeWhileItsClockRuns(t *testing.T) {
	for _, on := range []string{"t1", "t3"} {
		t.Run("renamed on "+on, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nreplicas = 2\n", "t1", "t2", "t3")
			b.write("t1", "a", "content")
			b.write("t3", "a", "content")
			b.scan(true)
			b.now += settleNS
			b.rename(on, "a", "b")
			if out := b.pass(); len(out.Decisions) != 0 || len(out.Operations) != 1 || out.Operations[0].Outcome != OutcomeReplicated {
				t.Fatalf("the first pass: %+v, %+v", out.Decisions, out.Operations)
			}
			b.settle()
			b.now += settleNS
			b.settle()
			if got := b.filesLine(); got != "b:t1/ok/user b:t2/ok/atoll b:t3/ok/user" {
				t.Errorf("the files are %s", got)
			}
			if got := b.holding("a"); got != "" {
				t.Errorf("the old name is back on %s", got)
			}
		})
	}
}

// The second limit of the fix of flaws 1 and 2 (TODO.md, 2026-11-19). atoll scan, which resolves nothing, walked a disk
// where a copy is left planned at its name, back read-only or before it goes away again, and recorded Atoll's copy as a
// user's new copy: the pending copy and its running job went with it, where specs.md §14.1 keeps them for the reprise.
// The file's decisions then waited for nothing: the user deleted its other copy, and as Atoll's copy, then a user copy
// never read, was no peer, the decision was Kept; back and writable, the reprise finished the copy with no job, and the
// plan copied the file again: the file the user deleted was back on both disks. A scan now records nothing a name left
// planned holds, as a pass does, and no walk takes a running job away (the maintainer's remedy, 2026-12-02): the
// deletion waits for the reprise, and then reaches the copy, to the trash.
func TestAScanLeavesARunningJobForItsReprise(t *testing.T) {
	for _, tc := range []struct {
		name string
		then func(b *bench)
	}{
		{"read-only", func(*bench) {}},
		{"away again", func(b *bench) {
			delete(b.ro, b.dirs["t2"])
			b.gone[b.dirs["t2"]] = true
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := replicatePool(t)
			b.awayThenReadOnly()
			b.scan(false)
			if got := b.jobsLine() + " " + b.filesLine(); got != "replicate:t2/running a:t1/ok/user a:t2/pending/atoll" {
				t.Errorf("after the scan: %s", got)
			}
			tc.then(b)
			b.remove("t1", "a")
			for range 3 {
				b.settle()
			}
			delete(b.ro, b.dirs["t2"])
			delete(b.gone, b.dirs["t2"])
			b.settle()
			b.now += settleNS
			b.settle()
			if got := b.filesLine(); got != "" {
				t.Errorf("the file the user deleted is back: %s", got)
			}
			if got := b.holding("a"); got != "" {
				t.Errorf("a is on %s", got)
			}
			if got := b.count("SELECT count(*) FROM trash WHERE disk_id = 't2' AND reason = 'deleted'"); got != 1 {
				t.Errorf("%d copies in the trash of t2", got)
			}
		})
	}
}

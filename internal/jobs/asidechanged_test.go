package jobs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/config"
)

// broughtOnADiskAdded gives a pool whose file a, t1's, read and verified, has on t2, a disk added since, a copy of its
// size holding text, born before: the walk records it ok and unverified, and it is set aside (specs.md §7, §15.10).
func broughtOnADiskAdded(t *testing.T, text string) *bench {
	t.Helper()
	b := newBench(t, "t1", "t2")
	b.write("t2", "a", text)
	// The kernel dates a creation to its clock's tick, 1 to 4 ms.
	time.Sleep(20 * time.Millisecond)
	b.write("t1", "a", "version 2")
	b.withoutDisk("t2")
	b.scan(true)
	b.reconfigure("")
	b.scan(false)
	// A change in the tick the walk looked in is no user's, as its time says nothing of which came first (flaw 94, the
	// look's time): what a test changes next comes a tick later.
	pastTick()
	if got := b.text("SELECT group_concat(c, ' ') FROM (SELECT disk_id || ':' || state || ':' || (verified_ns IS NOT NULL) AS c FROM copies ORDER BY disk_id)"); got != "t1:ok:1 t2:ok:0" {
		t.Fatalf("copies %s, want t1's verified and t2's ok, never read", got)
	}
	if got := b.text("SELECT state FROM files"); got == "conflict" {
		t.Fatal("the file is in conflict before anything changed")
	}
	return b
}

// decided runs the pass that finds a change of the copy on a disk, then one once that change is due.
func (b *bench) decided(id string) {
	b.t.Helper()
	b.pass()
	b.now = max(b.now, b.ctimeOf(id, "a")+settleNS)
	b.pass()
}

// keptApart checks that the pool's version and the one a disk added brought are both where they were, nothing in a
// trash and no job to send anything there.
func (b *bench) keptApart(t2 string) {
	b.t.Helper()
	if got := b.text("SELECT state || ':' || original_disk FROM files"); got != "conflict:t1" {
		b.t.Errorf("the file is %s, want a conflict that keeps t1's copy its original: copies %s, jobs %s", got, copiesOf(b), jobsOf(b))
	}
	if trashed, jobs := b.count("SELECT count(*) FROM trash"), b.count("SELECT count(*) FROM jobs WHERE kind = 'trash'"); trashed != 0 || jobs != 0 {
		b.t.Errorf("%d entries in a trash and %d trash jobs, want none: jobs %s", trashed, jobs, jobsOf(b))
	}
	if got := b.readMedia("t1", "a"); got != "version 2" {
		b.t.Errorf("t1 holds %q, want the pool's version", got)
	}
	if got := b.readMedia("t2", "a"); got != t2 {
		b.t.Errorf("t2 holds %q, want %q", got, t2)
	}
}

// A copy set aside whose mode changes, an older version of the file's size a disk added brought: read, it holds
// another content than the file's, and nothing says that it held the file's before, as no read ever verified it and
// nothing but its metadata moved. The file is a conflict, both versions kept where they are (the maintainer's decision
// of 2026-12-09; specs.md §7, §15.4). It was a modification: the pool's verified copy went to the trash, made again
// from the older version.
func TestAChangedCopySetAsideOfAnotherContentIsAConflict(t *testing.T) {
	b := broughtOnADiskAdded(t, "version 1")
	b.chmod("t2", "a", 0o600, 0o640)
	b.decided("t2")
	b.keptApart("version 1")
}

// The same copy holding the file's content: its change is of the metadata alone, as for any copy, and no conflict.
func TestAChangedCopySetAsideOfTheFilesContentIsMetadata(t *testing.T) {
	b := broughtOnADiskAdded(t, "version 2")
	mode := b.chmod("t2", "a", 0o600, 0o640)
	b.decided("t2")
	if got := b.text("SELECT state FROM files"); got == "conflict" {
		t.Fatalf("the file is in conflict: copies %s", copiesOf(b))
	}
	if got := b.count("SELECT count(*) FROM trash"); got != 0 {
		t.Errorf("%d entries in a trash, want none", got)
	}
	if got := b.modeOf("t1", "a"); got != int64(mode) {
		t.Errorf("t1's copy has mode %o, want the mode t2's was given, %o", got, mode)
	}
}

// neverReadBesideADiskAdded gives a pool whose file a, t1's, was never read, so with no hash, and on t2, a disk added
// since, a copy of its size holding text, born before, set aside; with more, t3 holds the pool's version as t1 does.
func neverReadBesideADiskAdded(t *testing.T, text string, more bool) *bench {
	t.Helper()
	ids := []string{"t1", "t2"}
	want := "t1:ok:0 t2:ok:0"
	if more {
		ids, want = append(ids, "t3"), want+" t3:ok:0"
	}
	b := newBench(t, ids...)
	b.write("t2", "a", text)
	// The kernel dates a creation to its clock's tick, 1 to 4 ms.
	time.Sleep(20 * time.Millisecond)
	b.write("t1", "a", "version 2")
	if more {
		b.write("t3", "a", "version 2")
	}
	b.withoutDisk("t2")
	b.scan(false)
	b.reconfigure("")
	b.scan(false)
	// A change in the tick the walk looked in is no user's, as its time says nothing of which came first (flaw 94, the
	// look's time): what a test changes next comes a tick later.
	pastTick()
	if got := b.text("SELECT group_concat(c, ' ') FROM (SELECT disk_id || ':' || state || ':' || (verified_ns IS NOT NULL) AS c FROM copies ORDER BY disk_id)"); got != want {
		t.Fatalf("copies %s, want %s, none ever read", got, want)
	}
	if got := b.text("SELECT state || ':' || (blake3 IS NULL) FROM files"); got != "ok:1" && got != "degraded:1" {
		t.Fatalf("the file is %s, want one in no conflict, with no hash", got)
	}
	return b
}

// A file never read has no hash: a changed copy of it is compared with another copy. Where the only other copy that
// can be read is one set aside, an older version a disk added brought, another content than it is a conflict, every
// version kept where it is (the maintainer, 2026-12-10, for observation 18 of conformance/models/README.md; specs.md
// §7, §15.4). It was a modification: the copy set aside went to the trash, and a copy of the pool's version on a disk
// away would have with it.
func TestAFileNeverReadComparedWithACopySetAsideIsAConflict(t *testing.T) {
	b := neverReadBesideADiskAdded(t, "version 1", false)
	b.chmod("t1", "a", 0o600, 0o640)
	b.decided("t1")
	b.settle()
	b.keptApart("version 1")
}

// The same content: metadata only, as against any reference, and the file takes that hash.
func TestAFileNeverReadOfTheContentOfACopySetAsideIsMetadata(t *testing.T) {
	b := neverReadBesideADiskAdded(t, "version 2", false)
	mode := b.chmod("t1", "a", 0o600, 0o640)
	b.decided("t1")
	if got := b.text("SELECT state || ':' || (blake3 IS NOT NULL) FROM files"); got != "ok:1" && got != "degraded:1" {
		t.Fatalf("the file is %s, want one in no conflict, with a hash: copies %s", got, copiesOf(b))
	}
	if got := b.count("SELECT count(*) FROM trash"); got != 0 {
		t.Errorf("%d entries in a trash, want none", got)
	}
	if got := b.modeOf("t2", "a"); got != int64(mode) {
		t.Errorf("t2's copy has mode %o, want the mode t1's was given, %o", got, mode)
	}
}

// A copy that is not set aside is the reference first, though the copy set aside comes before it by position: the
// changed copy holds what t3 holds, metadata only, and the copy a disk added brought is neither read nor made stale.
func TestAFileNeverReadIsComparedWithACopyThatIsNotSetAsideFirst(t *testing.T) {
	b := neverReadBesideADiskAdded(t, "version 1", true)
	b.chmod("t1", "a", 0o600, 0o640)
	b.decided("t1")
	if got := b.text("SELECT state || ':' || original_disk || ':' || (blake3 IS NOT NULL) FROM files"); got != "ok:t1:1" {
		t.Fatalf("the file is %s, want ok, t1's copy its original, with a hash: copies %s", got, copiesOf(b))
	}
	if got := b.text("SELECT group_concat(c, ' ') FROM (SELECT disk_id || ':' || state || ':' || (verified_ns IS NOT NULL) AS c FROM copies ORDER BY disk_id)"); got != "t1:ok:1 t2:ok:0 t3:ok:1" {
		t.Errorf("copies %s, want t1's and t3's verified and t2's as it was, never read", got)
	}
	if trashed, jobs := b.count("SELECT count(*) FROM trash"), b.count("SELECT count(*) FROM jobs WHERE kind = 'trash'"); trashed != 0 || jobs != 0 {
		t.Errorf("%d entries in a trash and %d trash jobs, want none: jobs %s", trashed, jobs, jobsOf(b))
	}
	if got := b.readMedia("t2", "a"); got != "version 1" {
		t.Errorf("t2 holds %q, want what the disk added brought", got)
	}
}

// A copy set aside that was touched, written, to the file's size or another, or replaced by another file: a conflict
// too, both versions kept where they are (the maintainer's decision of 2026-12-10; specs.md §7, §15.4). Nothing says
// what it held before, whatever moved: it was a modification, and a touch of an older version a disk added brought, or
// a program that wrote into it, sent the pool's verified copy to the trash, made again from it.
func TestACopySetAsideTouchedWrittenOrReplacedIsAConflict(t *testing.T) {
	for _, how := range []string{"touched", "written at its size", "written longer", "replaced"} {
		b := broughtOnADiskAdded(t, "version 1")
		full := filepath.Join(b.dirs["t2"], "media", "a")
		want := "a third, longer version"
		switch how {
		case "touched":
			want = "version 1"
			at := time.Unix(0, b.now).Add(time.Hour)
			if err := os.Chtimes(full, at, at); err != nil {
				t.Fatal(err)
			}
		case "written at its size":
			want = "version 3"
			b.changeAgain("t2", "a", want)
		case "written longer":
			b.changeAgain("t2", "a", want)
		default:
			if err := os.WriteFile(full+".new", []byte(want), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(full+".new", full); err != nil {
				t.Fatal(err)
			}
		}
		b.decided("t2")
		for range 3 {
			b.settle()
		}
		t.Run(how, func(t *testing.T) {
			b.t = t
			b.keptApart(want)
		})
	}
}

// A pass that cannot ask the journal whether a changed copy set aside is one a restore to another disk made stops
// there, with nothing decided of the file: taken for one that is, the older version would go over the pool's copies;
// for one that is not, a user's edit of a version they chose would wait in a conflict.
func TestAPassStopsWhenTheJournalCannotTellOfACopySetAside(t *testing.T) {
	b := broughtOnADiskAdded(t, "version 1")
	// An operation that made t2's copy, and a restore event no reader can parse: the question fails.
	b.exec(`INSERT INTO ops(disk_id, kind, path, path2, file_key, started_ns, state)
		SELECT 't2', 'create', CAST('a' AS BLOB), CAST('9.part' AS BLOB), file_key, 1, 'done' FROM copies WHERE disk_id = 't2'`)
	b.exec("INSERT INTO events(ts_ns, level, kind, data) VALUES (0, 'info', 'restore', '{')")
	b.changeAgain("t2", "a", "version 3")
	b.now = max(b.now, b.ctimeOf("t2", "a")+settleNS)
	const rows = "SELECT f.state || ':' || f.original_disk || ' ' || group_concat(c.disk_id || ':' || c.state || ':' || (c.verified_ns IS NOT NULL), ' ') FROM files f JOIN copies c ON c.file_id = f.id"
	before := b.text(rows)
	out, err := RunLaterOn(t.Context(), b.db, b.config, b, true, nil, nil, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "journal") {
		t.Fatalf("the pass went on: %+v, %v", out, err)
	}
	if got := b.text(rows); got != before {
		t.Errorf("the file and its copies are %s, want them as they were, %s", got, before)
	}
	if trashed, jobs := b.count("SELECT count(*) FROM trash"), b.count("SELECT count(*) FROM jobs WHERE kind = 'trash'"); trashed != 0 || jobs != 0 {
		t.Errorf("%d entries in a trash and %d trash jobs, want none", trashed, jobs)
	}
}

// The pool's own copy and the copy set aside written to one new content: a modification, and the copy set aside
// holds the file's version too, nothing to the trash.
func TestACopySetAsideChangedAsThePoolsCopyIsAModification(t *testing.T) {
	b := broughtOnADiskAdded(t, "version 1")
	b.changeAgain("t1", "a", "a third, longer version")
	b.changeAgain("t2", "a", "a third, longer version")
	b.pass()
	b.now = max(b.now, b.ctimeOf("t1", "a")+settleNS, b.ctimeOf("t2", "a")+settleNS)
	b.pass()
	if got := b.text("SELECT state FROM files"); got == "conflict" {
		t.Fatalf("the file is in conflict: copies %s", copiesOf(b))
	}
	if got := b.text("SELECT size FROM files"); got != "23" {
		t.Errorf("the file's size is %s, want the new version's: copies %s", got, copiesOf(b))
	}
	if got := b.count("SELECT count(*) FROM trash"); got != 0 {
		t.Errorf("%d entries in a trash, want none", got)
	}
}

// besideADiskOut gives broughtOnADiskAdded's pool once t1, the pool's disk, is failed or retired, and a pass has found
// it so: t2's copy, which a disk added brought, is then the only one that counts, set aside no more for the original,
// the plan and the level (specs.md §7), each row as it was.
func besideADiskOut(t *testing.T, text, how string) *bench {
	t.Helper()
	b := broughtOnADiskAdded(t, text)
	switch how {
	case "failed":
		b.config.Disks[0].State = config.DiskFailed
	case "retired":
		b.withoutDisk("t1")
	}
	b.pass()
	if got := b.text("SELECT state FROM disks WHERE id = 't1'"); got != how {
		t.Fatalf("t1 is %s, want %s", got, how)
	}
	if got := b.text("SELECT group_concat(c, ' ') FROM (SELECT disk_id || ':' || state || ':' || (verified_ns IS NOT NULL) AS c FROM copies ORDER BY disk_id)"); got != "t1:ok:1 t2:ok:0" {
		t.Fatalf("copies %s, want each as it was", got)
	}
	return b
}

// For the decision of a change of it, a copy a disk added brought stays set aside while a copy that is not one has a
// row that holds the file, whatever its disk's state (specs.md §15.4; the maintainer, 2026-12-10, for observation 19
// of conformance/models/README.md). The pool's disk failed, or retired, a chmod of that copy is read against the
// file's hash: another content, and the file is a conflict, every row as it was. It was a modification: the copy of
// the pool's version stale, to go to the trash and be made again from the older version should its disk come back.
func TestACopySetAsideBesideADiskFailedOrRetiredChangedIsAConflict(t *testing.T) {
	for _, how := range []string{"failed", "retired"} {
		t.Run(how, func(t *testing.T) {
			b := besideADiskOut(t, "version 1", how)
			b.chmod("t2", "a", 0o600, 0o640)
			b.decided("t2")
			if got := b.text("SELECT state FROM files"); got != "conflict" {
				t.Errorf("the file is %s, want a conflict: copies %s, jobs %s", got, copiesOf(b), jobsOf(b))
			}
			if got := b.text("SELECT group_concat(c, ' ') FROM (SELECT disk_id || ':' || state AS c FROM copies ORDER BY disk_id)"); got != "t1:ok t2:ok" {
				t.Errorf("copies %s, want t1's and t2's as they were, none stale", got)
			}
			if trashed, jobs := b.count("SELECT count(*) FROM trash"), b.count("SELECT count(*) FROM jobs WHERE kind = 'trash'"); trashed != 0 || jobs != 0 {
				t.Errorf("%d entries in a trash and %d trash jobs, want none: jobs %s", trashed, jobs, jobsOf(b))
			}
			if got := b.readMedia("t2", "a"); got != "version 1" {
				t.Errorf("t2 holds %q, want what the disk added brought", got)
			}
		})
	}
}

// The same copy holding the file's content: read, its change is of the metadata alone, as for any copy, and the read
// verifies it. The failed disk's copy, which the new mode cannot reach, is another matter (specs.md §15.4).
func TestACopySetAsideBesideAFailedDiskOfTheFilesContentIsMetadata(t *testing.T) {
	b := besideADiskOut(t, "version 2", "failed")
	b.chmod("t2", "a", 0o600, 0o640)
	b.decided("t2")
	if got := b.text("SELECT state FROM files"); got == "conflict" {
		t.Fatalf("the file is in conflict: copies %s", copiesOf(b))
	}
	if got := b.text("SELECT state || ':' || (verified_ns IS NOT NULL) FROM copies WHERE disk_id = 't2'"); got != "ok:1" {
		t.Errorf("t2's copy is %s, want it ok and verified by the read", got)
	}
}

// Another copy of the file is changed, at its size or at another, beside a copy set aside that no read saw: that copy is
// read before the change makes it stale (the maintainer, 2026-12-18, "unread-looked", for observation 24 of
// conformance/models/README.md; specs.md §15.4). An older version a disk added brought makes a conflict, every version
// where it is, where it went to the trash, overwritten, with nothing said; the pool's version goes as any other copy.
func TestAChangeReadsTheCopySetAsideItWouldMakeStale(t *testing.T) {
	for _, written := range []string{"version 3", "another version"} {
		t.Run("an older version, "+written, func(t *testing.T) {
			b := broughtOnADiskAdded(t, "version 1")
			b.write("t1", "a", written)
			b.decided("t1")
			b.settle()
			if got := b.text("SELECT state FROM files"); got != "conflict" {
				t.Errorf("the file is %s, want a conflict: copies %s, jobs %s", got, copiesOf(b), jobsOf(b))
			}
			if n := b.count("SELECT count(*) FROM trash"); n != 0 {
				t.Errorf("%d entries in a trash, want none", n)
			}
			if t1, t2 := b.readMedia("t1", "a"), b.readMedia("t2", "a"); t1 != written || t2 != "version 1" {
				t.Errorf("t1 holds %q and t2 %q, want each its own", t1, t2)
			}
		})
		t.Run("the pool's version, "+written, func(t *testing.T) {
			b := broughtOnADiskAdded(t, "version 2")
			b.write("t1", "a", written)
			b.decided("t1")
			b.settle()
			if got := b.text("SELECT state FROM files"); got == "conflict" {
				t.Errorf("the file is in conflict: copies %s", copiesOf(b))
			}
			if n := b.count("SELECT count(*) FROM trash WHERE reason = 'overwritten'"); n != 1 {
				t.Errorf("%d entries overwritten in a trash, want t2's", n)
			}
			if got := b.readMedia("t1", "a"); got != written {
				t.Errorf("t1 holds %q, want %q", got, written)
			}
		})
	}
}

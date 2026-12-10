package jobs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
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

// A copy set aside that was written, to the file's size or another, or replaced by another file: a modification as
// for any copy, as it was, the pool's copy stale and made again from it. Its modification time moved, or it is another
// file: what a user wrote there is theirs, on whatever it was written (specs.md §15.4, whose limit this is for a
// touch).
func TestACopySetAsideWrittenOrReplacedIsAModification(t *testing.T) {
	for _, how := range []string{"written at its size", "written longer", "replaced"} {
		b := broughtOnADiskAdded(t, "version 1")
		want := "a third, longer version"
		switch how {
		case "written at its size":
			want = "version 3"
			b.changeAgain("t2", "a", want)
		case "written longer":
			b.changeAgain("t2", "a", want)
		default:
			full := filepath.Join(b.dirs["t2"], "media", "a")
			if err := os.WriteFile(full+".new", []byte(want), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(full+".new", full); err != nil {
				t.Fatal(err)
			}
		}
		b.decided("t2")
		if got := b.text("SELECT state FROM files"); got == "conflict" {
			t.Fatalf("%s: the file is in conflict: copies %s", how, copiesOf(b))
		}
		for range 3 {
			b.settle()
		}
		if t1, trashed := b.readMedia("t1", "a"), b.count("SELECT count(*) FROM trash WHERE disk_id = 't1' AND reason = 'overwritten'"); t1 != want || trashed != 1 {
			t.Errorf("%s: t1 holds %q, %d of its versions in its trash: copies %s", how, t1, trashed, copiesOf(b))
		}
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

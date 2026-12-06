package jobs

import (
	"slices"
	"testing"
)

// racy-conflict (the maintainer, 2026-12-05), which replaced coarse-conflict: an edit in place made within the disk's
// time precision, as on an ext4 made with 128-byte inodes, or within the kernel's tick, of a copy's last change, keeping
// its size and modification time, leaves every time its row has (flaw 31 of the TLA+ models). A mismatch in a copy whose
// last verification began less than a second and that precision after its change time, or on a disk whose precision no
// check read, is a conflict, every version kept, nothing written, with integrity.auto_repair or without; in a copy
// verified long after its last change, in the same run, rot is corrupt and repaired or moved to the trash as before
// (specs.md §10, §16).
func TestAMismatchWhoseTimesDoNotVouchIsAConflict(t *testing.T) {
	for _, config := range []string{"", "[integrity]\nauto_repair = false\n"} {
		for _, tc := range []struct {
			precision, after int64
		}{
			{1_000_000_000, 1_999_999_999}, // whole seconds, a nanosecond short of a second and that precision
			{0, 3_600_000_000_000},         // a precision no check read, however long after
			{1, 1_000_000_000},             // nanoseconds, a second after: the kernel's tick
		} {
			b := newBenchWith(t, config, "t1", "t2")
			b.precision["t2"] = tc.precision
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "a.mkv", "a film")
				b.write(id, "b.mkv", "another film")
			}
			b.scan(true)
			b.now += int64(month)
			// An edit on t2, verified that soon after its last change, and rot on t1, verified long after, each as its
			// look leaves it.
			b.rot("t2", "a.mkv", "a FILM")
			b.exec("UPDATE copies SET verify_began_ns = ctime_ns + ? WHERE disk_id = 't2'", tc.after)
			b.rot("t1", "b.mkv", "another filM")
			out := b.scrub(ScrubOptions{Apply: true, Quarantine: true})
			t1, t2 := diskOf(out, "t1"), diskOf(out, "t2")
			if !slices.Equal(t2.Conflict, []string{"a.mkv"}) || len(t2.Corrupt) != 0 || len(t2.Repaired) != 0 || len(t2.Quarantined) != 0 || len(t2.Kept) != 0 {
				t.Errorf("%q, %+v: t2 %+v", config, tc, *t2)
			}
			if got := b.read("t2", "a.mkv"); got != "a FILM" {
				t.Errorf("%q, %+v: the edit on t2 now holds %q", config, tc, got)
			}
			if got := b.text("SELECT state FROM files WHERE CAST(lpath AS TEXT) = 'a.mkv'"); got != "conflict" {
				t.Errorf("%q, %+v: a.mkv is %s", config, tc, got)
			}
			if n := b.count("SELECT count(*) FROM trash WHERE disk_id = 't2'"); n != 0 {
				t.Errorf("%q, %+v: %d entries in t2's trash", config, tc, n)
			}
			mended := t1.Repaired
			if config != "" {
				mended = t1.Quarantined
			}
			if !slices.Equal(t1.Corrupt, []string{"b.mkv"}) || !slices.Equal(mended, []string{"b.mkv"}) || len(t1.Conflict) != 0 {
				t.Errorf("%q, %+v: t1 %+v", config, tc, *t1)
			}
			if config == "" && b.read("t1", "b.mkv") != "another film" {
				t.Errorf("%q, %+v: the rot on t1 is not repaired: %q", config, tc, b.read("t1", "b.mkv"))
			}
		}
	}
}

// racy-conflict on a disk that holds a time to the second: rot in a copy whose last verification began a second and
// that precision after its change time is rot, corrupt and repaired, as an edit since that read began would have moved
// its change time (specs.md §16). coarse-conflict made it a conflict.
func TestRotOnACoarseDiskVerifiedLongAfterIsRepaired(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.precision["t2"] = 1_000_000_000
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a.mkv", "a film")
	}
	b.scan(true)
	b.now += int64(month)
	b.rot("t2", "a.mkv", "a FILM")
	b.exec("UPDATE copies SET verify_began_ns = ctime_ns + 2000000000 WHERE disk_id = 't2'")
	out := b.scrub(ScrubOptions{Apply: true, Quarantine: true})
	if t2 := diskOf(out, "t2"); !slices.Equal(t2.Corrupt, []string{"a.mkv"}) || !slices.Equal(t2.Repaired, []string{"a.mkv"}) || len(t2.Conflict) != 0 {
		t.Errorf("t2 %+v", *t2)
	}
	if got := b.read("t2", "a.mkv"); got != "a film" {
		t.Errorf("t2 holds %q", got)
	}
}

// A copy a scrub found corrupt, and left in the root, as a disk that may only be read leaves it, is taken again by a
// later scrub. When its times do not vouch for it since the read that last verified it began, as a row from before
// migration 0030 on a disk that holds its times to the second, or a row whose change time a repair that stopped moved,
// an edit made since within that precision of its last change cannot be told from the rot: it is read as it is, and its
// file is a conflict, nothing written, never repaired (specs.md §16, §16.1).
func TestACorruptCopyTakenAgainWhoseTimesDoNotVouchIsAConflict(t *testing.T) {
	for _, config := range []string{"", "[integrity]\nauto_repair = false\n"} {
		for _, tc := range []struct {
			name      string
			precision int64
			began     string
		}{
			{"a row from before migration 0030, on a coarse disk", 1_000_000_000, "NULL"},
			{"a change time moved since the read began", 1, "ctime_ns - 1"},
		} {
			b := newBenchWith(t, config, "t1", "t2")
			b.write("t1", "a.mkv", "a film")
			b.write("t2", "a.mkv", "a film")
			b.scan(true)
			b.now += int64(month)
			b.rot("t2", "a.mkv", "a FILM")
			b.ro[b.dirs["t2"]] = true
			if out := b.scrub(ScrubOptions{Apply: true, Quarantine: true}); !slices.Equal(diskOf(out, "t2").Kept, []string{"a.mkv"}) {
				t.Fatalf("%q, %s: %+v", config, tc.name, *diskOf(out, "t2"))
			}
			delete(b.ro, b.dirs["t2"])
			b.precision["t2"] = tc.precision
			b.rot("t2", "a.mkv", "A FILM")
			b.exec("UPDATE copies SET verify_began_ns = " + tc.began + " WHERE disk_id = 't2'")
			// Read as a version once the edit is settle old, as a copy still being written is none yet (specs.md §15.4).
			if at := b.ctimeOf("t2", "a.mkv") + settleNS; at > b.now {
				b.now = at
			}
			out := b.scrub(ScrubOptions{Apply: true, Quarantine: true})
			t2 := diskOf(out, "t2")
			if !slices.Equal(t2.Again, []string{"a.mkv"}) || !slices.Equal(t2.Conflict, []string{"a.mkv"}) || len(t2.Repaired) != 0 || len(t2.Quarantined) != 0 {
				t.Errorf("%q, %s: %+v", config, tc.name, *t2)
			}
			if got := b.read("t2", "a.mkv"); got != "A FILM" {
				t.Errorf("%q, %s: the edit on t2 now holds %q", config, tc.name, got)
			}
			if got := b.text("SELECT state FROM files WHERE CAST(lpath AS TEXT) = 'a.mkv'"); got != "conflict" {
				t.Errorf("%q, %s: a.mkv is %s", config, tc.name, got)
			}
			if n := b.count("SELECT count(*) FROM trash"); n != 0 {
				t.Errorf("%q, %s: %d entries in the trash", config, tc.name, n)
			}
		}
		// One that holds its file's content after all is verified, as on any disk, by a read that began before it.
		b2 := newBenchWith(t, config, "t1", "t2")
		b2.write("t1", "a.mkv", "a film")
		b2.write("t2", "a.mkv", "a film")
		b2.scan(true)
		b2.now += int64(month)
		b2.rot("t2", "a.mkv", "a FILM")
		b2.ro[b2.dirs["t2"]] = true
		b2.scrub(ScrubOptions{Apply: true, Quarantine: true})
		delete(b2.ro, b2.dirs["t2"])
		b2.precision["t2"] = 1_000_000_000
		b2.rot("t2", "a.mkv", "a film")
		b2.exec("UPDATE copies SET verify_began_ns = NULL WHERE disk_id = 't2'")
		b2.scrub(ScrubOptions{Apply: true, Quarantine: true})
		if got := b2.text("SELECT state || ' ' || (verified_ns IS NOT NULL) || ' ' || (verify_began_ns <= verified_ns) FROM copies WHERE disk_id = 't2'"); got != "ok 1 1" {
			t.Errorf("%q: put right, the copy on t2 is %s", config, got)
		}
	}
}

// racy-conflict: a corrupt copy taken again whose times vouch for it since the read that last verified it began, its
// precision known since to be a second, is repaired as any other: that read began long after its last change, and an
// edit since would have moved its change time (specs.md §16, §16.1).
func TestACorruptCopyTakenAgainWhoseTimesVouchIsRepaired(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a.mkv", "a film")
	b.write("t2", "a.mkv", "a film")
	b.scan(true)
	b.now += int64(month)
	b.rot("t2", "a.mkv", "a FILM")
	b.ro[b.dirs["t2"]] = true
	if out := b.scrub(ScrubOptions{Apply: true, Quarantine: true}); !slices.Equal(diskOf(out, "t2").Kept, []string{"a.mkv"}) {
		t.Fatalf("%+v", *diskOf(out, "t2"))
	}
	delete(b.ro, b.dirs["t2"])
	b.precision["t2"] = 1_000_000_000
	out := b.scrub(ScrubOptions{Apply: true, Quarantine: true})
	if t2 := diskOf(out, "t2"); !slices.Equal(t2.Again, []string{"a.mkv"}) || !slices.Equal(t2.Repaired, []string{"a.mkv"}) || len(t2.Conflict) != 0 {
		t.Errorf("%+v", *t2)
	}
	if got := b.read("t2", "a.mkv"); got != "a film" {
		t.Errorf("t2 holds %q", got)
	}
}

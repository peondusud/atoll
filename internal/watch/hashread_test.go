package watch

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
)

// badReads makes the reads of one file of one disk fail, as a sector that cannot be read does: the first of them, as
// many as times says, or every one with a negative times. It counts the reads asked of that file.
type badReads struct {
	disk, name string
	times      int
	asked      int
	// then is called at each read that fails.
	then func()
}

func (r *badReads) wrap(id string, d fsx.Dir) fsx.Dir {
	if id != r.disk {
		return d
	}
	return fsx.Fault(d, func(call, n string) error {
		if call != "read" || n != r.name {
			return nil
		}
		r.asked++
		if r.times == 0 {
			return nil
		}
		if r.times > 0 {
			r.times--
		}
		if r.then != nil {
			r.then()
		}
		return syscall.EIO
	})
}

// corruptEvents gives the corrupt events, each as its level and its disk.
func (b *bench) corruptEvents() string {
	b.t.Helper()
	return b.text("SELECT COALESCE(group_concat(x, ','), '') FROM (SELECT level || ' ' || json_extract(data, '$.disk') AS x FROM events WHERE kind = 'corrupt' ORDER BY id)")
}

// copyStates gives the copies of a file, each as its disk and its state, by disk.
func (b *bench) copyStates(path string) string {
	b.t.Helper()
	return b.text(`SELECT COALESCE(group_concat(x, ','), '') FROM (SELECT c.disk_id || ' ' || c.state AS x FROM copies c JOIN files f ON f.id = c.file_id
		WHERE f.lpath = ? ORDER BY c.disk_id)`, []byte(path))
}

func (b *bench) hashed() string {
	b.t.Helper()
	return b.text("SELECT COALESCE(group_concat(CAST(lpath AS TEXT), ','), '') FROM (SELECT lpath FROM files WHERE blake3 IS NOT NULL ORDER BY lpath)")
}

// A file a full scan cannot read, on a disk the mount check confirms right after, is that copy's fault, never its
// disk's (invariant 4; the maintainer, 2026-12-09 and 2026-12-10; specs.md §15.10, §16): read once more past the cache,
// then corrupt, with its event, and the hashes of the disk go on. It stopped the disk: a library with one sector that
// cannot be read had its whole disk recorded missing at each full scan, and the files after that one never hashed. A
// copy found corrupt is not read again: the scrub and the repair settle it (§16.1).
func TestACopyAFullScanCannotReadOnADiskThatConfirmsIsCorrupt(t *testing.T) {
	b := newBench(t, "t1")
	b.write("t1", "a", "x")
	b.write("t1", "b", "y")
	b.write("t1", "c", "z")
	bad := &badReads{disk: "t1", name: "b", times: -1}
	b.wrap = bad.wrap
	r := b.scan(Options{Full: true}).Disks[0]
	if r.Verdict.State != disks.Online || r.Hashed != 2 || len(r.Unreadable) != 0 || len(r.Changed) != 0 {
		t.Errorf("the report: %+v", r)
	}
	if got := b.hashed(); got != "a,c" {
		t.Errorf("hashed %q, want a and c", got)
	}
	if got := b.copyStates("b"); got != "t1 corrupt" {
		t.Errorf("the copies of b: %s", got)
	}
	if got := b.text("SELECT state FROM files WHERE lpath = ?", []byte("b")); got != "corrupt" {
		t.Errorf("the file b is %s", got)
	}
	if got := b.corruptEvents(); got != "warning t1" {
		t.Errorf("the corrupt events: %q", got)
	}
	if got := b.count("SELECT count(*) FROM disks WHERE state = 'missing'"); got != 0 {
		t.Errorf("%d disks recorded as missing", got)
	}
	if bad.asked != 2 {
		t.Errorf("b was read %d times, want once, and once more past the cache", bad.asked)
	}
	// The next scan reads nothing of it, and says nothing new.
	bad.asked = 0
	b.now += int64(time.Minute)
	r = b.scan(Options{Full: true}).Disks[0]
	if bad.asked != 0 || r.Verdict.State != disks.Online {
		t.Errorf("a second scan read b %d times: %+v", bad.asked, r)
	}
	if got := b.corruptEvents(); got != "warning t1" {
		t.Errorf("the corrupt events after a second scan: %q", got)
	}
	if got := b.copyStates("b"); got != "t1 corrupt" {
		t.Errorf("the copies of b after a second scan: %s", got)
	}
}

// A read that fails once, as a cable or a controller makes one, then reads past the cache: no corruption.
func TestACopyReadThatFailsOnceIsHashed(t *testing.T) {
	b := newBench(t, "t1")
	b.write("t1", "a", "x")
	b.write("t1", "b", "y")
	bad := &badReads{disk: "t1", name: "b", times: 1}
	b.wrap = bad.wrap
	r := b.scan(Options{Full: true}).Disks[0]
	if r.Verdict.State != disks.Online || r.Hashed != 2 {
		t.Errorf("the report: %+v", r)
	}
	if got := b.hashed(); got != "a,b" {
		t.Errorf("hashed %q, want a and b", got)
	}
	if got := b.copyStates("b"); got != "t1 ok" || b.corruptEvents() != "" {
		t.Errorf("the copies of b: %s, the corrupt events %q", got, b.corruptEvents())
	}
	if bad.asked != 2 {
		t.Errorf("b was read %d times, want 2", bad.asked)
	}
}

// A read that fails on a disk that does not confirm stops that disk, as it did (invariant 4): nothing is said of the
// copy.
func TestACopyReadThatFailsOnADiskThatDoesNotConfirmStopsIt(t *testing.T) {
	b := newBench(t, "t1")
	b.write("t1", "a", "x")
	b.write("t1", "b", "y")
	b.write("t1", "c", "z")
	b.unread = map[string]bool{}
	bad := &badReads{disk: "t1", name: "b", times: -1, then: func() { b.unread[b.dirs["t1"]] = true }}
	b.wrap = bad.wrap
	r := b.scan(Options{Full: true}).Disks[0]
	if r.Verdict.State != disks.Missing || r.Verdict.Reason != disks.IOError || r.Hashed != 1 {
		t.Errorf("the report: %+v", r)
	}
	if got := b.copyStates("b"); got != "t1 ok" || b.corruptEvents() != "" {
		t.Errorf("the copies of b: %s, the corrupt events %q", got, b.corruptEvents())
	}
	if got := b.text("SELECT state FROM disks WHERE id = 't1'"); got != "missing" {
		t.Errorf("t1 is recorded %s", got)
	}
	if bad.asked != 1 {
		t.Errorf("b was read %d times, want once", bad.asked)
	}
}

// elsewhere is the bench with the root of one disk leading to another folder once moved is set, as the path of a disk
// mounted again leads to another mount than the one a handle was opened on.
type elsewhere struct {
	*bench
	mount, other string
	moved        bool
}

func (e *elsewhere) OpenRoot(mount, root string) (fsx.Dir, error) {
	if e.moved && mount == e.mount {
		return fsx.OpenDir(e.other) //nolint:wrapcheck // a test double
	}
	return e.bench.OpenRoot(mount, root)
}

// A disk whose path no longer leads to the folder the reads go through does not confirm what they read, whatever its
// mount check says: the disk stops, and nothing is said of the copy (specs.md §10).
func TestACopyReadThatFailsThroughAHandleThePathNoLongerLeadsToStopsItsDisk(t *testing.T) {
	b := newBench(t, "t1")
	b.write("t1", "a", "x")
	b.write("t1", "b", "y")
	m := &elsewhere{bench: b, mount: b.dirs["t1"], other: t.TempDir()}
	bad := &badReads{disk: "t1", name: "b", times: -1, then: func() { m.moved = true }}
	b.wrap = bad.wrap
	out, err := Scan(t.Context(), b.db, b.config, m, Options{Full: true})
	if err != nil {
		t.Fatal(err)
	}
	if r := out.Disks[0]; r.Verdict.State != disks.Missing || r.Verdict.Reason != disks.IOError || r.Hashed != 1 {
		t.Errorf("the report: %+v", r)
	}
	if got := b.copyStates("b"); got != "t1 ok" || b.corruptEvents() != "" {
		t.Errorf("the copies of b: %s, the corrupt events %q", got, b.corruptEvents())
	}
}

// A copy that changed since the read that failed is a change, for the next pass to look at.
func TestACopyThatChangedSinceAReadThatFailedIsChanged(t *testing.T) {
	b := newBench(t, "t1")
	b.write("t1", "a", "x")
	b.write("t1", "b", "y")
	bad := &badReads{disk: "t1", name: "b", times: -1, then: func() {
		if err := os.WriteFile(filepath.Join(b.dirs["t1"], "media", "b"), []byte("longer"), 0o644); err != nil {
			t.Error(err)
		}
	}}
	b.wrap = bad.wrap
	r := b.scan(Options{Full: true}).Disks[0]
	if r.Verdict.State != disks.Online || !slices.Equal(r.Changed, []string{"b"}) || r.Hashed != 1 {
		t.Errorf("the report: %+v", r)
	}
	if got := b.copyStates("b"); got != "t1 ok" || b.corruptEvents() != "" {
		t.Errorf("the copies of b: %s, the corrupt events %q", got, b.corruptEvents())
	}
	if bad.asked != 1 {
		t.Errorf("b was read %d times, want once", bad.asked)
	}
}

// A copy of a file that has its hash, which cannot be read on a disk that confirms, follows the scrub's rule (specs.md
// §16): corrupt when it was verified and its times tell every change since that read began, a conflict otherwise, as
// nothing tells rot from another version of the file then.
func TestACopyOfAHashedFileThatCannotBeRead(t *testing.T) {
	for _, tc := range []struct {
		name, prepare string
		copies, file  string
		events        string
	}{
		{"verified, its times vouching", "UPDATE copies SET verify_began_ns = ctime_ns + 3600000000000", "t1 ok,t2 corrupt", "corrupt", "warning t2"},
		{"verified within a second of its last change", "UPDATE copies SET verify_began_ns = ctime_ns", "t1 ok,t2 ok", "conflict", ""},
		{"never verified", "UPDATE copies SET verified_ns = NULL, verify_began_ns = NULL WHERE disk_id = 't2'", "t1 ok,t2 ok", "conflict", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			b.precision = 1
			b.write("t1", "a", "x")
			b.write("t2", "a", "x")
			b.scan(Options{Full: true})
			if got := b.count("SELECT count(*) FROM copies WHERE verified_ns IS NOT NULL"); got != 2 {
				t.Fatalf("%d copies verified, want both", got)
			}
			if _, err := b.db.ExecContext(t.Context(), tc.prepare); err != nil {
				t.Fatal(err)
			}
			bad := &badReads{disk: "t2", name: "a", times: -1}
			b.wrap = bad.wrap
			b.now += int64(time.Minute)
			out := b.scan(Options{Full: true})
			for _, r := range out.Disks {
				if r.Verdict.State != disks.Online {
					t.Errorf("the report of %s: %+v", r.ID, r)
				}
			}
			if got := b.copyStates("a"); got != tc.copies {
				t.Errorf("the copies: %s, want %s", got, tc.copies)
			}
			if got := b.text("SELECT state FROM files"); got != tc.file {
				t.Errorf("the file is %s, want %s", got, tc.file)
			}
			if got := b.corruptEvents(); got != tc.events {
				t.Errorf("the corrupt events: %q, want %q", got, tc.events)
			}
			if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't1' AND verified_ns = ?", b.now); got != 1 {
				t.Errorf("t1's copy is not verified by this scan")
			}
			if bad.asked != 2 {
				t.Errorf("t2's copy was read %d times, want 2", bad.asked)
			}
		})
	}
}

// The daemon's slices do the same, and say that they found something, which brings a pass, whose alerts tell of it
// (specs.md §15.13): a new file whose only copy cannot be read is corrupt, the files after it are hashed, and the
// slices that follow read nothing of it.
func TestHashNewMarksACopyItCannotReadAndGoesOn(t *testing.T) {
	b := newBench(t, "t1")
	for _, name := range []string{"a", "b", "c"} {
		b.write("t1", name, "x"+name)
	}
	b.scan(Options{})
	bad := &badReads{disk: "t1", name: "b", times: -1}
	b.wrap = bad.wrap
	out, err := oneSlice(t.Context(), b.db, b.config, b, b.now+int64(time.Hour))
	if err != nil || out.Left || !out.Found {
		t.Fatalf("%+v, %v", out, err)
	}
	if got := b.hashed(); got != "a,c" {
		t.Errorf("hashed %q, want a and c", got)
	}
	if got := b.copyStates("b"); got != "t1 corrupt" || b.corruptEvents() != "warning t1" {
		t.Errorf("the copies of b: %s, the corrupt events %q", got, b.corruptEvents())
	}
	if got := b.count("SELECT count(*) FROM disks WHERE state = 'missing'"); got != 0 {
		t.Errorf("%d disks recorded as missing", got)
	}
	bad.asked = 0
	out, err = oneSlice(t.Context(), b.db, b.config, b, b.now+int64(time.Hour))
	if err != nil || out.Left || out.Found || bad.asked != 0 {
		t.Errorf("a second slice: %+v, %v, b read %d times", out, err, bad.asked)
	}
	if got := b.corruptEvents(); got != "warning t1" {
		t.Errorf("the corrupt events after a second slice: %q", got)
	}
}

// atoll replicate --force reads the copies Atoll made the same way (specs.md §14.3).
func TestReadReplicasMarksAReplicaItCannotRead(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.precision = 1
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(Options{Full: true})
	if _, err := b.db.ExecContext(t.Context(), "UPDATE copies SET created_by = 'atoll' WHERE disk_id = 't2'; UPDATE copies SET verify_began_ns = ctime_ns + 3600000000000"); err != nil {
		t.Fatal(err)
	}
	bad := &badReads{disk: "t2", name: "a", times: -1}
	b.wrap = bad.wrap
	all := func(string) bool { return true }
	if err := ReadReplicas(t.Context(), b.db, b.config, b, b.now+int64(time.Minute), all, all); err != nil {
		t.Fatal(err)
	}
	if got := b.copyStates("a"); got != "t1 ok,t2 corrupt" || b.corruptEvents() != "warning t2" {
		t.Errorf("the copies: %s, the corrupt events %q", got, b.corruptEvents())
	}
	if got := b.count("SELECT count(*) FROM disks WHERE state = 'missing'"); got != 0 {
		t.Errorf("%d disks recorded as missing", got)
	}
}

// remounted is a root that another mount now holds at its path, of the same device and folder: what a mount put back
// at the same path shows.
type remounted struct{ fsx.Dir }

func (d remounted) Info() (fsx.Stat, error) {
	st, err := d.Dir.Info()
	st.MountID++
	return st, err //nolint:wrapcheck // a test double
}

// A read that fails on a disk whose path now leads to another mount, though of the same device and the same folder, is
// the disk's fault, never the copy's: the reader's handle is of the mount that was there (specs.md §10, §16).
func TestAReadFailingOnAMountPutBackIsTheDisks(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.precision = 1
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(Options{Full: true})
	if _, err := b.db.ExecContext(t.Context(), "UPDATE copies SET created_by = 'atoll' WHERE disk_id = 't2'; UPDATE copies SET verify_began_ns = ctime_ns + 3600000000000"); err != nil {
		t.Fatal(err)
	}
	bad := &badReads{disk: "t2", name: "a", times: -1}
	opened := 0
	b.wrap = func(id string, d fsx.Dir) fsx.Dir {
		if id != "t2" {
			return d
		}
		if opened++; opened > 1 {
			return remounted{bad.wrap(id, d)}
		}
		return bad.wrap(id, d)
	}
	all := func(string) bool { return true }
	if err := ReadReplicas(t.Context(), b.db, b.config, b, b.now+int64(time.Minute), all, all); err != nil {
		t.Errorf("the reads ended with %v, want t2 left as missing", err)
	}
	if got := b.copyStates("a"); got != "t1 ok,t2 ok" || b.corruptEvents() != "" {
		t.Errorf("the copies: %s, the corrupt events %q", got, b.corruptEvents())
	}
	if got := b.count("SELECT count(*) FROM disks WHERE state = 'missing' AND id = 't2'"); got != 1 {
		t.Error("t2 is not recorded as missing")
	}
}

// atoll replicate --force reads every file's copies Atoll made, past the first file it reads (specs.md §14.3): b, the
// second, is read and found corrupt on t2.
func TestReadReplicasReadsEveryFile(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.precision = 1
	for _, name := range []string{"a", "b"} {
		b.write("t1", name, "x")
		b.write("t2", name, "x")
	}
	b.scan(Options{Full: true})
	if _, err := b.db.ExecContext(t.Context(), "UPDATE copies SET created_by = 'atoll' WHERE disk_id = 't2'; UPDATE copies SET verify_began_ns = ctime_ns + 3600000000000"); err != nil {
		t.Fatal(err)
	}
	bad := &badReads{disk: "t2", name: "b", times: -1}
	b.wrap = bad.wrap
	all := func(string) bool { return true }
	if err := ReadReplicas(t.Context(), b.db, b.config, b, b.now+int64(time.Minute), all, all); err != nil {
		t.Fatal(err)
	}
	if a, second := b.copyStates("a"), b.copyStates("b"); a != "t1 ok,t2 ok" || second != "t1 ok,t2 corrupt" {
		t.Errorf("the copies of a: %s, of b: %s", a, second)
	}
}

// A copy already corrupt is not read by the hashes: it holds another content than its file's by what found it so, and
// read as an unverified copy with another hash it made its file hold a conflict, which a repair then left it with, its
// copies all alike (specs.md §15.10, §16.1).
func TestACorruptCopyIsNotReadByTheHashes(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "a", "y")
	b.scan(Options{})
	if _, err := b.db.ExecContext(t.Context(), "UPDATE copies SET state = 'corrupt' WHERE disk_id = 't2'; UPDATE files SET state = 'corrupt'"); err != nil {
		t.Fatal(err)
	}
	reads := &badReads{disk: "t2", name: "a"}
	b.wrap = reads.wrap
	b.scan(Options{Full: true})
	if reads.asked != 0 {
		t.Errorf("the corrupt copy was read %d times", reads.asked)
	}
	if got := b.text("SELECT state || ' ' || conflict_held FROM files"); got != "corrupt 0" {
		t.Errorf("the file is %s, want corrupt, holding no conflict", got)
	}
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't1' AND verified_ns IS NOT NULL"); got != 1 || b.hashed() != "a" {
		t.Errorf("t1's copy verified %d, hashed %q", got, b.hashed())
	}
}

// The copy that stands for a file never hashed cannot be read, beside one a disk added brought: it is corrupt, and the
// copy set aside is not read alone in that run (adopted-pending, specs.md §15.10). The next read takes the file's hash
// from it, as nothing stands for the file any more.
func TestTheStandingCopyThatCannotBeReadBesideOneSetAside(t *testing.T) {
	b, born := adoptedBench(t, "version 2", false)
	if !born {
		t.Skip("this filesystem gives no creation time")
	}
	bad := &badReads{disk: "t1", name: "a", times: -1}
	aside := &badReads{disk: "t2", name: "a"}
	b.wrap = func(id string, d fsx.Dir) fsx.Dir { return aside.wrap(id, bad.wrap(id, d)) }
	out, err := oneSlice(t.Context(), b.db, b.config, b, b.now+int64(time.Hour))
	if err != nil || !out.Found {
		t.Fatalf("%+v, %v", out, err)
	}
	if got := b.copyStates("a"); got != "t1 corrupt,t2 ok" || b.hashed() != "" || aside.asked != 0 {
		t.Errorf("the copies: %s, hashed %q, the copy set aside read %d times", got, b.hashed(), aside.asked)
	}
	if out, err = oneSlice(t.Context(), b.db, b.config, b, b.now+int64(time.Hour)); err != nil {
		t.Fatalf("%+v, %v", out, err)
	}
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't2' AND verified_ns IS NOT NULL"); got != 1 || b.hashed() != "a" {
		t.Errorf("after the next slice: t2's copy verified %d, hashed %q", got, b.hashed())
	}
}

package watch

import (
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/integrity"
)

// adoptedBench is adoptedOn with the pool's copy on t1 and the disk added t2.
func adoptedBench(t *testing.T, t2Text string, full bool) (*bench, bool) {
	t.Helper()
	return adoptedOn(t, "t1", "t2", t2Text, full)
}

// adoptedOn is a pool of t1 and t2 whose file a the scans found on the disk pool first, read or not as full says, and
// on the disk added a minute later, as a disk added brings its copies (specs.md §18): the added disk's copy, written
// first, is born before the pool's, and holds text, of the size of the pool's "version 2". It says false when the
// filesystem gives no creation time, which alone would make the added disk's copy the original.
func adoptedOn(t *testing.T, pool, added, text string, full bool) (*bench, bool) {
	t.Helper()
	b := newBench(t, "t1", "t2")
	b.write(added, "a", text)
	pastTick()
	b.write(pool, "a", "version 2")
	if _, err := Scan(t.Context(), b.db, b.config, &deviceGone{bench: b, mount: b.dirs[added]}, Options{Full: full}); err != nil {
		t.Fatal(err)
	}
	b.now += int64(time.Minute)
	b.scan(Options{})
	return b, b.count("SELECT count(*) FROM copies WHERE btime_ns IS NULL") == 0
}

// A copy a disk added brought, of its file's size, is set aside until a read verifies it (adopted-pending, the
// maintainer's remedy of 2026-12-08 for flaw 65 and observation 15 of conformance/models/README.md; specs.md §7,
// §13.4): it counts for nothing and is not the original, though it is the oldest. The full read that verifies it makes
// it the original; one that finds another version makes the file a conflict, its original the pool's copy.
func TestACopyADiskAddedBroughtIsSetAsideUntilAReadVerifiesIt(t *testing.T) {
	for _, c := range []struct {
		name, t2Text, after string
		verified            int
	}{
		{"another version", "version 1", "conflict t1", 0},
		{"the same version", "version 2", "ok t2", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, born := adoptedBench(t, c.t2Text, true)
			if !born {
				t.Skip("this filesystem gives no creation time")
			}
			if got := b.text("SELECT state || ' ' || original_disk FROM files"); got != "degraded t1" {
				t.Errorf("t2's copy unread: the file %s, want degraded t1", got)
			}
			if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't2' AND state = 'ok' AND verified_ns IS NULL"); got != 1 {
				t.Errorf("%d copies of t2 ok and unverified, want 1", got)
			}
			b.now += int64(time.Minute)
			b.scan(Options{Full: true})
			if got := b.text("SELECT state || ' ' || original_disk FROM files"); got != c.after {
				t.Errorf("t2's copy read: the file %s, want %s", got, c.after)
			}
			if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't2' AND verified_ns IS NOT NULL"); got != c.verified {
				t.Errorf("%d copies of t2 verified, want %d", got, c.verified)
			}
		})
	}
}

// A file with no hash yet takes the first it gets from a copy that stands for it, never from one set aside: read
// alone, a copy a disk added brought leaves its file unread, and the read that has the pool's copy beside it gives
// the file that copy's hash (specs.md §15.10).
func TestACopySetAsideIsNeverTheReferenceOfARead(t *testing.T) {
	for _, c := range []struct {
		name, t2Text, after string
		verified            int
	}{
		{"another version", "version 1", "conflict t1", 0},
		{"the same version", "version 2", "ok t2", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, born := adoptedBench(t, c.t2Text, false)
			if !born {
				t.Skip("this filesystem gives no creation time")
			}
			hashed := func() int { return b.count("SELECT count(*) FROM files WHERE blake3 IS NOT NULL") }
			verified := func(disk string) int {
				return b.count("SELECT count(*) FROM copies WHERE disk_id = ? AND verified_ns IS NOT NULL", disk)
			}
			out, err := oneSlice(t.Context(), b.db, b.config, &deviceGone{bench: b, mount: b.dirs["t1"]}, b.now+int64(time.Hour))
			if err != nil || out.Left || hashed() != 0 || verified("t2") != 0 || b.text("SELECT state FROM files") == "conflict" {
				t.Errorf("t2's copy read alone: %+v, %v, %d hashed, t2 verified %d, the file %s", out, err, hashed(), verified("t2"),
					b.text("SELECT state FROM files"))
			}
			if out, err = oneSlice(t.Context(), b.db, b.config, b, b.now+int64(time.Hour)); err != nil || out.Left || hashed() != 1 || verified("t1") != 1 {
				t.Errorf("both copies read: %+v, %v, %d hashed, t1 verified %d", out, err, hashed(), verified("t1"))
			}
			if want, _, err := integrity.HashReader(t.Context(), strings.NewReader("version 2")); err != nil || b.count("SELECT count(*) FROM files WHERE blake3 = ?", want[:]) != 1 {
				t.Errorf("the file's hash is not t1's copy's: %v", err)
			}
			b.now += int64(time.Minute)
			b.scan(Options{})
			if got := b.text("SELECT state || ' ' || original_disk FROM files"); got != c.after || verified("t2") != c.verified {
				t.Errorf("the file %s, t2 verified %d: want %s, %d", got, verified("t2"), c.after, c.verified)
			}
		})
	}
}

// A copy set aside is read only beside one that stands for its file, while the file has no hash, whichever comes
// first by position: read alone, it would give its file no hash, and be read whole again at each pass for nothing
// while the pool's disk is away (adopted-pending, specs.md §15.10).
func TestACopySetAsideIsReadOnlyBesideOneThatStandsForItsFile(t *testing.T) {
	for _, c := range []struct{ pool, added string }{{"t1", "t2"}, {"t2", "t1"}} {
		t.Run(c.added+" added", func(t *testing.T) {
			b, born := adoptedOn(t, c.pool, c.added, "version 1", false)
			if !born {
				t.Skip("this filesystem gives no creation time")
			}
			opens := 0
			b.wrap = func(id string, d fsx.Dir) fsx.Dir {
				if id != c.added {
					return d
				}
				return fsx.Fault(d, func(call, name string) error {
					if call == "openfile" && name == "a" {
						opens++
					}
					return nil
				})
			}
			out, err := oneSlice(t.Context(), b.db, b.config, &deviceGone{bench: b, mount: b.dirs[c.pool]}, b.now+int64(time.Hour))
			if err != nil || out.Left || opens != 0 {
				t.Errorf("the pool's disk away: %+v, %v, the copy set aside read %d times", out, err, opens)
			}
			out, err = oneSlice(t.Context(), b.db, b.config, b, b.now+int64(time.Hour))
			if err != nil || out.Left || opens != 1 {
				t.Errorf("both disks there: %+v, %v, the copy set aside read %d times", out, err, opens)
			}
			// The file's hash is the pool's copy's, and the copy set aside, of another version, makes it a conflict.
			want, _, err := integrity.HashReader(t.Context(), strings.NewReader("version 2"))
			if err != nil || b.count("SELECT count(*) FROM files WHERE blake3 = ? AND state = 'conflict'", want[:]) != 1 {
				t.Errorf("the file %s, its hash not the pool's copy's: %v", b.text("SELECT state FROM files"), err)
			}
		})
	}
}

// The original a pass chose while the pool's disk was away is the copy set aside, the only one eligible then: once
// that disk is back, the read that has both copies takes the pool's for its reference all the same (adopted-pending,
// specs.md §7, §15.10).
func TestAnOriginalSetAsideIsNeverTheReferenceOfARead(t *testing.T) {
	b, born := adoptedBench(t, "version 1", false)
	if !born {
		t.Skip("this filesystem gives no creation time")
	}
	b.now += int64(time.Minute)
	if _, err := Scan(t.Context(), b.db, b.config, &deviceGone{bench: b, mount: b.dirs["t1"]}, Options{}); err != nil {
		t.Fatal(err)
	}
	if got := b.text("SELECT original_disk FROM files"); got != "t2" {
		t.Fatalf("the original while t1 is away: %s, want t2", got)
	}
	out, err := oneSlice(t.Context(), b.db, b.config, b, b.now+int64(time.Hour))
	want, _, read := integrity.HashReader(t.Context(), strings.NewReader("version 2"))
	if err != nil || read != nil || out.Left || b.count("SELECT count(*) FROM files WHERE blake3 = ? AND state = 'conflict'", want[:]) != 1 {
		t.Errorf("%+v, %v, %v: the file %s, its hash not t1's copy's", out, err, read, b.text("SELECT state FROM files"))
	}
}

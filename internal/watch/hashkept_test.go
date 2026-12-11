package watch

import (
	"context"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/integrity"
)

// bigText is a file of three reads and a fourth, short, that ends it: a copy is read a megabyte at a time.
var bigText = strings.Repeat("0123456789abcdef", 3<<16) + "tail"

// slicedReads counts the opens, the reads and the closes of one name on each disk. It moves the clock by jump, a
// minute when left out, which is past the end of a slice, at the read numbered endAt of the disk endOn, counted from 1
// on that disk since the bench was made, and fails each read of the disk failOn from the one numbered failFrom on, as
// a sector that cannot be read does.
type slicedReads struct {
	b                    *bench
	name                 string
	opens, reads, closes map[string]int
	endOn, failOn        string
	endAt, failFrom      int
	jump                 time.Duration
	// refuse is what the open of the name gives on a disk, in place of the file.
	refuse map[string]error
}

func sliced(b *bench, name string) *slicedReads {
	s := &slicedReads{b: b, name: name, opens: map[string]int{}, reads: map[string]int{}, closes: map[string]int{}}
	b.wrap = s.wrap
	return s
}

func (s *slicedReads) wrap(id string, d fsx.Dir) fsx.Dir {
	return fsx.Fault(d, func(call, n string) error {
		if n != s.name {
			return nil
		}
		switch call {
		case "openfile":
			if err := s.refuse[id]; err != nil {
				return err
			}
			s.opens[id]++
		case "read":
			s.reads[id]++
			if id == s.endOn && s.reads[id] == s.endAt {
				jump := s.jump
				if jump == 0 {
					jump = time.Minute
				}
				s.b.now += int64(jump)
			}
			if id == s.failOn && s.failFrom > 0 && s.reads[id] >= s.failFrom {
				return syscall.EIO
			}
		case "fileclose":
			s.closes[id]++
		}
		return nil
	})
}

// held says how many times the name is held open on a disk.
func (s *slicedReads) held(disk string) int {
	return s.opens[disk] - s.closes[disk]
}

// endAfter has the next slice end once the disk has given that many reads of the name in all.
func (s *slicedReads) endAfter(disk string, reads int) {
	s.endOn, s.endAt = disk, reads
}

// oneSlice reads a slice of the hashes of new files with a keeper of its own, let go once the slice is over: what a
// test calls that leaves no read to go on with.
func oneSlice(ctx context.Context, db *sql.DB, c *config.Config, m disks.Machine, until int64) (*HashSlice, error) {
	var k HashKeeper
	defer k.Drop()
	return k.HashNew(ctx, db, c, m, until, true)
}

// exec runs a statement on the catalog.
func (b *bench) exec(query string, args ...any) {
	b.t.Helper()
	if _, err := b.db.ExecContext(b.t.Context(), query, args...); err != nil {
		b.t.Fatal(err)
	}
}

// slice reads a slice of 30 s of the bench's clock through the keeper.
func (b *bench) slice(k *HashKeeper, startNew bool) *HashSlice {
	b.t.Helper()
	out, err := k.HashNew(b.t.Context(), b.db, b.config, b, b.now+int64(30*time.Second), startNew)
	if err != nil {
		b.t.Fatal(err)
	}
	return out
}

// verifiedOn gives the disks whose copy of a file is verified, by disk.
func (b *bench) verifiedOn(path string) string {
	b.t.Helper()
	return b.text(`SELECT COALESCE(group_concat(x, ','), '') FROM (SELECT c.disk_id AS x FROM copies c JOIN files f ON f.id = c.file_id
		WHERE f.lpath = ? AND c.verified_ns IS NOT NULL ORDER BY c.disk_id)`, []byte(path))
}

// bigBench is a pool of two disks that each hold the same large file, big, and a small one after it, none hashed.
func bigBench(t *testing.T) (*bench, *slicedReads) {
	t.Helper()
	b := newBench(t, "t1", "t2")
	b.write("t1", "big", bigText)
	b.write("t2", "big", bigText)
	b.write("t1", "z", "z")
	b.scan(Options{})
	return b, sliced(b, "big")
}

func wantReads(t *testing.T, s *slicedReads, t1, t2 int) {
	t.Helper()
	if s.reads["t1"] != t1 || s.reads["t2"] != t2 {
		t.Errorf("big was read %d times on t1 and %d on t2, want %d and %d", s.reads["t1"], s.reads["t2"], t1, t2)
	}
}

// A read that passes the end of its slice is kept, its file open and its hashers as they are, and goes on in the next
// slice: the slice ends inside the file, no command waiting for the read of a whole file, and the file is read once
// (specs.md §15.13; the maintainer, 2026-12-10). Before, a slice ended between two files only, and one large file
// with three copies held the catalog's lock for its whole read.
func TestAReadPastItsSliceGoesOnInTheNext(t *testing.T) {
	b, s := bigBench(t)
	var k HashKeeper
	s.endAfter("t1", 2)
	out := b.slice(&k, true)
	if !out.Left || !k.Kept() {
		t.Fatalf("a slice that ends inside a file: left %v, kept %v", out.Left, k.Kept())
	}
	wantReads(t, s, 2, 0)
	if got := b.hashed(); got != "" {
		t.Errorf("hashed %q before the file was read to its end", got)
	}
	if s.held("t1") != 1 {
		t.Errorf("the copy being read is held open %d times, want once", s.held("t1"))
	}
	s.endAfter("", 0)
	out = b.slice(&k, true)
	if out.Left || k.Kept() {
		t.Errorf("the slice after: left %v, kept %v", out.Left, k.Kept())
	}
	wantReads(t, s, 4, 4)
	if s.held("t1") != 0 || s.held("t2") != 0 {
		t.Errorf("big is still held open: %d times on t1, %d on t2", s.held("t1"), s.held("t2"))
	}
	if got := b.hashed(); got != "big,z" {
		t.Errorf("hashed %q, want big and z", got)
	}
	if got := b.verifiedOn("big"); got != "t1,t2" {
		t.Errorf("the copies of big verified on %q, want t1 and t2", got)
	}
	sum, _, err := integrity.HashReader(t.Context(), strings.NewReader(bigText))
	if err != nil {
		t.Fatal(err)
	}
	if got := b.text("SELECT lower(hex(blake3)) FROM files WHERE lpath = ?", []byte("big")); got != hex.EncodeToString(sum[:]) {
		t.Errorf("the hash of big is %s, want %s", got, hex.EncodeToString(sum[:]))
	}
}

// The copies a read kept verifies are recorded as read from when its first slice began, which is before any byte of
// them was read: the scrub tells a copy that rotted from one written to while it was read by that time (racy-conflict,
// specs.md §16), and the time of the slice that ends the read is past the read of its first megabytes. A file read
// whole in that later slice has that slice's time.
func TestACopyOfAKeptReadIsRecordedReadFromItsFirstSlice(t *testing.T) {
	b, s := bigBench(t)
	var k HashKeeper
	first := b.now
	s.endAfter("t1", 2)
	if out := b.slice(&k, true); !out.Left || !k.Kept() {
		t.Fatalf("a slice that ends inside a file: left %v, kept %v", out.Left, k.Kept())
	}
	s.endAfter("", 0)
	second := b.now
	if second <= first {
		t.Fatalf("the clock did not move past the first slice: %d, then %d", first, second)
	}
	if out := b.slice(&k, true); out.Left || k.Kept() {
		t.Fatalf("the slice after: left %v, kept %v", out.Left, k.Kept())
	}
	times := func(path string) string {
		return b.text(`SELECT group_concat(c.disk_id || ' ' || c.verified_ns || ' ' || c.verify_began_ns, ',') FROM (SELECT * FROM copies ORDER BY disk_id) c
			JOIN files f ON f.id = c.file_id WHERE f.lpath = ?`, []byte(path))
	}
	stamp := strconv.FormatInt(first, 10)
	if got, want := times("big"), "t1 "+stamp+" "+stamp+",t2 "+stamp+" "+stamp; got != want {
		t.Errorf("the copies of big are recorded %q, want %q: read from the first slice, which began at %d, the second at %d", got, want, first, second)
	}
	stamp = strconv.FormatInt(second, 10)
	if got, want := times("z"), "t1 "+stamp+" "+stamp; got != want {
		t.Errorf("the copy of z is recorded %q, want %q: read in the second slice", got, want)
	}
}

// A slice ends at its time, and not only past it: a read that brings the clock to the slice's very end is its last.
func TestASliceEndsInsideAFileAtItsVeryTime(t *testing.T) {
	b, s := bigBench(t)
	var k HashKeeper
	s.endAfter("t1", 2)
	s.jump = 30 * time.Second
	if out := b.slice(&k, true); !out.Left || !k.Kept() {
		t.Errorf("a slice whose time came at a read: left %v, kept %v", out.Left, k.Kept())
	}
	wantReads(t, s, 2, 0)
	k.Drop()
}

// A copy found unreadable before the slice ended, on a disk that confirmed, is not read again by the slice that goes
// on: it is corrupt once the file has its hash, as in a read made in one go (specs.md §15.10, §16). On a disk that
// answers no more, nothing is concluded of it: the read is let go, and the file read from its start on the disks
// that answer (invariant 4).
func TestACopyFoundUnreadableBeforeTheSliceEnded(t *testing.T) {
	for _, c := range []struct {
		name string
		// after is what its disk is at the slice that goes on: "" as it was, gone, or refused, its root not opening.
		after string
		// t2 are the reads of big on t2 in all, hashed the files that have their hash in the end.
		t2      int
		corrupt bool
		hashed  string
	}{
		{"its disk still answers", "", 4, true, "big,z"},
		{"its disk went", "gone", 6, false, "big"},
		{"the root of its disk does not open", "refused", 6, false, "big"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, s := bigBench(t)
			var k HashKeeper
			// Each read of the copy on t1 fails: the first, and the one made again past the cache.
			s.failOn, s.failFrom = "t1", 1
			s.endAfter("t2", 2)
			if out := b.slice(&k, true); !out.Left || !k.Kept() || out.Found {
				t.Fatalf("a slice that ends inside the second copy: left %v, kept %v, found %v", out.Left, k.Kept(), out.Found)
			}
			wantReads(t, s, 2, 2)
			if got := b.copyStates("big"); strings.Contains(got, "corrupt") {
				t.Fatalf("the copies of big before the read ended: %s", got)
			}
			s.endAfter("", 0)
			var m disks.Machine = b
			switch c.after {
			case "gone":
				m = &deviceGone{bench: b, mount: b.dirs["t1"]}
			case "refused":
				m = &rootRefused{bench: b, mount: b.dirs["t1"]}
			}
			out, err := k.HashNew(t.Context(), b.db, b.config, m, b.now+int64(30*time.Second), true)
			if err != nil || out.Left || k.Kept() || out.Found != c.corrupt {
				t.Fatalf("the slice after: %+v, %v, kept %v", out, err, k.Kept())
			}
			wantReads(t, s, 2, c.t2)
			if got := b.copyStates("big"); strings.Contains(got, "t1 corrupt") != c.corrupt || strings.Contains(got, "t2 corrupt") {
				t.Errorf("the copies of big: %s", got)
			}
			if got := b.verifiedOn("big"); got != "t2" {
				t.Errorf("the copies of big verified on %q, want t2", got)
			}
			if got := b.hashed(); got != c.hashed {
				t.Errorf("hashed %q, want %q", got, c.hashed)
			}
			if s.held("t1") != 0 || s.held("t2") != 0 {
				t.Errorf("big is still held open: %d times on t1, %d on t2", s.held("t1"), s.held("t2"))
			}
		})
	}
}

// A copy that could not be opened before the slice ended is neither read nor found unreadable: the slice that goes on
// tries it again, and the read kept stays the other copy's. A process that can open no more files then ends the
// slice with its error, and the copy the read was left in is closed.
func TestACopyThatDidNotOpenBeforeTheSliceEnded(t *testing.T) {
	for _, c := range []struct {
		name string
		then error
		// fails says that the slice that goes on ends with an error; t2 are the reads of big on t2 in all.
		fails    bool
		t2       int
		verified string
	}{
		{"it is refused again", syscall.EACCES, false, 4, "t2"},
		{"it opens now", nil, false, 4, "t1,t2"},
		{"no more files can be opened", syscall.EMFILE, true, 2, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, s := bigBench(t)
			var k HashKeeper
			s.refuse = map[string]error{"t1": syscall.EACCES}
			s.endAfter("t2", 2)
			if out := b.slice(&k, true); !out.Left || !k.Kept() || s.held("t2") != 1 {
				t.Fatalf("a slice that ends inside the second copy: left %v, kept %v, held %d times on t2", out.Left, k.Kept(), s.held("t2"))
			}
			wantReads(t, s, 0, 2)
			s.endAfter("", 0)
			s.refuse = map[string]error{"t1": c.then}
			out, err := k.HashNew(t.Context(), b.db, b.config, b, b.now+int64(30*time.Second), true)
			if (err != nil) != c.fails || k.Kept() {
				t.Fatalf("the slice after: %+v, %v, kept %v", out, err, k.Kept())
			}
			t1 := 0
			if c.then == nil {
				t1 = 4
			}
			wantReads(t, s, t1, c.t2)
			if got := b.verifiedOn("big"); got != c.verified {
				t.Errorf("the copies of big verified on %q, want %q", got, c.verified)
			}
			if s.held("t1") != 0 || s.held("t2") != 0 {
				t.Errorf("big is still held open: %d times on t1, %d on t2", s.held("t1"), s.held("t2"))
			}
		})
	}
}

// A full scan has no slice: it reads each file to its end, whatever time that takes.
func TestAFullScanReadsAFileToItsEnd(t *testing.T) {
	b, s := bigBench(t)
	s.endAfter("t1", 2)
	b.scan(Options{Full: true})
	wantReads(t, s, 4, 4)
	if got := b.hashed(); got != "big,z" {
		t.Errorf("hashed %q, want big and z", got)
	}
	if s.held("t1") != 0 || s.held("t2") != 0 {
		t.Errorf("big is still held open: %d times on t1, %d on t2", s.held("t1"), s.held("t2"))
	}
}

// The read kept goes on once each copy is seen unchanged, by its size, its times and its inode, and the file's row as
// it was: from its start otherwise, a copy that is no longer what its row says left to the next pass (specs.md
// §15.13). The slice ends inside the second copy, the first read to its end.
func TestAKeptReadStartsAgainWhenACopyChanged(t *testing.T) {
	replace := func(b *bench, disk string) {
		pastTick()
		full := filepath.Join(b.dirs[disk], "media", "big")
		if err := os.WriteFile(full+".new", []byte(bigText), 0o644); err != nil {
			b.t.Fatal(err)
		}
		if err := os.Rename(full+".new", full); err != nil {
			b.t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name string
		// before is what happens before the first slice, and between what happens between the two; gone is the disk
		// that is missing at the second, refused the one whose root does not open then, and reversed says that the
		// configuration then names the disks the other way round.
		before, between func(b *bench)
		gone, refused   string
		reversed        bool
		// t1 and t2 are the reads of big on each disk in all, and verified the disks whose copy is verified in the end.
		t1, t2   int
		verified string
	}{
		{name: "nothing changed", t1: 4, t2: 4, verified: "t1,t2"},
		{name: "a scan in between", between: func(b *bench) { b.now += int64(time.Second); b.scan(Options{}) }, t1: 4, t2: 4, verified: "t1,t2"},
		{name: "the copy being read was written to", between: func(b *bench) {
			pastTick()
			f, err := os.OpenFile(filepath.Join(b.dirs["t2"], "media", "big"), os.O_WRONLY, 0)
			if err != nil {
				b.t.Fatal(err)
			}
			if _, err := f.WriteAt([]byte("X"), 5); err != nil {
				b.t.Fatal(err)
			}
			_ = f.Close()
		}, t1: 8, t2: 2, verified: "t1"},
		{name: "the copy being read was replaced", between: func(b *bench) { replace(b, "t2") }, t1: 8, t2: 2, verified: "t1"},
		{name: "a copy read before was replaced", between: func(b *bench) { replace(b, "t1") }, t1: 4, t2: 6, verified: "t2"},
		{name: "its row changed", between: func(b *bench) {
			b.exec("UPDATE copies SET mode = 0 WHERE disk_id = 't1'")
		}, t1: 8, t2: 6, verified: "t1,t2"},
		{name: "the disk of the copy being read went", gone: "t2", t1: 8, t2: 2, verified: "t1"},
		{name: "the disk of a copy read before went", gone: "t1", t1: 4, t2: 6, verified: "t2"},
		{name: "the root of the disk of the copy being read does not open", refused: "t2", t1: 8, t2: 2, verified: "t1"},
		{name: "the root of the disk of a copy read before does not open", refused: "t1", t1: 4, t2: 6, verified: "t2"},
		// The order the copies are read in follows the configuration's, which the row does not hold.
		{name: "the configuration names the disks in another order", reversed: true, t1: 8, t2: 6, verified: "t1,t2"},
		// The copy of t2 is set aside, first seen after its file and never verified, while the copy of t1 stands for the
		// file: it is no longer once the disk of t1 is failed in the catalog, which the file's row does not hold.
		{name: "what set a copy aside is no more", before: func(b *bench) {
			b.exec("UPDATE copies SET first_seen_ns = first_seen_ns + 1 WHERE disk_id = 't2'")
		}, between: func(b *bench) {
			b.exec("UPDATE disks SET state = 'failed' WHERE id = 't1'")
		}, t1: 8, t2: 6, verified: "t1,t2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, s := bigBench(t)
			if c.before != nil {
				c.before(b)
			}
			var k HashKeeper
			s.endAfter("t2", 2)
			if out := b.slice(&k, true); !out.Left || !k.Kept() || s.held("t2") != 1 || s.held("t1") != 0 {
				t.Fatalf("a slice that ends inside the second copy: left %v, kept %v, held %d times on t1 and %d on t2", out.Left, k.Kept(), s.held("t1"), s.held("t2"))
			}
			wantReads(t, s, 4, 2)
			if c.between != nil {
				c.between(b)
			}
			s.endAfter("", 0)
			var m disks.Machine = b
			switch {
			case c.gone != "":
				m = &deviceGone{bench: b, mount: b.dirs[c.gone]}
			case c.refused != "":
				m = &rootRefused{bench: b, mount: b.dirs[c.refused]}
			}
			conf := b.config
			if c.reversed {
				other := *b.config
				other.Disks = slices.Clone(b.config.Disks)
				slices.Reverse(other.Disks)
				conf = &other
			}
			out, err := k.HashNew(t.Context(), b.db, conf, m, b.now+int64(30*time.Second), true)
			if err != nil || out.Left || k.Kept() {
				t.Fatalf("the slice after: %+v, %v, kept %v", out, err, k.Kept())
			}
			wantReads(t, s, c.t1, c.t2)
			if got := b.verifiedOn("big"); got != c.verified {
				t.Errorf("the copies of big verified on %q, want %q", got, c.verified)
			}
			// z is on t1 alone.
			hashed := "big,z"
			if c.gone == "t1" || c.refused == "t1" {
				hashed = "big"
			}
			if got := b.hashed(); got != hashed {
				t.Errorf("hashed %q, want %q", got, hashed)
			}
			if s.held("t1") != 0 || s.held("t2") != 0 {
				t.Errorf("big is still held open: %d times on t1, %d on t2", s.held("t1"), s.held("t2"))
			}
		})
	}
}

// What tells a copy from the one a read was kept of: its device, its inode, its size and its two times.
func TestWhatTellsACopyFromTheOneRead(t *testing.T) {
	st := fsx.Stat{Dev: 1, Ino: 2, Size: 3, Mtime: fsx.Time{Sec: 4, Nsec: 5}, Ctime: fsx.Time{Sec: 6, Nsec: 7}}
	same := st
	if !sameCopy(&st, &same) {
		t.Error("a copy is not itself")
	}
	for name, change := range map[string]func(*fsx.Stat){
		"device": func(s *fsx.Stat) { s.Dev++ },
		"inode":  func(s *fsx.Stat) { s.Ino++ },
		"size":   func(s *fsx.Stat) { s.Size++ },
		"mtime":  func(s *fsx.Stat) { s.Mtime.Nsec++ },
		"ctime":  func(s *fsx.Stat) { s.Ctime.Nsec++ },
	} {
		other := st
		change(&other)
		if sameCopy(&st, &other) {
			t.Errorf("a copy of another %s is taken for the one read", name)
		}
	}
}

// A file that has its hash by the time its read would go on is not read on, and its copy is closed: the slice passes
// where it was, and a kept read nothing takes up is let go.
func TestAKeptReadOfAFileHashedMeanwhileIsLetGo(t *testing.T) {
	const gone = "DELETE FROM copies WHERE file_id = (SELECT id FROM files WHERE lpath = CAST('big' AS BLOB)); DELETE FROM files WHERE lpath = CAST('big' AS BLOB)"
	for _, c := range []struct {
		name string
		// what is what became of the file; startNew, whether the slice after may start a file.
		what     string
		startNew bool
		hashed   string
	}{
		{"hashed, by a slice that starts files", "UPDATE files SET blake3 = zeroblob(32) WHERE lpath = CAST('big' AS BLOB)", true, "big,z"},
		{"hashed, by a slice that starts none", "UPDATE files SET blake3 = zeroblob(32) WHERE lpath = CAST('big' AS BLOB)", false, "big"},
		{"gone, by a slice that starts files", gone, true, "z"},
		{"gone, by a slice that starts none", gone, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, s := bigBench(t)
			var k HashKeeper
			s.endAfter("t1", 2)
			if out := b.slice(&k, true); !out.Left || !k.Kept() {
				t.Fatalf("left %v, kept %v", out.Left, k.Kept())
			}
			b.exec(c.what)
			s.endAfter("", 0)
			// A slice that starts no file says that some may be left, whatever it found.
			if out := b.slice(&k, c.startNew); out.Left == c.startNew || k.Kept() {
				t.Errorf("the slice after: left %v, kept %v", out.Left, k.Kept())
			}
			wantReads(t, s, 2, 0)
			if s.held("t1") != 0 {
				t.Errorf("the copy the first slice left open is still held open %d times", s.held("t1"))
			}
			if got := b.hashed(); got != c.hashed {
				t.Errorf("hashed %q, want %q", got, c.hashed)
			}
		})
	}
}

// A slice that leaves the read of the last file there is says that some is left: nothing after that file would.
func TestASliceThatLeavesItsLastFileSaysSo(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "big", bigText)
	b.write("t2", "big", bigText)
	b.scan(Options{})
	s := sliced(b, "big")
	var k HashKeeper
	for i, ends := range []struct {
		disk  string
		reads int
	}{{"t1", 2}, {"t1", 3}, {"t2", 1}} {
		s.endAfter(ends.disk, ends.reads)
		if out := b.slice(&k, true); !out.Left || !k.Kept() {
			t.Fatalf("slice %d: left %v, kept %v", i, out.Left, k.Kept())
		}
	}
	s.endAfter("", 0)
	if out := b.slice(&k, true); out.Left || k.Kept() {
		t.Errorf("the last slice: left %v, kept %v", out.Left, k.Kept())
	}
	wantReads(t, s, 4, 4)
	if got := b.verifiedOn("big"); got != "t1,t2" {
		t.Errorf("the copies of big verified on %q", got)
	}
}

// A copy that has not followed its file's rename sits at its old path, where the slice that goes on looks for it.
func TestACopyAtItsOldPathIsLookedAtThere(t *testing.T) {
	b, s := bigBench(t)
	// The copy of t1 moves to old/big, as if its file had been renamed from there and t1 had not followed: its row says
	// where it is, and takes the change time the move gave it.
	old := filepath.Join(b.dirs["t1"], "media", "old")
	if err := os.Mkdir(old, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(b.dirs["t1"], "media", "big"), filepath.Join(old, "big")); err != nil {
		t.Fatal(err)
	}
	var st syscall.Stat_t
	if err := syscall.Stat(filepath.Join(old, "big"), &st); err != nil {
		t.Fatal(err)
	}
	b.exec("UPDATE copies SET old_lpath = CAST('old/big' AS BLOB), ctime_ns = ? WHERE disk_id = 't1' AND file_id = (SELECT id FROM files WHERE lpath = CAST('big' AS BLOB))", st.Ctim.Nano())
	var k HashKeeper
	s.endAfter("t2", 2)
	if out := b.slice(&k, true); !out.Left || !k.Kept() {
		t.Fatalf("left %v, kept %v", out.Left, k.Kept())
	}
	wantReads(t, s, 4, 2)
	s.endAfter("", 0)
	if out := b.slice(&k, true); out.Left || k.Kept() {
		t.Errorf("the slice after: left %v, kept %v", out.Left, k.Kept())
	}
	wantReads(t, s, 4, 4)
	if got := b.verifiedOn("big"); got != "t1,t2" {
		t.Errorf("the copies of big verified on %q", got)
	}
}

// Drop lets go of the read kept and closes its copy: the file is read from its start.
func TestAKeptReadLetGoIsReadFromItsStart(t *testing.T) {
	b, s := bigBench(t)
	var k HashKeeper
	k.Drop()
	s.endAfter("t1", 2)
	if out := b.slice(&k, true); !out.Left || !k.Kept() {
		t.Fatalf("left %v, kept %v", out.Left, k.Kept())
	}
	k.Drop()
	if k.Kept() || s.held("t1") != 0 || s.closes["t1"] != 1 {
		t.Fatalf("let go: kept %v, its copy held open %d times, closed %d times", k.Kept(), s.held("t1"), s.closes["t1"])
	}
	k.Drop()
	s.endAfter("", 0)
	if out := b.slice(&k, true); out.Left || k.Kept() {
		t.Errorf("the slice after: left %v, kept %v", out.Left, k.Kept())
	}
	wantReads(t, s, 6, 4)
	if got := b.verifiedOn("big"); got != "t1,t2" {
		t.Errorf("the copies of big verified on %q", got)
	}
}

// A slice that may start no file, as one past the end of maintenance.window, goes on with the read kept and reads
// nothing else: neither a file before it, nor one after it, and it says that some are left.
func TestASliceThatStartsNoFileGoesOnWithTheReadKept(t *testing.T) {
	b, s := bigBench(t)
	var k HashKeeper
	if out := b.slice(&k, false); !out.Left || k.Kept() || b.hashed() != "" {
		t.Fatalf("nothing kept, and no file to start: left %v, kept %v, hashed %q", out.Left, k.Kept(), b.hashed())
	}
	wantReads(t, s, 0, 0)
	s.endAfter("t1", 2)
	if out := b.slice(&k, true); !out.Left || !k.Kept() {
		t.Fatalf("left %v, kept %v", out.Left, k.Kept())
	}
	// A file found since, before big by its path.
	b.write("t1", "a", "a")
	b.now += int64(time.Second)
	b.scan(Options{})
	s.endAfter("", 0)
	if out := b.slice(&k, false); !out.Left || k.Kept() {
		t.Errorf("the slice that starts no file: left %v, kept %v", out.Left, k.Kept())
	}
	wantReads(t, s, 4, 4)
	if got := b.hashed(); got != "big" {
		t.Errorf("hashed %q, want big alone", got)
	}
	if out := b.slice(&k, true); out.Left || b.hashed() != "a,big,z" {
		t.Errorf("a slice that starts files again: left %v, hashed %q", out.Left, b.hashed())
	}
}

// A read that fails once the read kept goes on is what it is in any read: on a disk that confirms, read once more past
// the cache, then the copy's fault, corrupt, its file taking its hash from the copy read before (specs.md §15.10, §16).
func TestAReadThatFailsOnceTheKeptReadGoesOn(t *testing.T) {
	b, s := bigBench(t)
	var k HashKeeper
	s.endAfter("t2", 2)
	if out := b.slice(&k, true); !out.Left || !k.Kept() {
		t.Fatalf("left %v, kept %v", out.Left, k.Kept())
	}
	s.endAfter("", 0)
	s.failOn, s.failFrom = "t2", 3
	out := b.slice(&k, true)
	if out.Left || k.Kept() || !out.Found {
		t.Errorf("the slice after: left %v, kept %v, found %v", out.Left, k.Kept(), out.Found)
	}
	wantReads(t, s, 4, 4)
	if got := b.copyStates("big"); !strings.Contains(got, "t2 corrupt") || strings.Contains(got, "t1 corrupt") {
		t.Errorf("the copies of big: %s", got)
	}
	if got := b.verifiedOn("big"); got != "t1" {
		t.Errorf("the copies of big verified on %q, want t1", got)
	}
	if got := b.count("SELECT count(*) FROM disks WHERE state = 'missing'"); got != 0 {
		t.Errorf("%d disks recorded as missing", got)
	}
}

// The read kept goes on before any other file is started, whatever comes before it by its path: a file found since
// waits for it, and one read is kept at a time.
func TestTheKeptReadGoesOnBeforeAnotherFileStarts(t *testing.T) {
	b, s := bigBench(t)
	var k HashKeeper
	s.endAfter("t1", 2)
	if out := b.slice(&k, true); !out.Left || !k.Kept() {
		t.Fatalf("left %v, kept %v", out.Left, k.Kept())
	}
	b.write("t1", "a", "a")
	b.now += int64(time.Second)
	b.scan(Options{})
	// The slice's time ends at the last read of the first copy: gone on with, that is its fourth read, and the slice
	// ends at the first read of the second copy; read from its start, it would be its second, and the slice would end there.
	s.endAfter("t1", 4)
	if out := b.slice(&k, true); !out.Left || !k.Kept() {
		t.Fatalf("the slice after: left %v, kept %v", out.Left, k.Kept())
	}
	wantReads(t, s, 4, 1)
	if got := b.hashed(); got != "" {
		t.Errorf("hashed %q: a file was started before the read kept went on", got)
	}
	if s.held("t1") != 0 || s.held("t2") != 1 {
		t.Errorf("big is held open %d times on t1 and %d on t2, want the copy of t2 alone", s.held("t1"), s.held("t2"))
	}
	s.endAfter("", 0)
	if out := b.slice(&k, true); out.Left || k.Kept() {
		t.Errorf("the last slice: left %v, kept %v", out.Left, k.Kept())
	}
	wantReads(t, s, 4, 4)
	if got := b.hashed(); got != "a,big,z" {
		t.Errorf("hashed %q", got)
	}
}

// A slice that is canceled lets go of the read it took up, its copy closed.
func TestACanceledSliceLetsGoOfTheReadKept(t *testing.T) {
	b, s := bigBench(t)
	var k HashKeeper
	s.endAfter("t1", 2)
	if out := b.slice(&k, true); !out.Left || !k.Kept() {
		t.Fatalf("left %v, kept %v", out.Left, k.Kept())
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := k.HashNew(ctx, b.db, b.config, b, b.now+int64(30*time.Second), true); err == nil {
		t.Error("a canceled slice gave no error")
	}
	if k.Kept() || s.held("t1") != 0 {
		t.Errorf("after a canceled slice: kept %v, its copy held open %d times", k.Kept(), s.held("t1"))
	}
}

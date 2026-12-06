package watch

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
)

// xattrBench gives a bench of one disk with view.xattrs_from_catalog, its clock a few seconds past the real one, as a
// pass's some time after the changes a test makes: a read then vouches for what it read (specs.md §21.2).
func xattrBench(t *testing.T) *bench {
	t.Helper()
	b := newBenchView(t, "xattrs_from_catalog = true\n", "", "t1")
	b.now = time.Now().UnixNano() + 5_000_000_000
	return b
}

func (b *bench) setXattr(path, name, value string) {
	b.t.Helper()
	if err := syscall.Setxattr(filepath.Join(b.media("t1"), path), name, []byte(value), 0); err != nil {
		b.t.Fatal(err)
	}
}

// xattrReads gives when each read the catalog holds of t1 was made, by path.
func (b *bench) xattrReads() map[string]int64 {
	b.t.Helper()
	rows, err := b.db.QueryContext(b.t.Context(), "SELECT CAST(lpath AS TEXT), read_ns FROM xattr_reads WHERE disk_id = 't1'")
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int64{}
	for rows.Next() {
		var path string
		var at int64
		if err := rows.Scan(&path, &at); err != nil {
			b.t.Fatal(err)
		}
		out[path] = at
	}
	if err := rows.Err(); err != nil {
		b.t.Fatal(err)
	}
	return out
}

// xattrValues gives the values the catalog holds of t1, path:name=value, in byte order.
func (b *bench) xattrValues() string {
	b.t.Helper()
	return b.text("SELECT group_concat(v, ' ') FROM (SELECT CAST(lpath AS TEXT) || ':' || CAST(name AS TEXT) || '=' || " +
		"CAST(value AS TEXT) AS v FROM xattr_values WHERE disk_id = 't1' ORDER BY lpath, name)")
}

// readsAt says, of each path a test expects read, when; the others, none.
func readsAt(at int64, paths ...string) map[string]int64 {
	out := map[string]int64{}
	for _, p := range paths {
		out[p] = at
	}
	return out
}

// xattrTree writes, on t1, files and folders with attributes, and a link at the top, which has none of its own.
func xattrTree(b *bench) {
	b.t.Helper()
	b.write("t1", "Films/a.mkv", "a")
	b.write("t1", "Films/b.mkv", "b")
	b.write("t1", "Series/S01/e01.mkv", "e")
	b.write("t1", "top.mkv", "t")
	if err := os.Symlink("top.mkv", filepath.Join(b.media("t1"), "link")); err != nil {
		b.t.Fatal(err)
	}
	b.setXattr("Films/a.mkv", "user.DOSATTRIB", "0x10")
	b.setXattr("Films", "user.DOSATTRIB", "0x11")
	b.setXattr("Series/S01/e01.mkv", "user.b", "2")
	b.setXattr("Series/S01/e01.mkv", "user.a", "1")
	b.setXattr("top.mkv", "user.DOSATTRIB", "0x20")
}

// xattrNames is what xattrTree holds that a look reads: each file and each folder, never the link.
var xattrNames = []string{"Films", "Films/a.mkv", "Films/b.mkv", "Series", "Series/S01", "Series/S01/e01.mkv", "top.mkv"}

// With view.xattrs_from_catalog, a walk of the whole disk reads the user. attributes of each file and each folder it
// finds, a name with none read all the same, and never a link's; a walk after it reads again only what the catalog
// holds no read of as it is now, as a read of another inode or another change time is not (specs.md §21.2).
func TestALookReadsWhatTheCatalogHoldsNoReadOf(t *testing.T) {
	b := xattrBench(t)
	xattrTree(b)
	first := b.now
	if out := b.scan(Options{}); out.Partial() {
		t.Fatalf("the look was not whole: %+v", out.Disks[0])
	}
	if got, want := b.xattrReads(), readsAt(first, xattrNames...); !maps.Equal(got, want) {
		t.Errorf("read %v, want %v", got, want)
	}
	const values = "Films:user.DOSATTRIB=0x11 Films/a.mkv:user.DOSATTRIB=0x10 Series/S01/e01.mkv:user.a=1 " +
		"Series/S01/e01.mkv:user.b=2 top.mkv:user.DOSATTRIB=0x20"
	if got := b.xattrValues(); got != values {
		t.Errorf("the catalog holds %s", got)
	}

	// Nothing changed: nothing is read again.
	b.now += 1_000_000_000
	b.scan(Options{})
	if got, want := b.xattrReads(), readsAt(first, xattrNames...); !maps.Equal(got, want) {
		t.Errorf("unchanged, read %v, want %v", got, want)
	}

	// A read of another inode, or of another change time, is read again, the names before it in byte order left as
	// they are, as a read the catalog holds as it is now.
	if _, err := b.db.ExecContext(t.Context(), "UPDATE xattr_reads SET file_key = 'another' WHERE lpath = CAST('Films/b.mkv' AS BLOB)"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.ExecContext(t.Context(), "UPDATE xattr_reads SET ctime_ns = ctime_ns - 1 WHERE lpath = CAST('Series' AS BLOB)"); err != nil {
		t.Fatal(err)
	}
	b.now += 1_000_000_000
	b.scan(Options{})
	want := readsAt(first, xattrNames...)
	want["Films/b.mkv"], want["Series"] = b.now, b.now
	if got := b.xattrReads(); !maps.Equal(got, want) {
		t.Errorf("after two reads made stale, read %v, want %v", got, want)
	}
	if got := b.text("SELECT file_key FROM xattr_reads WHERE lpath = CAST('Films/b.mkv' AS BLOB)"); got == "another" {
		t.Errorf("the read of another inode stays")
	}
	if got := b.xattrValues(); got != values {
		t.Errorf("the catalog holds %s", got)
	}
}

// With view.xattrs_from_catalog off, the default, a look reads no attribute, and the catalog holds none.
func TestALookReadsNoAttributeWithTheKeyOff(t *testing.T) {
	b := newBench(t, "t1")
	b.now = time.Now().UnixNano() + 5_000_000_000
	xattrTree(b)
	if out := b.scan(Options{}); out.Partial() {
		t.Fatalf("the look was not whole: %+v", out.Disks[0])
	}
	if got := b.xattrReads(); len(got) != 0 {
		t.Errorf("read %v", got)
	}
}

// A look limited to names reads none of what it finds that the catalog holds a read of as it is now, the folders on
// its way to them included, which it finds too.
func TestALookAtANameReadsNothingTheCatalogHolds(t *testing.T) {
	b := xattrBench(t)
	xattrTree(b)
	first := b.now
	b.scan(Options{})
	b.now += 1_000_000_000
	verdicts, err := disks.CheckAll(t.Context(), b, b.config.Disks)
	if err != nil {
		t.Fatal(err)
	}
	look := &Look{Write: true, Names: []Named{{Path: "Series/S01/e01.mkv"}, {Path: "Films/a.mkv"}}}
	if _, err := LookAtDisk(t.Context(), b.db, b.config, b, &b.config.Disks[0], verdicts[0], b.now, look); err != nil {
		t.Fatal(err)
	}
	if got, want := b.xattrReads(), readsAt(first, xattrNames...); !maps.Equal(got, want) {
		t.Errorf("read %v, want %v", got, want)
	}
}

// xattrSteer steers the reads of attributes of a disk, from its first one, which comes after the walk: it adds
// attributes to what the disk gives of a name, changes what the stat of the name just read gives, and counts the
// folders opened.
type xattrSteer struct {
	reading bool
	last    string
	extra   map[string]map[string][]byte
	stat    func(st *fsx.Stat)
	opened  map[string]int
}

// xattrDisk is a disk's folder, steered.
type xattrDisk struct {
	fsx.Dir
	s *xattrSteer
}

func (s *xattrSteer) wrap(_ string, d fsx.Dir) fsx.Dir { return &xattrDisk{Dir: d, s: s} }

func (d *xattrDisk) OpenDir(name string) (fsx.Dir, error) {
	d.s.opened[name]++
	below, err := d.Dir.OpenDir(name)
	if err != nil {
		return nil, err //nolint:wrapcheck // a test double
	}
	return &xattrDisk{Dir: below, s: d.s}, nil
}

func (d *xattrDisk) Xattrs(name, namespace string) (map[string][]byte, error) {
	d.s.reading, d.s.last = true, name
	attrs, err := d.Dir.Xattrs(name, namespace)
	if err != nil {
		return nil, err //nolint:wrapcheck // a test double
	}
	if attrs == nil {
		attrs = map[string][]byte{}
	}
	maps.Copy(attrs, d.s.extra[name])
	return attrs, nil
}

func (d *xattrDisk) Stat(name string) (fsx.Stat, error) {
	st, err := d.Dir.Stat(name)
	if err == nil && d.s.reading && name == d.s.last && d.s.stat != nil {
		d.s.stat(&st)
		d.s.last = ""
	}
	return st, err //nolint:wrapcheck // a test double
}

func newSteer() *xattrSteer {
	return &xattrSteer{extra: map[string]map[string][]byte{}, opened: map[string]int{}}
}

// A name whose attributes, names and values together, pass 64 KiB is not read: the disk gives them (specs.md §21.2).
func TestAttributesPastTheBoundAreNotRead(t *testing.T) {
	for _, tc := range []struct {
		name  string
		attrs map[string]int
		read  bool
	}{
		{"at the bound", map[string]int{"user.big": maxXattrBytes - len("user.big")}, true},
		{"one byte past it", map[string]int{"user.big": maxXattrBytes - len("user.big") + 1}, false},
		{"two that pass it together", map[string]int{"user.one": 40_000, "user.two": 40_000}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := xattrBench(t)
			b.write("t1", "Films/a.mkv", "a")
			s := newSteer()
			s.extra["a.mkv"] = map[string][]byte{}
			for name, size := range tc.attrs {
				s.extra["a.mkv"][name] = []byte(strings.Repeat("x", size))
			}
			b.wrap = s.wrap
			if out := b.scan(Options{}); out.Partial() {
				t.Fatalf("the look was not whole: %+v", out.Disks[0])
			}
			if _, got := b.xattrReads()["Films/a.mkv"]; got != tc.read {
				t.Errorf("read %v, want %v", got, tc.read)
			}
		})
	}
}

// A name whose inode or change time the stat after the read finds other than the walk did changed in between: what was
// read is not kept, and the next look reads it.
func TestANameChangedDuringItsReadIsNotKept(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(st *fsx.Stat)
		read   bool
	}{
		{"unchanged", func(*fsx.Stat) {}, true},
		{"another inode", func(st *fsx.Stat) { st.Ino++ }, false},
		{"another change time", func(st *fsx.Stat) { st.Ctime.Nsec = (st.Ctime.Nsec + 1) % 1_000_000_000 }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := xattrBench(t)
			b.write("t1", "Films/a.mkv", "a")
			s := newSteer()
			s.stat = func(st *fsx.Stat) {
				if st.Kind == fsx.KindFile {
					tc.change(st)
				}
			}
			b.wrap = s.wrap
			if out := b.scan(Options{}); out.Partial() {
				t.Fatalf("the look was not whole: %+v", out.Disks[0])
			}
			if _, got := b.xattrReads()["Films/a.mkv"]; got != tc.read {
				t.Errorf("read %v, want %v", got, tc.read)
			}
		})
	}
}

// The reads of a folder's names hold it open between them: a second name read again there opens nothing more.
func TestTheReadsOfAFolderOpenItOnce(t *testing.T) {
	b := xattrBench(t)
	xattrTree(b)
	b.scan(Options{})
	stale := func(paths ...string) int {
		t.Helper()
		for _, p := range paths {
			if _, err := b.db.ExecContext(t.Context(), "UPDATE xattr_reads SET file_key = 'another' WHERE lpath = CAST(? AS BLOB)", p); err != nil {
				t.Fatal(err)
			}
		}
		s := newSteer()
		b.wrap = s.wrap
		b.now += 1_000_000_000
		if out := b.scan(Options{}); out.Partial() {
			t.Fatalf("the look was not whole: %+v", out.Disks[0])
		}
		if got := b.xattrReads(); !slices.ContainsFunc(paths, func(p string) bool { return got[p] == b.now }) {
			t.Fatalf("%q not read again: %v", paths, got)
		}
		return s.opened["Films"]
	}
	one := stale("Films/a.mkv")
	if two := stale("Films/a.mkv", "Films/b.mkv"); two != one {
		t.Errorf("Films opened %d times for one name read again, %d for two", one, two)
	}
}

// A name gone or out of reach between the walk and the read is not read, and the look stays whole; a read the disk
// answers otherwise interrupts it, as a walk's would (specs.md §15.10).
func TestAReadThatFailsInterruptsTheLookOrNot(t *testing.T) {
	for _, tc := range []struct {
		name, call string
		err        error
		whole      bool
	}{
		{"attributes gone", "xattrs", syscall.ENOENT, true},
		{"attributes out of reach", "xattrs", syscall.EACCES, true},
		{"attributes unreadable", "xattrs", syscall.EIO, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := xattrBench(t)
			b.write("t1", "Films/a.mkv", "a")
			b.write("t1", "Films/b.mkv", "b")
			b.wrap = failing(tc.call, "a.mkv", tc.err)
			out := b.scan(Options{})
			if out.Partial() == tc.whole {
				t.Fatalf("whole %v, want %v: %+v", !out.Partial(), tc.whole, out.Disks[0])
			}
			if !tc.whole {
				return
			}
			got := b.xattrReads()
			if _, ok := got["Films/a.mkv"]; ok {
				t.Errorf("a.mkv read: %v", got)
			}
			if _, ok := got["Films/b.mkv"]; !ok {
				t.Errorf("b.mkv not read: %v", got)
			}
		})
	}
}

// keyOfFile gives the inode number of a file of t1, as a walk's key.
func keyOfFile(t *testing.T, b *bench, path string) string {
	t.Helper()
	var st syscall.Stat_t
	if err := syscall.Stat(filepath.Join(b.media("t1"), path), &st); err != nil {
		t.Fatal(err)
	}
	return strconv.FormatUint(st.Ino, 10)
}

// The key of a read is the inode of what it read.
func TestAReadKeepsTheInodeItRead(t *testing.T) {
	b := xattrBench(t)
	b.write("t1", "Films/a.mkv", "a")
	b.scan(Options{})
	if got, want := b.text("SELECT file_key FROM xattr_reads WHERE lpath = CAST('Films/a.mkv' AS BLOB)"), keyOfFile(t, b, "Films/a.mkv"); got != want {
		t.Errorf("key %s, want %s", got, want)
	}
}

package jobs

import (
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/integrity"
	"github.com/peondusud/atoll/internal/trash"
)

// misreads is a disk that gives a byte wrong at the first reads of one chunk of the files of one name, as a cable or a
// controller does, and what it holds at every read after them.
type misreads struct {
	mu    sync.Mutex
	name  string
	chunk int64
	left  int
	// reads counts the reads of those files, and at is called before each, with how many came before it; end is the
	// furthest byte a read asked for.
	reads int
	at    func(before int)
	end   int64
}

func (m *misreads) spoil(name string, p []byte, off int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if name != m.name {
		return
	}
	m.reads++
	at := m.chunk * integrity.ChunkSize
	if m.left == 0 || at < off || at >= off+int64(len(p)) {
		return
	}
	m.left--
	p[at-off] ^= 0xff
}

type misreadDir struct {
	fsx.Dir
	m *misreads
}

func (d *misreadDir) Unwrap() fsx.Dir { return d.Dir }

func (d *misreadDir) OpenDir(name string) (fsx.Dir, error) {
	sub, err := d.Dir.OpenDir(name)
	if err != nil {
		return nil, err //nolint:wrapcheck // a test double
	}
	return &misreadDir{Dir: sub, m: d.m}, nil
}

func (d *misreadDir) OpenFile(name string) (fsx.File, error) {
	f, err := d.Dir.OpenFile(name)
	if err != nil {
		return nil, err //nolint:wrapcheck // a test double
	}
	return &misreadFile{File: f, name: name, m: d.m}, nil
}

type misreadFile struct {
	fsx.File
	name string
	m    *misreads
}

func (f *misreadFile) ReadAt(p []byte, off int64) (int, error) {
	if f.name == f.m.name {
		f.m.mu.Lock()
		before := f.m.reads
		f.m.end = max(f.m.end, off+int64(len(p)))
		f.m.mu.Unlock()
		if f.m.at != nil {
			f.m.at(before)
		}
	}
	n, err := f.File.ReadAt(p, off)
	f.m.spoil(f.name, p[:n], off)
	return n, err //nolint:wrapcheck // a test double
}

// rottenPool is a film two disks hold, verified a month ago, with its copy to t3 queued: it gives the disk that copy
// reads from, and the other.
func rottenPool(t *testing.T) (b *bench, data []byte, src, other string) {
	t.Helper()
	return rottenPoolOf(t, film())
}

// rottenPoolOf is rottenPool for a film of the bytes given.
func rottenPoolOf(t *testing.T, film []byte) (b *bench, data []byte, src, other string) {
	t.Helper()
	b = newBenchWith(t, "[defaults]\nreplicas = 2\nsettle = \"0s\"\n", "t1", "t2", "t3")
	data = film
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a.mkv", string(data))
	}
	b.scan(true)
	b.now += int64(month)
	b.replicate("a.mkv", ReplicateOptions{})
	src = b.text("SELECT src_disk FROM jobs WHERE dst_disk = 't3'")
	other = map[string]string{"t1": "t2", "t2": "t1"}[src]
	return b, data, src, other
}

// toT3 runs the copy to t3 at once, and gives how it ended.
func (b *bench) toT3() string {
	b.t.Helper()
	items, _ := b.replicate("a.mkv", ReplicateOptions{Now: true})
	if len(items) != 1 || items[0].Disk != "t3" {
		b.t.Fatalf("%+v, want one copy to t3", items)
	}
	return items[0].Outcome
}

// left says what a run left of the film: each copy's state, the file's, the jobs, the corrupt events and the parts of t3.
func (b *bench) left() string {
	b.t.Helper()
	return b.rows("SELECT disk_id || ' ' || state AS x FROM copies ORDER BY disk_id") + "; " + b.text("SELECT state FROM files") + "; " +
		b.rows("SELECT state || ' ' || attempts AS x FROM jobs") + "; " +
		b.rows("SELECT json_extract(data, '$.disk') AS x FROM events WHERE kind = 'corrupt'") + "; " + strconv.Itoa(len(b.parts("t3")))
}

// A copy whose part verifies and does not read as its file's hash reads its source again whole past the cache, as the
// scrub reads a copy with a chunk that does not match (specs.md §14.2, §16; the maintainer, 2026-12-10): a source that
// still does not read as the hash, its size and times unchanged, is corrupt, and its file with it, with the event; the
// copy to make goes with its part and its job, and the next plan reads the other copy. Before, the copy ended changed
// and was made again whole every settle, with no event, until a scrub found its source.
func TestACopyFindsItsSourceRotten(t *testing.T) {
	b, data, src, other := rottenPool(t)
	if got := b.text("SELECT original_disk FROM files"); got != src {
		t.Fatalf("the original is on %s, and the copy reads %s", got, src)
	}
	b.rotChunks(src, "a.mkv", data, 1)
	if got := b.toT3(); got != trash.OutcomeChanged {
		t.Fatalf("the copy ended %q", got)
	}
	// The end of the run works the file out again: its original is a copy that holds its content (specs.md §7).
	if got := b.text("SELECT original_disk FROM files"); got != other {
		t.Errorf("the original is on %s, want %s", got, other)
	}
	want := map[string]string{"t1": "t1 corrupt, t2 ok", "t2": "t1 ok, t2 corrupt"}[src] + "; corrupt; ; " + src + "; 0"
	if got := b.left(); got != want {
		t.Fatalf("left %q, want %q", got, want)
	}
	if b.exists("t3", "media/a.mkv") {
		t.Fatal("the rotten bytes were copied")
	}
	if got := b.text("SELECT group_concat(state) FROM ops WHERE kind = 'create'"); got != "undone" {
		t.Errorf("the operation is %q", got)
	}
	// The next plan chooses the copy that holds the file's content.
	if got := b.toT3(); got != OutcomeReplicated {
		t.Fatalf("the copy from the other disk ended %q", got)
	}
	if b.read("t3", "a.mkv") != string(data) || b.read(other, "a.mkv") != string(data) {
		t.Error("the copy made does not hold the film")
	}
}

// A source nothing tells from another version is no rot: never verified, its file is a conflict, every version kept,
// and nothing is written or copied (specs.md §15.7, §16).
func TestACopyFromASourceNeverVerifiedThatIsNotItsFileIsAConflict(t *testing.T) {
	b, data, src, _ := rottenPool(t)
	rotten := b.rotChunks(src, "a.mkv", data, 1)
	b.exec("UPDATE copies SET verified_ns = NULL WHERE disk_id = ?", src)
	if got := b.toT3(); got != trash.OutcomeChanged {
		t.Fatalf("the copy ended %q", got)
	}
	if got := b.left(); got != "t1 ok, t2 ok; conflict; ; ; 0" {
		t.Errorf("left %q", got)
	}
	if b.exists("t3", "media/a.mkv") || b.read(src, "a.mkv") != string(rotten) {
		t.Error("a version was copied or written over")
	}
}

// A source that read wrong once and reads as its file's hash past the cache is no rot: the part goes, the job is put
// back, and the next run makes the copy (specs.md §14.2).
func TestACopyWhoseSourceReadWrongOnceIsMadeAgain(t *testing.T) {
	b, data, src, _ := rottenPool(t)
	m := &misreads{name: "a.mkv", chunk: 1, left: 1}
	b.tops[b.dirs[src]] = func(top fsx.Dir) fsx.Dir { return &misreadDir{Dir: top, m: m} }
	if got := b.toT3(); got != trash.OutcomeIOError {
		t.Fatalf("the copy ended %q", got)
	}
	if got := b.left(); got != "t1 ok, t2 ok, t3 pending; pending; queued 1; ; 0" {
		t.Errorf("left %q", got)
	}
	if m.left != 0 {
		t.Fatal("nothing was read wrong")
	}
	if got := b.toT3(); got != OutcomeReplicated || b.read("t3", "a.mkv") != string(data) {
		t.Errorf("the second run ended %q", got)
	}
}

// A source of whole chunks is read again chunk by chunk: as many reads as the copy made of it, none past its end and
// none that asks for nothing.
func TestACopyReadsASourceOfWholeChunksAgainChunkByChunk(t *testing.T) {
	b, data, src, _ := rottenPoolOf(t, film()[:2*integrity.ChunkSize])
	m := &misreads{name: "a.mkv"}
	b.tops[b.dirs[src]] = func(top fsx.Dir) fsx.Dir { return &misreadDir{Dir: top, m: m} }
	b.rotChunks(src, "a.mkv", data, 1)
	if got := b.toT3(); got != trash.OutcomeChanged {
		t.Fatalf("the copy ended %q", got)
	}
	if got := b.text("SELECT state FROM copies WHERE disk_id = ?", src); got != "corrupt" {
		t.Errorf("the source is %q", got)
	}
	if m.reads != 4 || m.end != int64(len(data)) {
		t.Errorf("%d reads of the source up to byte %d, want its two chunks twice, up to %d", m.reads, m.end, len(data))
	}
}

// A source that reads wrong at both reads the same way is its copy's fault as much as one that rotted on the platter:
// nothing tells them apart, and the second read confirms. Its copy was verified by a read begun long after its last
// change, so that its times tell rot from an edit (racy-conflict, specs.md §16).
func TestACopyWhoseSourceReadsWrongTwiceFindsItCorrupt(t *testing.T) {
	b, _, src, _ := rottenPool(t)
	b.exec("UPDATE copies SET verify_began_ns = ctime_ns + 3600000000000 WHERE disk_id = ?", src)
	m := &misreads{name: "a.mkv", chunk: 1, left: 2}
	b.tops[b.dirs[src]] = func(top fsx.Dir) fsx.Dir { return &misreadDir{Dir: top, m: m} }
	if got := b.toT3(); got != trash.OutcomeChanged {
		t.Fatalf("the copy ended %q", got)
	}
	if got := b.text("SELECT state FROM copies WHERE disk_id = ?", src); got != "corrupt" || m.left != 0 {
		t.Errorf("the source is %q, %d misreads left", got, m.left)
	}
}

// A source its user changes before it is read again, or while it is, is a modification, as before: the copy ends
// changed, its job waits settle, and nothing is concluded of the source (specs.md §14.1, §16). The film has three
// chunks: the copy reads them, and the fifth read of the source is the second chunk of its second read.
func TestACopyWhoseSourceChangesWhileReadAgainIsChanged(t *testing.T) {
	for _, point := range []string{"before the second read", "during the second read"} {
		t.Run(point, func(t *testing.T) {
			b, data, src, _ := rottenPool(t)
			b.rotChunks(src, "a.mkv", data, 1)
			edit := func() { b.write(src, "a.mkv", string(data[:len(data)-1])+"!") }
			m := &misreads{name: "a.mkv"}
			b.tops[b.dirs[src]] = func(top fsx.Dir) fsx.Dir { return &misreadDir{Dir: top, m: m} }
			if point == "before the second read" {
				b.at["verified"] = edit
			} else {
				m.at = func(before int) {
					if before == 4 {
						edit()
					}
				}
			}
			if got := b.toT3(); got != trash.OutcomeChanged {
				t.Fatalf("the copy ended %q", got)
			}
			// A source found changed before its second read is not read again, and no read asks for more than the
			// source held when the copy began.
			if want := map[string]int{"before the second read": 3, "during the second read": 6}[point]; m.reads != want {
				t.Errorf("%d reads of the source, want %d", m.reads, want)
			}
			if m.end != int64(len(data)) {
				t.Errorf("a read asked up to byte %d of a source of %d", m.end, len(data))
			}
			if got := b.left(); got != "t1 ok, t2 ok, t3 pending; pending; queued 1; ; 0" {
				t.Errorf("left %q", got)
			}
		})
	}
}

// A source whose disk is lost while it is asked concludes nothing (invariant 4): the copy ends as one whose source
// cannot be read, its part kept and its job put back, and the next run, the disk there again, reads the source again
// and says what it holds.
func TestACopyWhoseSourcesDiskIsLostWhileAskedConcludesNothing(t *testing.T) {
	for _, tc := range []struct {
		name, call string
		nth        int
	}{
		{"at the look before the second read", "stat", 1},
		{"at the page cache", "dropcache", 1},
		{"at the look after the second read", "stat", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, data, src, _ := rottenPool(t)
			b.rotChunks(src, "a.mkv", data, 1)
			asked, seen := false, 0
			b.at["verified"] = func() { asked = true }
			b.fail[b.dirs[src]] = func(call, name string) error {
				if !asked || call != tc.call || name != "a.mkv" {
					return nil
				}
				if seen++; seen == tc.nth {
					return syscall.ENODEV
				}
				return nil
			}
			if got := b.toT3(); got != trash.OutcomeIOError {
				t.Fatalf("the copy ended %q", got)
			}
			if got := b.left(); got != "t1 ok, t2 ok, t3 pending; pending; queued 1; ; 1" {
				t.Errorf("left %q", got)
			}
			if seen != tc.nth {
				t.Fatalf("%d calls of %s, want %d", seen, tc.call, tc.nth)
			}
			b.fail[b.dirs[src]] = nil
			b.at["verified"] = nil
			b.now += int64(time.Hour)
			if got := b.toT3(); got != trash.OutcomeChanged {
				t.Fatalf("the next run ended %q", got)
			}
			if got := b.text("SELECT state FROM copies WHERE disk_id = ?", src); got != "corrupt" {
				t.Errorf("the source is %q", got)
			}
		})
	}
}

// A source whose disk a copy beside it loses while it is read again concludes nothing either: the copy stops at its
// next chunk, as on that disk's own error (invariant 4), its source as it was and its job left to wait. The source's
// own reads would still succeed here: only the disk lost beside it says to stop.
func TestACopyReadingItsSourceAgainStopsOnceACopyBesideItLosesTheDisk(t *testing.T) {
	t.Parallel()
	p := newParallel(t, ssdAtOnce, map[string]string{"t1": "ssd", "t2": "ssd"}, "t1", "t2")
	paths := p.fill("t1", 2)
	p.scan(true)
	p.slow = 0
	p.rot("t1", paths[0], strings.Repeat("CONTENT 0 ", 10))
	confirmed := func() int {
		p.unreadMu.Lock()
		defer p.unreadMu.Unlock()
		return p.pastCache[p.dirs["t1"]]
	}
	// The first copy is about to read its source again when the second's read fails, on a disk that no longer confirms.
	// The first goes on once that disk was asked to confirm: the session, which is asked under its lock, has it for
	// lost by the time the first asks whether it is.
	asked, lost := make(chan struct{}), make(chan struct{})
	var askedOnce, lostOnce sync.Once
	before := 0
	wait := func(c chan struct{}, what string) {
		select {
		case <-c:
		case <-time.After(30 * time.Second):
			t.Error(what)
		}
	}
	p.fault("t1", func(call, name string) error {
		switch {
		case call == "dropcache" && name == "f00":
			askedOnce.Do(func() { close(asked) })
			wait(lost, "the second copy never read its source")
			for range 3000 {
				if confirmed() > before {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
		case call == "read" && name == "f01":
			wait(asked, "the first copy never read its source again")
			lostOnce.Do(func() {
				before = confirmed()
				p.noLongerConfirms("t1", true)
				close(lost)
			})
			return syscall.EIO
		}
		return nil
	})
	items, err := p.replicateAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Outcome != trash.OutcomeIOError || items[1].Outcome != trash.OutcomeIOError {
		t.Fatalf("%+v", items)
	}
	if got := p.rows("SELECT state AS x FROM copies WHERE disk_id = 't1' ORDER BY file_id") + "; " + p.rows("SELECT state AS x FROM files ORDER BY id"); got != "ok, ok; pending, pending" {
		t.Errorf("the sources and their files are %q", got)
	}
	if got := p.count("SELECT count(*) FROM events WHERE kind = 'corrupt'"); got != 0 {
		t.Errorf("%d corrupt events", got)
	}
	if got := p.count("SELECT count(*) FROM jobs WHERE state = 'queued'"); got != 2 {
		t.Errorf("%d jobs wait, want both", got)
	}
	if got := p.text("SELECT state FROM disks WHERE id = 't1'"); got != "missing" {
		t.Errorf("t1 is %s", got)
	}
}

// A chunk that cannot be read at the second read, on a disk that confirms, is the source's fault as at the first
// (specs.md §14.2, §16; the maintainer, 2026-12-09): the source is corrupt; and a disk that does not confirm is lost,
// the copy waiting.
func TestACopyWhoseSourceCannotBeReadAgain(t *testing.T) {
	for _, tc := range []struct {
		name     string
		confirms bool
		outcome  string
		disk     string
		corrupt  int
	}{
		{"a disk that confirms", true, trash.OutcomeIOError, "online", 1},
		{"a disk that does not", false, trash.OutcomeIOError, "missing", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, data, src, _ := rottenPool(t)
			b.rotChunks(src, "a.mkv", data, 1)
			sec := b.badChunks(src, "a.mkv")
			if !tc.confirms {
				sec.failed = func() { b.unread[b.dirs[src]] = true }
			}
			b.at["verified"] = func() {
				sec.mu.Lock()
				sec.bad["a.mkv"][2] = true
				sec.mu.Unlock()
			}
			if got := b.toT3(); got != tc.outcome {
				t.Fatalf("the copy ended %q", got)
			}
			if got := b.text("SELECT state FROM disks WHERE id = ?", src); got != tc.disk {
				t.Errorf("the source's disk is %q", got)
			}
			if got := b.count("SELECT count(*) FROM events WHERE kind = 'corrupt'"); got != tc.corrupt {
				t.Errorf("%d corrupt events", got)
			}
			if got := b.count("SELECT count(*) FROM jobs"); got != 1-tc.corrupt {
				t.Errorf("%d jobs", got)
			}
		})
	}
}

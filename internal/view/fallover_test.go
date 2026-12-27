package view

import (
	"cmp"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/vectors"
)

type viewFalloverCopy struct {
	viewReadCopy
	Size       *int64 `json:"size"`
	MtimeNS    *int64 `json:"mtime_ns"`
	CtimeNS    *int64 `json:"ctime_ns"`
	FileKey    string `json:"file_key"`
	CreationNS *int64 `json:"creation_ns"`
}

type viewFalloverLook struct {
	Size    int64  `json:"size"`
	MtimeNS int64  `json:"mtime_ns"`
	CtimeNS int64  `json:"ctime_ns"`
	FileKey string `json:"file_key"`
}

type viewFalloverVector struct {
	CacheInView bool `json:"cache_in_view"`
	// AtOpen says that the copy on the disk read could not be opened: nothing was read yet, and no look is given.
	AtOpen       bool               `json:"at_open"`
	Disks        []viewReadDisk     `json:"disks"`
	FirstSeenNS  *int64             `json:"first_seen_ns"`
	FileState    solver.State       `json:"file_state"`
	ConflictHeld bool               `json:"conflict_held"`
	Copies       []viewFalloverCopy `json:"copies"`
	Read         string             `json:"read"`
	Look         *viewFalloverLook  `json:"look"`
	Failed       []string           `json:"failed"`
	Policy       string             `json:"policy"`
	Classes      []string           `json:"classes"`
	Fallover     []string           `json:"fallover"`
	Note         string             `json:"note"`
}

// TestFalloverVectors: which copies a read that failed falls over to, best first (specs.md §21.2).
func TestFalloverVectors(t *testing.T) {
	for i, v := range vectors.Load[viewFalloverVector](t, "view_fallover.json") {
		var list []Disk
		for _, d := range v.Disks {
			list = append(list, Disk{ID: d.ID, Position: d.Position, State: d.State, Cache: d.Role == "cache" && !v.CacheInView, Tags: d.Tags})
		}
		var copies []Copy
		for _, c := range v.Copies {
			createdBy := solver.CreatedByUser
			if c.CreatedBy != nil {
				createdBy = *c.CreatedBy
			}
			copies = append(copies, Copy{Disk: c.Disk, State: c.State, GoneKind: c.GoneKind, OldPath: c.OldPath, FirstSeenNS: c.FirstSeenNS, CreatedBy: createdBy,
				Unverified: c.Unverified, Size: c.Size, MtimeNS: c.MtimeNS, CtimeNS: c.CtimeNS, FileKey: c.FileKey, CreationNS: c.CreationNS})
		}
		file := &File{State: cmp.Or(v.FileState, solver.StateOK), ConflictHeld: v.ConflictHeld, FirstSeenNS: fileFirstSeen(v.FirstSeenNS, copies), Copies: copies}
		policy := ReadPolicy{PreferSpinning: v.Policy == "prefer-spinning", Classes: v.Classes}
		if v.Policy != "oldest" && v.Policy != "prefer-spinning" {
			t.Fatalf("vector %d: policy %q", i, v.Policy)
		}
		var look *CopyLook
		if v.Look != nil {
			look = &CopyLook{Size: v.Look.Size, MtimeNS: v.Look.MtimeNS, CtimeNS: v.Look.CtimeNS, FileKey: v.Look.FileKey}
		}
		got, err := Fallover(list, file, v.Read, look, v.Failed, policy)
		if v.AtOpen {
			got, err = OpenFallover(list, file, v.Read, v.Failed, policy)
		}
		if err != nil || !slices.Equal(got, v.Fallover) {
			t.Errorf("vector %d (%s): %q, %v; want %q", i, v.Note, got, err, v.Fallover)
		}
	}
}

// falloverBench is readBench with the rows of both copies brought to what their disks hold, as a walk leaves them, and
// each disk's reads failing with EIO while its switch is on.
type falloverBench struct {
	t     *testing.T
	tree  *Tree
	roots *DiskRoots
	top   string
	fails map[string]*atomic.Bool
	// failing runs as a read of a disk is about to fail, nil for nothing.
	failing func()
}

func newFalloverBench(t *testing.T) *falloverBench {
	t.Helper()
	tree, roots, top := readBenchAt(t, [2]string{"online", "online"}, [2]string{})
	b := &falloverBench{t: t, tree: tree, roots: roots, top: top, fails: map[string]*atomic.Bool{}}
	for _, id := range []string{"t1", "t2"} {
		dir, err := fsx.OpenDir(filepath.Join(top, id))
		if err != nil {
			t.Fatal(err)
		}
		fails := &atomic.Bool{}
		b.fails[id] = fails
		roots.Set(id, fsx.Fault(dir, func(call, _ string) error {
			if call == "read" && fails.Load() {
				if b.failing != nil {
					b.failing()
				}
				return syscall.EIO
			}
			return nil
		}))
		b.rowAsDisk(id)
	}
	return b
}

// rowAsDisk brings the row of a disk's copy to what the disk holds, as a walk does.
func (b *falloverBench) rowAsDisk(id string) {
	b.t.Helper()
	info, err := os.Stat(filepath.Join(b.top, id, "Films", "a.mkv"))
	if err != nil {
		b.t.Fatal(err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		b.t.Fatal("no stat")
	}
	b.exec("UPDATE copies SET size = ?, mtime_ns = ?, ctime_ns = ?, file_key = ? WHERE disk_id = ?", st.Size, st.Mtim.Nano(), st.Ctim.Nano(),
		strconv.FormatUint(st.Ino, 10), id)
}

func (b *falloverBench) exec(q string, args ...any) {
	b.t.Helper()
	if _, err := b.tree.db.ExecContext(b.t.Context(), q, args...); err != nil {
		b.t.Fatal(err)
	}
}

// open opens the file, which presents t1's copy, and reads its first two bytes from it.
func (b *falloverBench) open() *ReadFile {
	b.t.Helper()
	n, err := b.tree.Lookup(b.t.Context(), "Films/a.mkv")
	if err != nil || n == nil || n.Disk != "t1" {
		b.t.Fatalf("the file presents %+v, %v; want t1's original", n, err)
	}
	f, err := b.tree.Open(b.t.Context(), "Films/a.mkv", n)
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = f.Close() })
	two := make([]byte, 2)
	if got, err := f.ReadAt(two, 0); err != nil || got != 2 || string(two) != "fr" || f.Disk() != "t1" {
		b.t.Fatalf("the first read: %q, %v from %s", two[:got], err, f.Disk())
	}
	return f
}

// whole reads the file's seven bytes in one call.
func whole(f *ReadFile) (string, error) {
	buf := make([]byte, 7)
	n, err := f.ReadAt(buf, 0)
	return string(buf[:n]), err
}

// A read of the copy a file holds open that fails is answered, within the same call, from another copy in sync, which
// the file keeps from then on: the view answered EIO while a sound copy stood on another disk, until the daemon
// recorded the disk missing and the program opened the file again (specs.md §21.2; the maintainer, 2026-12-09).
func TestAReadThatFailsFallsOverToACopyInSync(t *testing.T) {
	b := newFalloverBench(t)
	f := b.open()
	b.fails["t1"].Store(true)
	if got, err := whole(f); err != nil || got != "from t2" || f.Disk() != "t2" {
		t.Fatalf("t1 fails its reads: read %q, %v from %s; want the copy in sync on t2, within the call", got, err, f.Disk())
	}
	// It keeps the copy it fell over to, the first disk answering again or not.
	b.fails["t1"].Store(false)
	if got, err := whole(f); err != nil || got != "from t2" {
		t.Errorf("t1 answers again: read %q, %v, want the copy it fell over to, kept", got, err)
	}
	// No third copy: a read that fails there fails, as it did.
	b.fails["t2"].Store(true)
	if got, err := whole(f); !errors.Is(err, syscall.EIO) {
		t.Errorf("t2 fails too: read %q, %v, want EIO", got, err)
	}
	// What reads on in turn, as cat does, goes on from where it was, on the other copy.
	b.fails["t2"].Store(false)
	g := b.open()
	b.fails["t1"].Store(true)
	all, err := io.ReadAll(g)
	if err != nil || string(all) != "from t2" {
		t.Errorf("read on in turn: %q, %v", all, err)
	}
}

// The disk of the copy a file holds open is found lost by the view's own check, which lets go of the copy: the read
// falls over as for any failure, from what the copy's descriptor said when it was opened (specs.md §21.2).
func TestAReadFallsOverOnceTheViewLetGoOfItsDisk(t *testing.T) {
	b := newFalloverBench(t)
	f := b.open()
	b.roots.Drop("t1")
	if got, err := whole(f); err != nil || got != "from t2" || f.Disk() != "t2" {
		t.Errorf("t1 let go of: read %q, %v from %s; want the copy in sync on t2", got, err, f.Disk())
	}
}

// Reads at once on a copy that starts failing fall over once, each answered from the other copy: every one of them
// is in its read of the first copy before any fails.
func TestReadsAtOnceFallOverOnce(t *testing.T) {
	b := newFalloverBench(t)
	f := b.open()
	var in atomic.Int32
	b.failing = func() {
		in.Add(1)
		for start := time.Now(); in.Load() < 16 && time.Since(start) < 5*time.Second; {
			time.Sleep(time.Millisecond)
		}
	}
	b.fails["t1"].Store(true)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if got, err := whole(f); err != nil || got != "from t2" {
				t.Errorf("read %q, %v", got, err)
			}
		})
	}
	wg.Wait()
	if f.turn != 1 || f.Disk() != "t2" || !slices.Equal(f.failed, []string{"t1"}) || in.Load() != 16 {
		t.Errorf("fell over %d times, to %s, past %v, %d reads failing at once; want once, to t2, of 16", f.turn, f.Disk(), f.failed, in.Load())
	}
}

// A copy written in place directly on its disk after the program opened it through the view, whose first bytes the
// program then read, the edit's, and whose disk is lost before the rest is read: its descriptor gives no look any
// more, and the one it gave after the last read that gave bytes, the edit's, is not its row's. No copy stands for it,
// and the read fails, EIO, where the look of the open had it fall over to the old version, the program given the
// edit's first bytes and the old version's rest (flaw 86, conformance/models/README.md; the maintainer's remedy of
// 2026-12-13, "look at each read"). An edit made once the last bytes were given is in none of them: the read falls over.
func TestAReadFallsOverFromNoCopyEditedSinceItsLastBytesOnADiskLost(t *testing.T) {
	edit := func(b *falloverBench) {
		time.Sleep(20 * time.Millisecond)
		g, err := os.OpenFile(filepath.Join(b.top, "t1", "Films", "a.mkv"), os.O_WRONLY, 0)
		if err != nil {
			b.t.Fatal(err)
		}
		if _, err := g.WriteAt([]byte("ED"), 0); err != nil {
			b.t.Fatal(err)
		}
		if err := g.Close(); err != nil {
			b.t.Fatal(err)
		}
	}
	t.Run("edited before bytes given", func(t *testing.T) {
		b := newFalloverBench(t)
		f := b.open()
		edit(b)
		two := make([]byte, 2)
		if n, err := f.ReadAt(two, 0); err != nil || string(two[:n]) != "ED" {
			t.Fatalf("the read after the edit: %q, %v; want the edit's bytes", two[:n], err)
		}
		b.roots.Drop("t1")
		rest := make([]byte, 5)
		if n, err := f.ReadAt(rest, 2); !errors.Is(err, syscall.EIO) || f.Disk() != "t1" {
			t.Errorf("t1 lost after the edit's bytes were given: read %q, %v from %s; want EIO, no bytes of another version", rest[:n], err, f.Disk())
		}
	})
	t.Run("edited after bytes given, taken in, its disk up", func(t *testing.T) {
		b := newFalloverBench(t)
		f := b.open()
		edit(b)
		if err := os.WriteFile(filepath.Join(b.top, "t2", "Films", "a.mkv"), []byte("EDom t2"), 0o644); err != nil {
			t.Fatal(err)
		}
		b.rowAsDisk("t1")
		b.rowAsDisk("t2")
		b.fails["t1"].Store(true)
		rest := make([]byte, 5)
		if n, err := f.ReadAt(rest, 2); !errors.Is(err, syscall.EIO) || f.Disk() != "t1" {
			t.Errorf("t1 fails after an edit since the bytes given was taken in: read %q, %v from %s; want EIO, no bytes of another version", rest[:n], err, f.Disk())
		}
	})
	t.Run("edited after the last bytes given", func(t *testing.T) {
		b := newFalloverBench(t)
		f := b.open()
		edit(b)
		b.roots.Drop("t1")
		rest := make([]byte, 5)
		if n, err := f.ReadAt(rest, 2); err != nil || string(rest[:n]) != "om t2" || f.Disk() != "t2" {
			t.Errorf("t1 lost, edited after the last bytes given: read %q, %v from %s; want the copy in sync on t2", rest[:n], err, f.Disk())
		}
	})
}

// No copy stands for the copy read where nothing says that it holds the same bytes: the read fails as it did, EIO,
// and the file keeps its copy. Each case is a state the catalog or a disk is in when t1's read fails.
func TestAReadThatFailsFallsOverToNoOtherVersion(t *testing.T) {
	rewrite := func(b *falloverBench, id string) {
		if err := os.WriteFile(filepath.Join(b.top, id, "Films", "a.mkv"), []byte("another"), 0o644); err != nil {
			b.t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name string
		set  func(b *falloverBench)
		// before says that set runs before the file is opened.
		before bool
	}{
		{name: "the file is in conflict", set: func(b *falloverBench) { b.exec("UPDATE files SET state = 'conflict', original_disk = 't1'") }},
		{name: "the file, corrupt, holds a conflict", set: func(b *falloverBench) {
			b.exec("UPDATE files SET state = 'corrupt', conflict_held = 1, original_disk = 't1'")
		}},
		{name: "the other copy is stale", set: func(b *falloverBench) { b.exec("UPDATE copies SET state = 'stale' WHERE disk_id = 't2'") }},
		{name: "the other copy is corrupt", set: func(b *falloverBench) { b.exec("UPDATE copies SET state = 'corrupt' WHERE disk_id = 't2'") }},
		{name: "the other copy's clock runs", set: func(b *falloverBench) {
			b.exec("UPDATE copies SET gone_ns = 5, gone_kind = 'gone' WHERE disk_id = 't2'")
		}},
		{name: "the other copy is set aside", set: func(b *falloverBench) {
			b.exec("UPDATE copies SET created_by = 'user', first_seen_ns = 5 WHERE disk_id = 't2'")
			b.exec("UPDATE copies SET verified_ns = 1 WHERE disk_id = 't1'")
		}},
		{name: "the other copy's disk is missing", set: func(b *falloverBench) { b.exec("UPDATE disks SET state = 'missing' WHERE id = 't2'") }},
		{name: "the other copy was written since its row", set: func(b *falloverBench) { rewrite(b, "t2") }},
		{name: "the other copy's row holds no change time", set: func(b *falloverBench) { b.exec("UPDATE copies SET ctime_ns = NULL WHERE disk_id = 't2'") }},
		{name: "the copy read was written since its row, before the open", before: true, set: func(b *falloverBench) {
			if err := os.Chmod(filepath.Join(b.top, "t1", "Films", "a.mkv"), 0o600); err != nil {
				b.t.Fatal(err)
			}
		}},
		{name: "the copy read was changed since the open", set: func(b *falloverBench) {
			if err := os.Chmod(filepath.Join(b.top, "t1", "Films", "a.mkv"), 0o600); err != nil {
				b.t.Fatal(err)
			}
		}},
		{name: "the copy read is stale by the catalog", set: func(b *falloverBench) { b.exec("UPDATE copies SET state = 'stale' WHERE disk_id = 't1'") }},
		{name: "the catalog holds no copy on the disk read", set: func(b *falloverBench) { b.exec("DELETE FROM copies WHERE disk_id = 't1'") }},
		{name: "the catalog holds no file at the path", set: func(b *falloverBench) { b.exec("DELETE FROM copies"); b.exec("DELETE FROM files") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newFalloverBench(t)
			time.Sleep(20 * time.Millisecond)
			if tc.before {
				tc.set(b)
			}
			f := b.open()
			if !tc.before {
				tc.set(b)
			}
			b.fails["t1"].Store(true)
			if got, err := whole(f); !errors.Is(err, syscall.EIO) || f.Disk() != "t1" {
				t.Errorf("read %q, %v from %s; want EIO, and no other copy read", got, err, f.Disk())
			}
		})
	}
}

// A copy the catalog found corrupt since it was opened is the same version, damaged: a read of it that fails falls
// over to the copy in sync, as the view presents that one from then on.
func TestAReadOfACopyFoundCorruptFallsOver(t *testing.T) {
	b := newFalloverBench(t)
	f := b.open()
	b.exec("UPDATE copies SET state = 'corrupt' WHERE disk_id = 't1'")
	b.fails["t1"].Store(true)
	if got, err := whole(f); err != nil || got != "from t2" {
		t.Errorf("read %q, %v; want the copy in sync on t2", got, err)
	}
}

// An open falls over too: the copy presented fails as it is opened, for another reason than its absence, and the
// copy in sync on the other disk is opened in its place; none of a file in conflict, nor a copy set aside.
func TestAnOpenThatFailsFallsOverToACopyInSync(t *testing.T) {
	bench := func(t *testing.T) (*falloverBench, *Node) {
		b := newFalloverBench(t)
		n, err := b.tree.Lookup(t.Context(), "Films/a.mkv")
		if err != nil || n == nil || n.Disk != "t1" {
			t.Fatalf("presents %+v, %v", n, err)
		}
		dir, err := fsx.OpenDir(filepath.Join(b.top, "t1"))
		if err != nil {
			t.Fatal(err)
		}
		b.roots.Set("t1", fsx.Fault(dir, func(call, _ string) error {
			if call == "openfile" || call == "opendir" {
				return syscall.EIO
			}
			return nil
		}))
		return b, n
	}
	b, n := bench(t)
	f, err := b.tree.Open(t.Context(), "Films/a.mkv", n)
	if err != nil {
		t.Fatalf("t1 fails as its copy is opened: %v, want the copy in sync on t2", err)
	}
	got, err := whole(f)
	_ = f.Close()
	if err != nil || got != "from t2" || f.Disk() != "t2" {
		t.Errorf("read %q, %v from %s", got, err, f.Disk())
	}
	for _, q := range []string{
		"UPDATE files SET state = 'conflict', original_disk = 't1'",
		"UPDATE copies SET state = 'stale' WHERE disk_id = 't2'",
		"UPDATE disks SET state = 'missing' WHERE id = 't2'",
	} {
		b, n := bench(t)
		b.exec(q)
		if f, err := b.tree.Open(t.Context(), "Films/a.mkv", n); !errors.Is(err, syscall.EIO) {
			if err == nil {
				_ = f.Close()
			}
			t.Errorf("%s: the open gives %v, want EIO", q, err)
		}
	}
}

// An open through the node the kernel still holds of a copy whose disk the view then found lost, for a second
// (EntryTimeout): the path presents another disk's copy of the same file now, in sync, which is opened, rather than
// an error while a copy is sound (specs.md §21.2; the maintainer's remedy of 2026-12-11, "the copy the path presents
// now is opened"). Before, the open answered EIO, where with the disk in standby it fell over. Not when the path
// presents another file than the node's, nor a copy out of sync.
func TestAnOpenThroughTheNodeOfALostDiskOpensTheCopyThePathPresentsNow(t *testing.T) {
	bench := func(t *testing.T, state string) (*falloverBench, *Node) {
		b := newFalloverBench(t)
		n, err := b.tree.Lookup(t.Context(), "Films/a.mkv")
		if err != nil || n == nil || n.Disk != "t1" {
			t.Fatalf("presents %+v, %v", n, err)
		}
		dir, err := fsx.OpenDir(filepath.Join(b.top, "t1"))
		if err != nil {
			t.Fatal(err)
		}
		b.roots.Set("t1", fsx.Fault(dir, func(call, _ string) error {
			if call == "openfile" || call == "opendir" {
				return syscall.EIO
			}
			return nil
		}))
		b.exec("UPDATE disks SET state = ? WHERE id = 't1'", state)
		if now, err := b.tree.Lookup(t.Context(), "Films/a.mkv"); err != nil || now == nil || now.Disk != "t2" {
			t.Fatalf("t1 %s: the path presents %+v, %v, want t2's copy", state, now, err)
		}
		return b, n
	}
	for _, state := range []string{"missing", "failed"} {
		b, n := bench(t, state)
		f, err := b.tree.Open(t.Context(), "Films/a.mkv", n)
		if err != nil {
			t.Errorf("t1 %s: the open through t1's node gives %v, want t2's copy", state, err)
			continue
		}
		got, err := whole(f)
		_ = f.Close()
		if err != nil || got != "from t2" || f.Disk() != "t2" {
			t.Errorf("t1 %s: read %q, %v from %s", state, got, err, f.Disk())
		}
	}
	for _, q := range []string{
		"UPDATE copies SET file_key = 'another' WHERE disk_id = 't1'",
		"UPDATE copies SET size = size + 1 WHERE disk_id = 't2'",
	} {
		b, n := bench(t, "missing")
		b.exec(q)
		if f, err := b.tree.Open(t.Context(), "Films/a.mkv", n); !errors.Is(err, syscall.EIO) {
			if err == nil {
				_ = f.Close()
			}
			t.Errorf("%s: the open gives %v, want EIO", q, err)
		}
	}
}

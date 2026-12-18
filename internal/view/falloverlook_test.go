package view

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/fsx"
)

// The look a read takes once it gave bytes is kept while the file still reads that copy, the latest by change time,
// the one that came last at the same change time, and none that says nothing: a read of a copy the file no longer
// reads, which ends after a fall-over, changes nothing (ReadFile.looked; specs.md §21.2, flaw 86's remedies).
func TestALookIsKeptOnlyForTheCopyReadAndNeverAnOlderOne(t *testing.T) {
	for _, tc := range []struct {
		name string
		was  *CopyLook
		turn int
		look *CopyLook
		want *CopyLook
	}{
		{"a look of a copy no longer read", &CopyLook{Size: 2, CtimeNS: 10}, 0, &CopyLook{Size: 2, CtimeNS: 20}, &CopyLook{Size: 2, CtimeNS: 10}},
		{"an older look", &CopyLook{Size: 2, CtimeNS: 10}, 1, &CopyLook{Size: 2, CtimeNS: 5}, &CopyLook{Size: 2, CtimeNS: 10}},
		{"a look at the same change time, which came last", &CopyLook{Size: 2, CtimeNS: 10}, 1, &CopyLook{Size: 3, CtimeNS: 10}, &CopyLook{Size: 3, CtimeNS: 10}},
		{"a later look", &CopyLook{Size: 2, CtimeNS: 10}, 1, &CopyLook{Size: 3, CtimeNS: 11}, &CopyLook{Size: 3, CtimeNS: 11}},
		{"a look that says nothing", &CopyLook{Size: 2, CtimeNS: 10}, 1, nil, &CopyLook{Size: 2, CtimeNS: 10}},
		{"a first look", nil, 1, &CopyLook{Size: 2, CtimeNS: 1}, &CopyLook{Size: 2, CtimeNS: 1}},
	} {
		f := &ReadFile{turn: 1, was: tc.was}
		f.looked(tc.turn, tc.look)
		if f.was == nil || *f.was != *tc.want {
			t.Errorf("%s: keeps %+v, want %+v", tc.name, f.was, tc.want)
		}
	}
}

// A read that gives no bytes, at the end of the file, takes no look: what a fall-over asks of the copy read is still
// what its descriptor said after the last bytes it gave, though its change time moved since (ReadFile.ReadAt).
func TestAReadThatGivesNoBytesTakesNoLook(t *testing.T) {
	b := newFalloverBench(t)
	f := b.open()
	f.mu.Lock()
	before := *f.was
	f.mu.Unlock()
	if err := os.Chmod(filepath.Join(b.top, "t1", "Films", "a.mkv"), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := f.ReadAt(make([]byte, 4), 100); n != 0 || err == nil {
		t.Fatalf("a read past the end: %d, %v", n, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if *f.was != before {
		t.Errorf("a read of no bytes took the look %+v, where the last bytes' was %+v", *f.was, before)
	}
}

// What reads on in turn goes on from where the last read ended (ReadFile.Read).
func TestAFileReadInTurnGoesOnFromWhereItWas(t *testing.T) {
	b := newFalloverBench(t)
	f := b.open()
	got := ""
	buf := make([]byte, 3)
	for range 3 {
		n, _ := f.Read(buf)
		got += string(buf[:n])
	}
	if got != "from t1" {
		t.Errorf("read in turn: %q", got)
	}
}

// A copy whose descriptor said nothing at the open, as on a disk in trouble, and gave no bytes since, falls over from
// what its descriptor says when its read fails, where it says something then (ReadFile.fallOver).
func TestAReadWhoseOpenSaidNothingFallsOverFromWhatTheCopySaysNow(t *testing.T) {
	b := newFalloverBench(t)
	dir, err := fsx.OpenDir(filepath.Join(b.top, "t1"))
	if err != nil {
		t.Fatal(err)
	}
	var info, read atomic.Bool
	b.roots.Set("t1", fsx.Fault(dir, func(call, _ string) error {
		if call == "fileinfo" && info.Load() || call == "read" && read.Load() {
			return syscall.EIO
		}
		return nil
	}))
	n, err := b.tree.Lookup(t.Context(), "Films/a.mkv")
	if err != nil || n == nil || n.Disk != "t1" {
		t.Fatalf("presents %+v, %v", n, err)
	}
	info.Store(true)
	f, err := b.tree.Open(t.Context(), "Films/a.mkv", n)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	info.Store(false)
	read.Store(true)
	if got, err := whole(f); err != nil || got != "from t2" || f.Disk() != "t2" {
		t.Errorf("read %q, %v from %s; want the copy in sync on t2", got, err, f.Disk())
	}
}

// Below a folder the view renamed, a read that fails falls over to the copy in sync of another disk: at its old name
// on a disk that missed the rename, the catalog holding the file at the old name; and, the catalog holding it at the
// new name already, as a pass may record the rename before taking it in, from the rows there (Tree.fallover, which
// reads the path's names in turn; specs.md §21.2).
func TestAReadBelowAFolderRenamedFallsOverToACopyInSync(t *testing.T) {
	for _, tc := range []struct {
		name     string
		renamed  []string
		recorded bool
	}{
		{name: "t2 missed the rename", renamed: []string{"t1"}},
		{name: "the catalog recorded the rename", renamed: []string{"t1", "t2"}, recorded: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newFalloverBench(t)
			for _, id := range tc.renamed {
				if err := os.Rename(filepath.Join(b.top, id, "Films"), filepath.Join(b.top, id, "Movies")); err != nil {
					t.Fatal(err)
				}
			}
			if tc.recorded {
				b.exec(`UPDATE files SET lpath = CAST('Movies/a.mkv' AS BLOB)`)
			}
			b.exec(`INSERT INTO view_ops(id, kind, disk_id, lpath, lpath2, folder, state, at_ns) VALUES (1, 'rename', 't1', CAST('Films' AS BLOB), CAST('Movies' AS BLOB), 1, 'done', 1)`)
			b.exec(`INSERT INTO view_holders(view_op_id, disk_id) VALUES (1, 't1'), (1, 't2')`)
			n, err := b.tree.Lookup(t.Context(), "Movies/a.mkv")
			if err != nil || n == nil || n.Disk != "t1" {
				t.Fatalf("presents %+v, %v", n, err)
			}
			f, err := b.tree.Open(t.Context(), "Movies/a.mkv", n)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = f.Close() })
			if got, err := whole(f); err != nil || got != "from t1" {
				t.Fatalf("the first read: %q, %v", got, err)
			}
			b.fails["t1"].Store(true)
			if got, err := whole(f); err != nil || got != "from t2" || f.Disk() != "t2" {
				t.Errorf("t1 fails its reads: %q, %v from %s; want t2's copy", got, err, f.Disk())
			}
		})
	}
}

// An open of a node the kernel still holds, whose copy cannot be opened, falls over only while the path presents that
// node's file: a path that presents a folder now, or an ignored file, of the node's disk, gives the error, though a
// copy of the file in sync stands on another disk (openFallover; specs.md §21.2).
func TestAnOpenFallsOverOnlyWhileThePathPresentsTheNodesFile(t *testing.T) {
	for _, kind := range []string{"dir", "ignored"} {
		t.Run(kind, func(t *testing.T) {
			b := newFalloverBench(t)
			dir, err := fsx.OpenDir(filepath.Join(b.top, "t1"))
			if err != nil {
				t.Fatal(err)
			}
			n, err := b.tree.Lookup(t.Context(), "Films/a.mkv")
			if err != nil || n == nil || n.Disk != "t1" {
				t.Fatalf("presents %+v, %v", n, err)
			}
			b.roots.Set("t1", fsx.Fault(dir, func(call, _ string) error {
				if call == "openfile" {
					return syscall.EIO
				}
				return nil
			}))
			// t1's copy left the path, its clock running, and t1 holds another thing there now.
			b.exec(`UPDATE copies SET gone_kind = 'moved', gone_ns = 1 WHERE disk_id = 't1'`)
			b.exec(`INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by) VALUES (CAST('Films/a.mkv' AS BLOB), 't1', ?, 420, 5, 'user')`, kind)
			if now, err := b.tree.Lookup(t.Context(), "Films/a.mkv"); err != nil || now == nil || now.Disk != "t1" || now.Kind == NodeFile && !now.Ignored {
				t.Fatalf("the path presents %+v, %v; want t1's %s", now, err, kind)
			}
			if f, err := b.tree.Open(t.Context(), "Films/a.mkv", n); err == nil {
				got, _ := whole(f)
				_ = f.Close()
				t.Errorf("opened %q from %s; want the error of t1", got, f.Disk())
			}
		})
	}
}

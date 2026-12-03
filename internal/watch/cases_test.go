package watch

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/solver"
)

// A read of an inotify instance that gives nothing, or EAGAIN, is the end of what waits: with no folder's rename waiting
// for its other end, the drain gives what it read at once, and what comes later is read by the next one (specs.md
// §15.1).
func TestAnInotifyReadOfNothingEndsTheDrain(t *testing.T) {
	for name, first := range map[string]readStep{"a read of nothing": {data: nil}, "EAGAIN": {err: unix.EAGAIN}} {
		root := t.TempDir()
		s, sc := scriptedInotify(t, root)
		rootWD := s.tree.root.key
		buf := make([]byte, 4096)
		sc.steps = []readStep{first, {data: inotifyEvent(rootWD, unix.IN_CREATE, 0, "h")}}
		if out, _, err := s.drain(buf); err != nil || len(out) != 0 || len(sc.steps) != 1 {
			t.Errorf("%s: %+v, %v, %d reads left", name, out, err, len(sc.steps))
			continue
		}
		if out, _, err := s.drain(buf); err != nil || !slices.Equal(out, []change{{path: "h", kind: KindCreated}}) {
			t.Errorf("%s, the next drain: %+v, %v", name, out, err)
		}
	}
}

// A folder whose attributes change, as a chmod of it gives, says so, and nothing more: it is not watched again, and
// nothing it holds is listed as created (specs.md §15.1).
func TestAFolderWhoseAttributesChangeIsNotListedAgain(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "Show"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Show", "f.mkv"), []byte("f"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, sc := scriptedInotify(t, root)
	var opened []string
	s.opened = func(path string) { opened = append(opened, path) }
	sc.steps = []readStep{{data: inotifyEvent(s.tree.root.key, unix.IN_ATTRIB|unix.IN_ISDIR, 0, "Show")}}
	out, _, err := s.drain(make([]byte, 4096))
	if err != nil {
		t.Fatal(err)
	}
	if want := []change{{path: "Show", folder: true, kind: KindAttrib}}; !slices.Equal(out, want) {
		t.Errorf("got %+v\nwant %+v", out, want)
	}
	if len(opened) != 0 {
		t.Errorf("watched again: %q", opened)
	}
}

// A copy whose name a first look found uncertain, as its names got rows of their own, is uncertain still when a later
// look finds it gone: such a look says no more than the first did, so its file is never taken for deleted, and its
// clock goes on (specs.md §15.12).
func TestACopyUncertainBeforeStaysUncertainOnceGone(t *testing.T) {
	k := catalog.KnownCopy{Path: "a", FilePath: "a", FileID: 3, GoneNS: sql.NullInt64{Int64: 1, Valid: true},
		GoneKind: sql.NullString{String: string(solver.VerdictUncertain), Valid: true}}
	c := &compared{r: &Report{}}
	c.finish(&openRow{k: compactRow(&k), verdict: solver.VerdictGone}, nil)
	if len(c.r.Seen) != 1 || c.r.Seen[0].Verdict != solver.VerdictUncertain {
		t.Errorf("seen %+v", c.r.Seen)
	}
	if len(c.clocks) != 0 {
		t.Errorf("its clock set again: %+v", c.clocks)
	}
}

// A look limited to names that finds empty folders at neither name, no event saying they were deleted, keeps each of
// them and asks for the disk to be walked whole, as it does for one that holds a copy (specs.md §15.13).
func TestNamedEmptyFoldersFoundNowhereAskForAWholeWalk(t *testing.T) {
	b := newBench(t, "t1")
	b.write("t1", "x", "x")
	for _, name := range []string{"e", "f"} {
		if err := os.Mkdir(filepath.Join(b.media("t1"), name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	b.scan(Options{})
	const rows = "SELECT count(*) FROM entries WHERE lpath IN (CAST('e' AS BLOB), CAST('f' AS BLOB))"
	if got := b.count(rows); got != 2 {
		t.Fatalf("%d rows of the folders", got)
	}
	for _, name := range []string{"e", "f"} {
		if err := os.Remove(filepath.Join(b.media("t1"), name)); err != nil {
			t.Fatal(err)
		}
	}
	verdicts, err := disks.CheckAll(t.Context(), b, b.config.Disks)
	if err != nil {
		t.Fatal(err)
	}
	look := &Look{Write: true, Names: []Named{{Path: "e", Folder: true}, {Path: "f", Folder: true}}}
	r, err := LookAtDisk(t.Context(), b.db, b.config, b, &b.config.Disks[0], verdicts[0], b.now, look)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Whole || len(r.UnfoundFolders) != 0 {
		t.Errorf("whole %v, unfound %q", r.Whole, r.UnfoundFolders)
	}
	if got := b.count(rows); got != 2 {
		t.Errorf("%d rows of the folders kept, want 2", got)
	}
}

// A process of Atoll's accounts that runs another program is a user's, whatever its arguments: the first of them mount,
// as rclone mount or udisksctl mount give it, is no atoll mount, which only Atoll's own executable runs (specs.md §15.1,
// §21.2).
func TestAnotherProgramsMountIsAUsers(t *testing.T) {
	dir := t.TempDir()
	// A script named mount, which sh runs as its first argument: sh's command line is then sh, mount.
	if err := os.WriteFile(filepath.Join(dir, "mount"), []byte("sleep 60\ntrue\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(t.Context(), "/bin/sh", "mount")
	child.Dir = dir
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	}()
	pid := child.Process.Pid
	if !servesAtollView(pid) {
		t.Skip("the command line of sh does not read as a mount command here")
	}
	w := NewWatcher(WatcherOptions{Now: func() int64 { return 1 }})
	defer w.Close()
	if w.exe == "" {
		t.Skip("the test's own executable cannot be read")
	}
	if o := w.origin(pid); o != OriginUser {
		t.Errorf("sh mount: %q", o)
	}
}

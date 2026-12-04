package watch

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/solver"
)

// A folder removed from the tree is taken from its parent's names too: a folder that arrives later at that name is a
// folder of its own.
func TestAFolderRemovedLeavesItsParent(t *testing.T) {
	tree := newFolderTree(0)
	a := tree.add(tree.root, "a", 1)
	tree.add(a, "b", 2)
	if keys := tree.remove(a); len(keys) != 2 {
		t.Errorf("keys %v", keys)
	}
	if _, ok := tree.root.children["a"]; ok || tree.nodes[1] != nil || tree.nodes[2] != nil {
		t.Errorf("a removed: the root's children %v, nodes %v", tree.root.children, tree.nodes)
	}
}

// What the mount checks say of each disk goes to the disk at its place in the configuration; a verdict past the last
// disk is no disk's.
func TestLeavesOfAVerdictPastTheDisks(t *testing.T) {
	b := newBench(t, "t1")
	leaves := LeavesOf(b.config, []disks.Verdict{{}, {LeavesWildcards: true}})
	if leaves("t1") {
		t.Error("t1 leaves its wildcard names")
	}
}

// The policy of a rule places the files it takes: its tags choose the disk of their replica (specs.md §12.4).
func TestARulesPlacementPlacesItsFiles(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	b.reconfigure("", "", map[string]string{"t3": "tags = [\"fast\"]\n"},
		"[[rule]]\nlabel = \"fast\"\npath = \"show/**\"\nreplicas = 1\ntags = [\"fast\"]\ntags_mode = \"strict\"\n")
	b.write("t1", "show/a.mkv", "a")
	b.scan(Options{})
	var targets []string
	queue := func(jobs []PlannedJob) error {
		for i := range jobs {
			targets = append(targets, jobs[i].Dst)
		}
		return nil
	}
	if err := SettleFor(t.Context(), b.db, b.config, b.now, &Replicate{Queue: queue, DryRun: true}, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(targets, []string{"t3"}) {
		t.Errorf("targets %q, want the disk of the rule's tag", targets)
	}
}

// Each folder a walk finds at neither its name nor another waits while the catalog holds a copy below it, whatever
// folders before it the walk found otherwise: one replaced at its name, one emptied (specs.md §15.12).
func TestEachFolderFoundAtNeitherNameWaits(t *testing.T) {
	b := newBench(t, "t1")
	for _, f := range []string{"a/x", "b/y", "c/z"} {
		b.write("t1", f, f)
	}
	b.scan(Options{})
	if b.count("SELECT count(*) FROM entries WHERE btime_ns IS NOT NULL") == 0 {
		t.Skip("no creation time of folders here")
	}
	media := b.media("t1")
	for _, d := range []string{"a", "b", "c"} {
		if err := os.RemoveAll(filepath.Join(media, d)); err != nil {
			t.Fatal(err)
		}
	}
	// a is made again, another folder at its name.
	if err := os.Mkdir(filepath.Join(media, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := b.scan(Options{}).Disks[0]
	if !slices.Equal(r.UnfoundFolders, []string{"b", "c"}) {
		t.Errorf("unfound %q, want b and c", r.UnfoundFolders)
	}
}

// A look limited to names that finds a folder at neither name, no event saying it was deleted, keeps it and asks for
// the disk to be walked whole, as it went where no name led: it does not wait for it as a whole walk does (specs.md
// §15.13).
func TestANamedFolderFoundNowhereAsksForAWholeWalk(t *testing.T) {
	b := newBench(t, "t1")
	b.write("t1", "d/x", "x")
	b.scan(Options{})
	if b.count("SELECT count(*) FROM entries WHERE btime_ns IS NOT NULL") == 0 {
		t.Skip("no creation time of folders here")
	}
	if err := os.RemoveAll(filepath.Join(b.media("t1"), "d")); err != nil {
		t.Fatal(err)
	}
	verdicts, err := disks.CheckAll(t.Context(), b, b.config.Disks)
	if err != nil {
		t.Fatal(err)
	}
	r, err := LookAtDisk(t.Context(), b.db, b.config, b, &b.config.Disks[0], verdicts[0], b.now, &Look{Names: []Named{{Path: "d", Folder: true}}})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Whole || len(r.UnfoundFolders) != 0 {
		t.Errorf("whole %v, unfound %q", r.Whole, r.UnfoundFolders)
	}
}

// The watcher knows the program it runs, to tell Atoll's own processes by: the test's binary here.
func TestTheWatcherKnowsItsOwnProgram(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	w := NewWatcher(WatcherOptions{Now: func() int64 { return 1 }})
	defer w.Close()
	if w.exe != strings.TrimSuffix(exe, exeReplaced) || w.exe == "" {
		t.Errorf("exe %q, want %q", w.exe, exe)
	}
}

// The pipe that wakes a watch's reader never blocks the one that stops it, and no program Atoll runs inherits it.
func TestTheWakePipeNeitherBlocksNorLeaks(t *testing.T) {
	p := newPipe(t)
	defer func() { _ = unix.Close(p[1]) }()
	w := NewWatcher(WatcherOptions{Now: func() int64 { return 1 }})
	defer w.Close()
	if err := w.arm("t1", &filesystemSource{group: p[0], root: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	wake := w.disks["t1"].wake
	w.mu.Unlock()
	for _, fd := range wake {
		status, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
		if err != nil || status&unix.O_NONBLOCK == 0 {
			t.Errorf("fd %d: status %#x, %v", fd, status, err)
		}
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		if err != nil || flags&unix.FD_CLOEXEC == 0 {
			t.Errorf("fd %d: flags %#x, %v", fd, flags, err)
		}
	}
}

// A folder left for later that went before its turn is skipped, and those left after it are marked all the same.
func TestAMarkerGoesOnPastAFolderThatWent(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"a/x", "b/y", "c/z"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := fsx.OpenDir(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	info, err := dir.Info()
	if err != nil {
		t.Fatal(err)
	}
	next := 0
	m := &treeMarker[int]{root: root, mountID: info.MountID, limits: Limits{MaxPath: NoBound, MaxOpen: 2}, tree: newFolderTree(0),
		mark: func(fsx.Dir) (int, error) {
			next++
			if next == 1 {
				// The first marked, the last left for later; the one left before it goes.
				if err := os.RemoveAll(filepath.Join(root, "b")); err != nil {
					return 0, err
				}
			}
			return next, nil
		}}
	if err := m.all(t.Context(), newOrderly(dir, func(string, string, int) error { return nil }), m.tree.root, "", nil); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range m.tree.nodes {
		if p, ok := n.path(); ok && p != "" {
			got = append(got, p)
		}
	}
	slices.Sort(got)
	if want := []string{"a", "a/x", "c", "c/z"}; !slices.Equal(got, want) {
		t.Errorf("marked %q, want %q", got, want)
	}
}

// A marker holds two folders open for each level it is below, and no more levels than walk.max_open allows: what is
// deeper it marks once those above are let go (specs.md §15.8).
func TestAMarkerHoldsNoMoreThanMaxOpen(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "a/b/c/d/e/f/g/h"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err := fsx.OpenDir(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	info, err := dir.Info()
	if err != nil {
		t.Fatal(err)
	}
	count := &openCount{}
	next := 0
	m := &treeMarker[int]{root: root, mountID: info.MountID, limits: Limits{MaxPath: NoBound, MaxOpen: 4}, tree: newFolderTree(0),
		mark: func(fsx.Dir) (int, error) { next++; return next, nil }}
	if err := m.all(t.Context(), &counted{Dir: dir, c: count}, m.tree.root, "", nil); err != nil {
		t.Fatal(err)
	}
	if next != 8 || count.open != 0 || count.most+1 > 4 {
		t.Errorf("%d marked, %d left open, %d open at most besides the root", next, count.open, count.most)
	}
}

// A marker lists and marks the folders after a file, or after a folder of another kind it passes by.
func TestAMarkerGoesOnPastAFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "b", "c"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err := fsx.OpenDir(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	info, err := dir.Info()
	if err != nil {
		t.Fatal(err)
	}
	next := 0
	m := &treeMarker[int]{root: root, mountID: info.MountID, limits: Unbounded, tree: newFolderTree(0),
		mark: func(fsx.Dir) (int, error) { next++; return next, nil }}
	var found []change
	if err := m.all(t.Context(), newOrderly(dir, func(string, string, int) error { return nil }), m.tree.root, "", &found); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, c := range found {
		paths = append(paths, c.path)
	}
	if !slices.Equal(paths, []string{"a", "b", "b/c"}) || next != 2 {
		t.Errorf("found %q, %d marked", paths, next)
	}
}

// A marker lists a folder of another mount as found, and neither marks it nor goes below it: that mount is another
// filesystem, which no mark of this one covers (specs.md §15.1, §15.10).
func TestAMarkerLeavesAFolderOfAnotherMount(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"a/x", "m/y"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := fsx.OpenDir(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	info, err := dir.Info()
	if err != nil {
		t.Fatal(err)
	}
	next := 0
	m := &treeMarker[int]{root: root, mountID: info.MountID, limits: Unbounded, tree: newFolderTree(0),
		mark: func(fsx.Dir) (int, error) { next++; return next, nil }}
	var found []change
	if err := m.all(t.Context(), &otherMount{Dir: dir, t: t, name: "m"}, m.tree.root, "", &found); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, c := range found {
		paths = append(paths, c.path)
	}
	slices.Sort(paths)
	var marked []string
	for _, n := range m.tree.nodes {
		if p, ok := n.path(); ok && p != "" {
			marked = append(marked, p)
		}
	}
	slices.Sort(marked)
	if !slices.Equal(paths, []string{"a", "a/x", "m"}) || !slices.Equal(marked, []string{"a", "a/x"}) || next != 2 {
		t.Errorf("found %q, marked %q, %d marks", paths, marked, next)
	}
}

// A name a walk can no longer reach, or a link it can no longer read, is reported, and the walk goes on to the names
// after it (specs.md §15.10).
func TestAWalkGoesOnPastANameItCannotReach(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"b", "d"} {
		if err := os.WriteFile(filepath.Join(root, f), []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("b", filepath.Join(root, "a")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("d", filepath.Join(root, "c")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ call, name string }{{"stat", "a"}, {"readlink", "a"}} {
		w, err := walkWith(t, root, Unbounded, func(call, name string, _ int) error {
			if call == tc.call && name == tc.name {
				return syscall.ENOENT
			}
			return nil
		})
		if err != nil {
			t.Fatalf("%s: %v", tc.call, err)
		}
		var files, links []string
		for _, f := range w.Files {
			files = append(files, f.Path)
		}
		for _, e := range w.Entries {
			if e.Kind == solver.EntrySymlink {
				links = append(links, e.Path)
			}
		}
		if !slices.Equal(w.Unreadable, []string{"a"}) || !slices.Equal(files, []string{"b", "d"}) || !slices.Equal(links, []string{"c"}) {
			t.Errorf("%s fails: unreadable %q, files %q, links %q", tc.call, w.Unreadable, files, links)
		}
	}
}

// A walk that lets go of folders to stay within walk.max_open lets go of the shallowest, and of no more than it must:
// it opens again only those, to read the z after each deeper folder (specs.md §15.8).
func TestAWalkOpensAgainOnlyWhatItLetGoOf(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"a/b/c/d/e/f/g", "a/z", "a/b/z", "a/b/c/z", "a/b/c/d/z", "a/b/c/d/e/z"} {
		full := filepath.Join(root, f)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		maxOpen int
		opens   map[string]int
	}{
		{3, map[string]int{"a": 3, "b": 3, "c": 2, "d": 2, "e": 1, "f": 1}},
		{4, map[string]int{"a": 2, "b": 2, "c": 2, "d": 1, "e": 1, "f": 1}},
		{5, map[string]int{"a": 2, "b": 2, "c": 1, "d": 1, "e": 1, "f": 1}},
	} {
		dir, err := fsx.OpenDir(root)
		if err != nil {
			t.Fatal(err)
		}
		o := newOrderly(dir, func(string, string, int) error { return nil })
		w, err := Walk(t.Context(), o, Limits{MaxPath: NoBound, MaxOpen: tc.maxOpen})
		_ = dir.Close()
		if err != nil || len(w.Files) != 6 {
			t.Fatalf("max_open %d: %v", tc.maxOpen, err)
		}
		if !mapsEqual(o.opens, tc.opens) {
			t.Errorf("max_open %d: opens %v, want %v", tc.maxOpen, o.opens, tc.opens)
		}
	}
}

// A new file's group is the files of its folder up to groupLimit of them: as many colocate its replica with them, on
// the disk they are on, where alone it would go to the first disk with the most room (specs.md §12.4).
func TestAGroupAtItsLimitColocates(t *testing.T) {
	b := newBenchWith(t, "[placement]\ncolocate = \"folder\"\n", "t1", "t2", "t3")
	for i := range groupLimit {
		b.write("t3", fmt.Sprintf("show/e%04d.mkv", i), "x")
	}
	b.scan(Options{})
	got, err := ParallelTargets(t.Context(), b.db, b.config, b.now, "show/new.mkv", "t1",
		func(string) (int64, bool) { return 0, false }, func(string) bool { return true })
	if err != nil || !slices.Equal(got, []string{"t3"}) {
		t.Errorf("targets %q, %v, want the disk of its folder's %d files", got, err, groupLimit)
	}
}

func mapsEqual(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

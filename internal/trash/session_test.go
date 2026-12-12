package trash

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/watch"
)

// fileA reads the file a, with its copies.
func (b *bench) fileA() *catalog.FileRow {
	b.t.Helper()
	f, err := catalog.FileAt(b.t.Context(), b.db, "a")
	if err != nil || f == nil {
		b.t.Fatalf("%v", err)
	}
	return f
}

// What a session says of a disk it does not know, and of one it knows before and after it opened it.
func TestWhatASessionSaysOfADisk(t *testing.T) {
	b := newBench(t)
	s := b.opened()
	if s.TimePrecision("t9") != 0 || s.MountOwner("t9") || s.Readable("t9") || s.Writable("t9") || s.Opened("t9") {
		t.Error("a disk the session does not know is said to be something")
	}
	if h, err := s.Handle(t.Context(), "t9"); h != nil || err != nil {
		t.Errorf("a handle on a disk the session does not know: %v, %v", h, err)
	}
	if ok, err := s.Confirms(t.Context(), "t9", errors.New("a read failed")); ok || err != nil {
		t.Errorf("a disk the session does not know confirms: %v, %v", ok, err)
	}
	if s.MountOwner("t3") || s.Opened("t3") || !s.Readable("t3") || !s.Writable("t3") {
		t.Error("t3, before it is opened")
	}
	if ok, err := s.Confirms(t.Context(), "t3", errors.New("a read failed")); ok || err != nil {
		t.Errorf("a disk not opened confirms: %v, %v", ok, err)
	}
	if h, err := s.Handle(t.Context(), "t3"); h == nil || err != nil || !s.Opened("t3") {
		t.Fatalf("t3: %v, %v", h, err)
	}
	if ok, err := s.Confirms(t.Context(), "t3", errors.New("a read failed")); !ok || err != nil || s.Lost() {
		t.Errorf("a disk that is there: %v, %v", ok, err)
	}
	b.exec("UPDATE disks SET time_precision_ns = 100 WHERE id = 't2'")
	if got := b.opened().TimePrecision("t2"); got != 100 {
		t.Errorf("the precision t2's row says: %d", got)
	}
	// What a caller says moved, and a disk it lost.
	if s.Changed() {
		t.Error("changed before anything moved")
	}
	s.MarkChanged()
	if !s.Changed() {
		t.Error("not changed once told")
	}
	if err := s.Settle(t.Context()); err != nil {
		t.Error(err)
	}
	if err := s.Lose(t.Context(), "t3", errors.New("gone")); err != nil || s.Writable("t3") || s.Opened("t3") || !s.Lost() || b.diskState("t3") != "missing" {
		t.Errorf("lost: %v, t3 is %s", err, b.diskState("t3"))
	}
}

// A disk whose tmp/ holds names of operations an old catalog journaled, as a disk missing when a new catalog was made
// keeps them, the copy a swap through tmp/ left there among them: opened to write, the operations start past the
// highest of them, a chunk's included, before any is journaled there, so that none meets one; a name of no part, or past
// the ids a name may give, catalog.MaxNamedID, moves nothing, and nothing there goes (the maintainer, 2026-12-01;
// specs.md §9). One at catalog.MaxID moved the counter there, and the next operation got an id past those a catalog
// gives, whose entry of the trash a rebuild then left out (scrutineer's finding 13, 2026-12-09).
func TestOperationsStartPastTheNamesOfADisksTmp(t *testing.T) {
	const seq = "SELECT coalesce((SELECT seq FROM sqlite_sequence WHERE name = 'ops'), 0)"
	for _, tc := range []struct {
		names []string
		want  int
	}{
		{[]string{"5.part", "9.3.part", "12.swap", "x.part", "9007199254740992.part"}, 9},
		{[]string{"9007199254740991.part", "9007194959773696.part"}, 0},
		{[]string{"9007194959773695.part", "9007194959773696.part", "9007199254740991.part"}, catalog.MaxNamedID},
		{[]string{"x.part", "12.swap"}, 0},
	} {
		t.Run(strings.Join(tc.names, " "), func(t *testing.T) {
			b := newBench(t)
			if got := b.count(seq); got != 0 {
				t.Fatalf("the operations start past %d already", got)
			}
			tmp := filepath.Join(b.dirs["t2"], "Atoll", "tmp")
			if err := os.MkdirAll(tmp, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, name := range tc.names {
				if err := os.WriteFile(filepath.Join(tmp, name), []byte("the copy a swap left"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			s := b.opened()
			if h, err := s.Handle(t.Context(), "t2"); h == nil || err != nil {
				t.Fatalf("t2: %v, %v", h, err)
			}
			if got := b.count(seq); got != tc.want {
				t.Errorf("the operations start past %d, want %d", got, tc.want)
			}
			for _, name := range tc.names {
				if got, err := os.ReadFile(filepath.Join(tmp, name)); err != nil || string(got) != "the copy a swap left" {
					t.Errorf("%s: %q, %v", name, got, err)
				}
			}
		})
	}
}

// A disk whose tmp/ holds only names that move no counter is opened without the catalog's write lock: nothing is
// written for them, and a command in the middle of a transaction of its own is not waited for (cleanTmp; specs.md §9).
func TestNamesThatMoveNoCounterTakeNoLockOfTheCatalog(t *testing.T) {
	b := newBench(t)
	tmp := filepath.Join(b.dirs["t2"], "Atoll", "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"x.part", "12.swap"} {
		if err := os.WriteFile(filepath.Join(tmp, name), []byte("no part of an operation"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := b.opened()
	// Every transaction of the catalog takes its write lock as it begins.
	tx, err := b.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if h, err := s.Handle(t.Context(), "t2"); h == nil || err != nil {
		t.Errorf("t2, the catalog's write lock held elsewhere: %v, %v", h, err)
	}
}

// A name at catalog.MaxNamedID, the highest id a name moves a counter to, gives the next operation an id past it: that
// operation is Atoll's own, and a rebuild lists its entry of the trash again, as it does every one up to catalog.MaxID,
// the highest id a catalog gives, under an id the catalog gives then (catalog.ListTrashRenumbered). Had a rebuild left out
// every entry past the ids a name gives, the name would have done what one at catalog.MaxID did before, an entry no
// rebuild lists (scrutineer's finding 13, 2026-12-09).
func TestAnOperationPastTheNamedIDsIsListedAgain(t *testing.T) {
	b := newBench(t)
	tmp := filepath.Join(b.dirs["t3"], "Atoll", "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, strconv.FormatInt(catalog.MaxNamedID, 10)+".part"), []byte("planted"), 0o644); err != nil {
		t.Fatal(err)
	}
	if items, _ := b.prune(); len(items) != 1 || items[0].Outcome != OutcomeTrashed {
		t.Fatalf("%+v", items)
	}
	id := int64(catalog.MaxNamedID + 1)
	if got := b.count("SELECT max(id) FROM ops"); int64(got) != id {
		t.Fatalf("the operation is %d, want %d", got, id)
	}
	d := &b.config.Disks[2]
	handle, err := ops.Open(b, d, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	var left []string
	found, err := handle.FoundTrash(func(place, why string) { left = append(left, place+": "+why) }, watch.LimitsOf(b.config, d).Own())
	if err != nil || len(found) != 1 || found[0].OpID != id || found[0].Path != "a" || len(left) != 0 {
		t.Errorf("found %+v, left %q: %v", found, left, err)
	}
}

// A disk mounted by ntfs-3g gives every file the owner and the mode of its mount, which its mount check finds: the
// session says so of that disk, and of no other (specs.md §15.4).
func TestAMountThatGivesItsOwnerIsKnownByItsDisk(t *testing.T) {
	b := newBenchOf(t, "fuseblk")
	s := b.opened()
	for id, want := range map[string]bool{"t1": false, "t2": false, "t3": true} {
		if got := s.MountOwner(id); got != want {
			t.Errorf("%s: %v", id, got)
		}
	}
}

// planOn journals a move to the trash of the copy of each path on a disk, and leaves it planned, as a crash would.
func (b *bench) planOn(disk string, paths ...string) {
	b.t.Helper()
	for _, path := range paths {
		var key string
		if err := b.db.QueryRowContext(b.t.Context(), "SELECT c.file_key FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = ? AND f.lpath = ?",
			disk, []byte(path)).Scan(&key); err != nil {
			b.t.Fatal(err)
		}
		if _, err := catalog.BeginTrash(b.t.Context(), b.db, &catalog.TrashStart{Disk: disk, Path: path, FileKey: key, Reason: "surplus",
			NowNS: b.Now(), ExpiresNS: b.Now() + 1}); err != nil {
			b.t.Fatal(err)
		}
	}
}

// plannedOn counts the operations of a disk left planned.
func (b *bench) plannedOn(disk string) int {
	b.t.Helper()
	return b.count("SELECT count(*) FROM ops WHERE state = 'planned' AND disk_id = '" + disk + "'")
}

// The reprise that opens a session resolves what is left planned on each disk it can write to, whatever another disk
// does: one it cannot reach waits, one lost on the way waits, and the next disk's operations are resolved all the same,
// each disk once, its parts cleaned after it (specs.md §17.2).
func TestTheRepriseOfEachDiskGoesOnWhateverAnotherDoes(t *testing.T) {
	t.Run("a disk that cannot be reached, then one lost", func(t *testing.T) {
		b := newBench(t)
		b.addFiles("b")
		b.planOn("t1", "a", "b")
		b.planOn("t2", "a")
		b.planOn("t3", "a", "b")
		b.unread[b.dirs["t1"]] = true
		b.failOn("t2", "stat", syscall.EIO)
		s := b.opened()
		if b.plannedOn("t1") != 2 || b.plannedOn("t2") != 1 || b.plannedOn("t3") != 0 || !s.Lost() {
			t.Errorf("left planned: t1 %d, t2 %d, t3 %d; lost %v", b.plannedOn("t1"), b.plannedOn("t2"), b.plannedOn("t3"), s.Lost())
		}
	})
	t.Run("two disks that answer", func(t *testing.T) {
		b := newBench(t)
		b.planOn("t2", "a")
		b.planOn("t3", "a")
		for _, id := range []string{"t2", "t3"} {
			if err := os.MkdirAll(filepath.Join(b.dirs[id], "Atoll", "tmp"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		s := b.opened()
		if b.plannedOn("t2") != 0 || b.plannedOn("t3") != 0 || s.Lost() {
			t.Errorf("left planned: t2 %d, t3 %d; lost %v", b.plannedOn("t2"), b.plannedOn("t3"), s.Lost())
		}
	})
}

// A session that only reads confirms each disk it reads through, as one that writes does, and writes to none: an
// operation a crash left stays planned, and tmp/ keeps what it holds (specs.md §17.2).
func TestASessionThatOnlyReads(t *testing.T) {
	b := newBench(t)
	b.plan("a")
	tmp := filepath.Join(b.dirs["t3"], "Atoll", "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "1.part"), []byte("p"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The part of a copy done, which a session that writes removes.
	b.exec("INSERT INTO ops(id, disk_id, kind, path, path2, file_key, started_ns, state) VALUES (9, 't3', 'create', ?, ?, '', 1, 'done')", []byte("a"), []byte("9.part"))
	if err := os.WriteFile(filepath.Join(tmp, "9.part"), []byte("p"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.confirm = map[string]int{}
	s, err := OpenToRead(t.Context(), b.db, b.config, b)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if h, err := s.Handle(t.Context(), "t3"); h == nil || err != nil || b.confirm[b.dirs["t3"]] != 1 {
		t.Errorf("a handle: %v, %v, confirmed %d times", h, err, b.confirm[b.dirs["t3"]])
	}
	if b.text("SELECT state FROM ops") != "planned" || !b.sourceThere() || s.Lost() {
		t.Error("a session that only reads resolved what a crash left")
	}
	for _, part := range []string{"1.part", "9.part"} {
		if _, err := os.Stat(filepath.Join(tmp, part)); err != nil {
			t.Errorf("tmp/: %v", err)
		}
	}
	if h, err := b.opened().Handle(t.Context(), "t3"); h == nil || err != nil {
		t.Fatalf("a session that writes: %v, %v", h, err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "9.part")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a session that writes left the part of a copy done: %v", err)
	}
}

// A disk the configuration marks draining stays draining while it can be read and written, awake or not; one mounted
// read-only, or missing, is what its check says; a disk not draining is always what its check says (specs.md §18).
func TestADrainingDiskStaysDrainingWhileItAnswers(t *testing.T) {
	draining, kept := &config.Disk{State: config.DiskDraining}, &config.Disk{}
	for _, tc := range []struct {
		disk       *config.Disk
		state, out solver.DiskState
	}{
		{draining, solver.DiskOnline, solver.DiskDraining},
		{draining, solver.DiskStandby, solver.DiskDraining},
		{draining, solver.DiskReadOnly, solver.DiskReadOnly},
		{draining, solver.DiskMissing, solver.DiskMissing},
		{kept, solver.DiskOnline, solver.DiskOnline},
		{kept, solver.DiskStandby, solver.DiskStandby},
	} {
		if got := heldState(tc.disk, tc.state); got != tc.out {
			t.Errorf("%q, found %s: %s", tc.disk.State, tc.state, got)
		}
	}
}

// A read that failed on a disk that no longer confirms is the disk's: Confirms records it lost, and the session writes
// to it no more (invariant 4, specs.md §10, §16). So is one whose mount path now leads elsewhere.
func TestADiskThatNoLongerConfirms(t *testing.T) {
	for _, tc := range []struct {
		name   string
		break_ func(b *bench)
	}{
		{"its head unreadable", func(b *bench) { b.unread[b.dirs["t3"]] = true }},
		{"another mount at its path", func(b *bench) {
			if err := b.moveAway(); err != nil {
				b.t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t)
			s := b.opened()
			if h, err := s.Handle(t.Context(), "t3"); h == nil || err != nil {
				t.Fatalf("%v, %v", h, err)
			}
			tc.break_(b)
			if ok, err := s.Confirms(t.Context(), "t3", syscall.EIO); ok || err != nil {
				t.Errorf("%v, %v", ok, err)
			}
			if !s.Lost() || s.Writable("t3") || s.Opened("t3") || b.diskState("t3") != "missing" {
				t.Errorf("lost %v, writable %v, t3 is %s", s.Lost(), s.Writable("t3"), b.diskState("t3"))
			}
		})
	}
}

// A disk a look found missing is let go of, and recorded missing by a session that writes only.
func TestMarkMissing(t *testing.T) {
	b := newBench(t)
	s := b.opened()
	if err := s.MarkMissing(t.Context(), "t9"); err != nil {
		t.Error(err)
	}
	if _, err := s.Handle(t.Context(), "t2"); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkMissing(t.Context(), "t2"); err != nil {
		t.Fatal(err)
	}
	if s.Opened("t2") || s.Readable("t2") || b.diskState("t2") != "missing" {
		t.Errorf("opened %v, readable %v, t2 is %s", s.Opened("t2"), s.Readable("t2"), b.diskState("t2"))
	}
	if h, err := s.Handle(t.Context(), "t2"); h != nil || err != nil {
		t.Errorf("a disk found missing opened again: %v, %v", h, err)
	}
	dry, err := Open(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	defer dry.Close()
	if err := dry.MarkMissing(t.Context(), "t1"); err != nil || dry.Readable("t1") || b.diskState("t1") != "online" {
		t.Errorf("a dry run: %v, readable %v, t1 is %s", err, dry.Readable("t1"), b.diskState("t1"))
	}
}

// A disk whose mount path leads nowhere when the session opens it is lost, never an empty one (invariant 4): its copy
// stays, and is no surplus to send.
func TestADiskThatCannotBeOpenedIsLost(t *testing.T) {
	b := newBench(t)
	if err := os.Rename(b.dirs["t3"], b.dirs["t3"]+".away"); err != nil {
		t.Fatal(err)
	}
	items, summary := b.prune()
	if len(items) != 1 || items[0].Outcome != outcomeUnavailable || !summary.DiskLost || b.diskState("t3") != "missing" {
		t.Fatalf("%+v, %+v, t3 is %s", items, summary, b.diskState("t3"))
	}
	if err := os.Rename(b.dirs["t3"]+".away", b.dirs["t3"]); err != nil {
		t.Fatal(err)
	}
	if items, _ := b.prune(); len(items) != 1 || items[0].Outcome != OutcomeTrashed {
		t.Errorf("once back: %+v", items)
	}
}

// Retire sends a surplus copy to the trash for a reason of the caller's, when prune would and only then; a run that
// may not write says it would; a disk with no surplus copy of the file says nothing (specs.md §13.3, §17.3).
func TestRetire(t *testing.T) {
	b := newBench(t)
	dry, err := Open(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := dry.Retire(t.Context(), b.fileA(), "t3", catalog.ReasonRebalance); err != nil || got != "to-trash" {
		t.Errorf("a dry run: %q, %v", got, err)
	}
	dry.Close()
	if !b.sourceThere() || b.count("SELECT count(*) FROM ops") != 0 {
		t.Error("a dry run moved the copy")
	}
	s := b.opened()
	if got, err := s.Retire(t.Context(), b.fileA(), "t1", catalog.ReasonRebalance); err != nil || got != "" {
		t.Errorf("no surplus copy there: %q, %v", got, err)
	}
	if got, err := s.Retire(t.Context(), b.fileA(), "t3", catalog.ReasonRebalance); err != nil || got != OutcomeTrashed {
		t.Errorf("%q, %v", got, err)
	}
	if b.sourceThere() || b.text("SELECT reason FROM trash") != "rebalance" {
		t.Error("the copy did not go to the trash, for that reason")
	}
}

// A transfer whose move lost its disk gives the catalog's error when the disk's state cannot be recorded: the error
// ends the run, and is never dropped for a look at an entry the trash does not hold.
func TestATransferGivesTheCatalogsErrorAfterAMoveThatFailed(t *testing.T) {
	b := newBench(t)
	s := b.opened()
	f := b.fileA()
	b.failOn("t3", "sync", syscall.EIO)
	b.refuse("no_state", "UPDATE OF state ON disks")
	got, err := s.Transfer(t.Context(), f, copyOn(f, "t3"))
	if err == nil || got != OutcomeIOError {
		t.Errorf("%q, %v, want io-error with the catalog's error", got, err)
	}
	if journal := b.text("SELECT group_concat(kind || ' ' || state, ', ') FROM ops"); journal != "trash planned" {
		t.Errorf("the journal says %q", journal)
	}
}

// The copy a cache disk held goes to its trash, then is purged from there at once, which gives its space back; a purge
// that fails leaves it in the trash, for its retention or trash.max_size (specs.md §19). A disk that may only be read
// keeps it.
func TestTransfer(t *testing.T) {
	b := newBench(t)
	s := b.opened()
	f := b.fileA()
	if got, err := s.Transfer(t.Context(), f, copyOn(f, "t3")); err != nil || got != OutcomeTrashed {
		t.Fatalf("%q, %v", got, err)
	}
	if b.sourceThere() || b.count("SELECT count(*) FROM trash") != 0 {
		t.Error("the copy stays, at its place or in the trash")
	}
	if got := b.text("SELECT group_concat(kind || ' ' || state, ', ') FROM ops"); got != "trash done, unlink done" {
		t.Errorf("the journal says %s", got)
	}
	b = newBench(t)
	b.failOn("t3", "unlink", syscall.EACCES)
	s = b.opened()
	f = b.fileA()
	if got, err := s.Transfer(t.Context(), f, copyOn(f, "t3")); err != nil || got != OutcomeTrashed {
		t.Fatalf("a purge that fails: %q, %v", got, err)
	}
	if b.sourceThere() || b.count("SELECT count(*) FROM trash") != 1 {
		t.Error("the copy is not in the trash")
	}
	b = newBench(t)
	b.ro[b.dirs["t3"]] = true
	s = b.opened()
	f = b.fileA()
	if got, err := s.Transfer(t.Context(), f, copyOn(f, "t3")); err != nil || got != outcomeUnavailable || !b.sourceThere() {
		t.Errorf("a disk that may only be read: %q, %v", got, err)
	}
}

// A copy that has not followed a rename yet waits for it: it is not what its row says, and prune leaves it (specs.md
// §17.3).
func TestAPruneOfACopyBehindARename(t *testing.T) {
	b := newBench(t)
	b.exec("UPDATE copies SET old_lpath = x'7a' WHERE disk_id = 't3'")
	items, summary := b.prune()
	if len(items) != 1 || items[0].Outcome != OutcomeChanged || summary.Stayed != 1 {
		t.Fatalf("%+v, %+v", items, summary)
	}
	if !b.sourceThere() || b.count("SELECT count(*) FROM ops") != 0 {
		t.Error("the copy moved")
	}
}

// A copy the configuration now wants is no surplus, whatever the last scan marked: the level counts the larger of the
// file's row and what the configuration says now (specs.md §17.3).
func TestAPruneOfACopyNowWanted(t *testing.T) {
	b := newBench(t)
	b.config = b.configWith("[defaults]\nreplicas = 2\n")
	items, _ := b.prune()
	if len(items) != 1 || items[0].Outcome != "below-level" {
		t.Fatalf("%+v", items)
	}
	if !b.sourceThere() {
		t.Error("a copy now wanted went")
	}
}

// configWith gives the bench's configuration with more text after it.
func (b *bench) configWith(more string) *config.Config {
	b.t.Helper()
	top := filepath.Dir(b.dirs["t1"])
	var text strings.Builder
	fmt.Fprintf(&text, "pool_id = \"p\"\ncatalog = %q\n%s[view]\nmount = %q\n", filepath.Join(top, "catalog.db"), more, filepath.Join(top, "pool"))
	for i, id := range []string{"t1", "t2", "t3"} {
		fmt.Fprintf(&text, "[[disk]]\nid = %q\nuuid = \"3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c3%d\"\nmount = %q\nfs = \"ext4\"\n", id, i, b.dirs[id])
	}
	c, err := config.Parse([]byte(text.String()))
	if err != nil {
		b.t.Fatal(err)
	}
	return c
}

// What a disk's tmp/ holds that no operation names is not Atoll's to remove; a tmp/ that cannot be read leaves its
// parts for the next time, and a disk that fails there is lost (specs.md §14.2).
func TestWhatTmpHoldsOfNoOperation(t *testing.T) {
	b := newBench(t)
	tmp := filepath.Join(b.dirs["t3"], "Atoll", "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "stranger"), []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.fail[b.dirs["t3"]] = func(call, name string) error {
		if call == "opendir" && name == "tmp" {
			return syscall.EACCES
		}
		return nil
	}
	if items, summary := b.prune(); len(items) != 1 || items[0].Outcome != OutcomeTrashed || summary.DiskLost {
		t.Fatalf("a tmp/ that cannot be read: %+v, %+v", items, summary)
	}
	delete(b.fail, b.dirs["t3"])
	b.opened().Close()
	if _, err := os.Stat(filepath.Join(tmp, "stranger")); err != nil {
		t.Errorf("what no operation names: %v", err)
	}
	b = newBench(t)
	b.fail[b.dirs["t3"]] = func(call, name string) error {
		if call == "opendir" && name == "tmp" {
			return syscall.EIO
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Join(b.dirs["t3"], "Atoll", "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if items, summary := b.prune(); len(items) != 1 || items[0].Outcome != outcomeUnavailable || !summary.DiskLost {
		t.Errorf("a tmp/ on a disk that fails: %+v, %+v", items, summary)
	}
}

// failTmp makes t3's tmp/ fail with EIO when a session opens the disk, which looks there first (specs.md §14.2).
func (b *bench) failTmp() {
	b.t.Helper()
	if err := os.MkdirAll(filepath.Join(b.dirs["t3"], "Atoll", "tmp"), 0o700); err != nil {
		b.t.Fatal(err)
	}
	b.fail[b.dirs["t3"]] = func(call, name string) error {
		if call == "opendir" && name == "tmp" {
			return syscall.EIO
		}
		return nil
	}
}

// A disk lost while a session opens it, as when its tmp/ answers EIO, takes no write in that session: whoever asked
// for the handle gets none, as for a disk that does not confirm (invariant 4, specs.md §17.1). The handle went back
// to the caller all the same, and a transfer or a send to the trash that opened the disk first then journaled and
// moved a copy on a disk the session had just recorded missing; a repair wrote its chunks there.
func TestADiskLostWhileOpenedTakesNoWrite(t *testing.T) {
	t.Run("handle", func(t *testing.T) {
		b := newBench(t)
		b.failTmp()
		s := b.opened()
		if h, err := s.Handle(t.Context(), "t3"); h != nil || err != nil || !s.Lost() || s.Opened("t3") {
			t.Errorf("a handle on a disk lost as it opened: %v, %v, lost %v", h, err, s.Lost())
		}
	})
	t.Run("transfer", func(t *testing.T) {
		b := newBench(t)
		b.failTmp()
		s := b.opened()
		f := b.fileA()
		if got, err := s.Transfer(t.Context(), f, copyOn(f, "t3")); err != nil || got != outcomeUnavailable {
			t.Errorf("%q, %v", got, err)
		}
		if !b.sourceThere() || b.count("SELECT count(*) FROM ops") != 0 || b.diskState("t3") != "missing" {
			t.Errorf("the copy there %v, %d operations, t3 %s", b.sourceThere(), b.count("SELECT count(*) FROM ops"), b.diskState("t3"))
		}
	})
	t.Run("send", func(t *testing.T) {
		b := newBench(t)
		b.failTmp()
		s := b.opened()
		f := b.fileA()
		if got, err := s.Send(t.Context(), f, copyOn(f, "t3"), "deleted"); err != nil || got != outcomeUnavailable {
			t.Errorf("%q, %v", got, err)
		}
		if !b.sourceThere() || b.count("SELECT count(*) FROM ops") != 0 {
			t.Error("a copy moved on a disk lost")
		}
	})
	t.Run("repair", func(t *testing.T) {
		r := rotted(t)
		r.b.failTmp()
		s := r.b.opened()
		if got, err := s.RepairChunks(t.Context(), r.file, r.copy, []int64{0}, nil, r.healthy, r.chunks); err != nil || got != outcomeUnavailable {
			t.Errorf("%q, %v", got, err)
		}
		if r.b.read("t3", "a") != "y" || r.b.count("SELECT count(*) FROM ops") != 0 {
			t.Error("a copy was written on a disk lost")
		}
	})
}

// A session that records nothing reads its disks as its mount check finds them, one mounted read-only since as one it
// cannot write to, and leaves every row of the catalog's disks as it was: its state, its room, when it was last seen.
// atoll scrub --dry-run is one, which takes no lock (specs.md §25). It confirms no disk, as a session that applies
// nothing does not.
func TestASessionThatRecordsNothing(t *testing.T) {
	b := newBench(t)
	rows := func() string {
		return b.text("SELECT group_concat(id || ' ' || state || ' ' || last_seen_ns || ' ' || capacity_bytes, ', ') FROM (SELECT * FROM disks ORDER BY id)")
	}
	before := rows()
	b.elapsed = int64(time.Hour)
	b.capacity = 1 << 20
	b.ro[b.dirs["t1"]] = true
	b.confirm = map[string]int{}
	s, err := OpenUnrecorded(t.Context(), b.db, b.config, b)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := s.VerdictOf(0); v.State != disks.Readonly {
		t.Errorf("t1's verdict: %+v", v)
	}
	if !s.Readable("t1") || s.Writable("t1") || !s.Writable("t2") {
		t.Errorf("t1 readable %t, writable %t; t2 writable %t", s.Readable("t1"), s.Writable("t1"), s.Writable("t2"))
	}
	if h, err := s.Handle(t.Context(), "t3"); h == nil || err != nil || b.confirm[b.dirs["t3"]] != 0 {
		t.Errorf("a handle: %v, %v, confirmed %d times", h, err, b.confirm[b.dirs["t3"]])
	}
	if after := rows(); after != before {
		t.Errorf("a session that records nothing wrote the disks' rows: %s, then %s", before, after)
	}
	// A session that records, even one that applies nothing, writes them.
	recording, err := Open(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	defer recording.Close()
	if after := rows(); after == before || b.text("SELECT state FROM disks WHERE id = 't1'") != "readonly" {
		t.Errorf("a session that records left the disks' rows: %s", after)
	}
}

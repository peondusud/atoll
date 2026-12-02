package trash

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/ops"
	"github.com/peondusud/atoll/internal/solver"
)

// logged gives what the package logs until the test ends.
func logged(t *testing.T) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &out
}

// Each move that failed has the outcome its error and its operation's kind give it: a name that collides is a
// restore's name-collision, and only a refused name otherwise; a path taken is a restore's or a rename's, an I/O error
// otherwise (specs.md §15.7, §17.4).
func TestEachFailedMoveHasItsOutcome(t *testing.T) {
	for _, tc := range []struct {
		kind string
		err  error
		want string
	}{
		{catalog.OpRestore, ops.ErrNameCollides, OutcomeNameCollision},
		{catalog.OpRename, ops.ErrNameCollides, OutcomeNameRefused},
		{catalog.OpTrash, ops.ErrNameRefused, OutcomeNameRefused},
		{catalog.OpRestore, ops.ErrPathTaken, OutcomePathTaken},
		{catalog.OpRename, ops.ErrPathTaken, OutcomePathTaken},
		{catalog.OpTrash, ops.ErrPathTaken, OutcomeIOError},
		{catalog.OpTrash, ops.ErrGone, OutcomeChanged},
		{catalog.OpRestore, syscall.EIO, OutcomeIOError},
	} {
		if got := failedOutcome(&ops.Op{Kind: tc.kind}, fmt.Errorf("move: %w", tc.err)); got != tc.want {
			t.Errorf("%s, %v: %s, want %s", tc.kind, tc.err, got, tc.want)
		}
	}
}

// A copy from the trash that reads back as its chunks, but not as the hash the entry records, is no copy of the
// entry: io-error, nothing at the path, the part gone and the operation undone (specs.md §14.2, §17.4).
func TestARestoreToOfAnEntryWhoseHashIsAnother(t *testing.T) {
	b := pruned(t)
	b.exec("UPDATE trash SET blake3 = ?", make([]byte, 32))
	b.restoredOnce("a", OutcomeIOError)
	if b.createState() != "undone" || b.partsOn("t1") != 0 || b.read("t1", "a") != "" || b.diskState("t1") != "online" {
		t.Errorf("the operation is %s, %d parts, t1 holds %q, t1 %s", b.createState(), b.partsOn("t1"), b.read("t1", "a"), b.diskState("t1"))
	}
}

// A file of the trash found shorter as it is read ends the copy at that read: changed, and nothing of the copy after
// it runs.
func TestARestoreToEndsAtAShortRead(t *testing.T) {
	b := pruned(t)
	shortened := false
	b.fail[b.dirs["t3"]] = func(call, _ string) error {
		if call == "read" && !shortened {
			shortened = true
			if err := os.Truncate(b.inTrash(1, "a"), 0); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}
	copied := false
	b.at["copied"] = func() { copied = true }
	b.restoredOnce("a", OutcomeChanged)
	if copied || b.createState() != "undone" || b.partsOn("t1") != 0 {
		t.Errorf("copied %v, the operation is %s, %d parts", copied, b.createState(), b.partsOn("t1"))
	}
}

// The reprise of a repair past a chunk that cannot be read, its disk confirmed and the repair resolved, loses nothing:
// the run goes on as one with no failure (flaw 34, invariant 4, specs.md §16.1).
func TestAnUnreadableChunkResolvedLosesNothing(t *testing.T) {
	r := rotted(t)
	r.b.failOn("t3", "readback", syscall.EIO)
	r.stoppedAt("journaled", []int64{0})
	s := r.b.opened()
	defer s.Close()
	if s.Lost() || r.repairState() == "planned" || r.b.diskState("t3") != "online" {
		t.Errorf("lost %v, the operation %s, t3 %s", s.Lost(), r.repairState(), r.b.diskState("t3"))
	}
}

// configInOrder gives the bench's configuration with its disks in the order given, which their positions follow.
func (b *bench) configInOrder(ids ...string) *config.Config {
	b.t.Helper()
	top := filepath.Dir(b.dirs["t1"])
	var text strings.Builder
	fmt.Fprintf(&text, "pool_id = \"p\"\ncatalog = %q\n[view]\nmount = %q\n", filepath.Join(top, "catalog.db"), filepath.Join(top, "pool"))
	for _, id := range ids {
		// The uuid newBench gave the disk: t1's ends in 0, t2's in 1, t3's in 2.
		fmt.Fprintf(&text, "[[disk]]\nid = %q\nuuid = \"3f1c9a2e-5b7d-4c1e-9a0b-2d4f6e8a1c3%c\"\nmount = %q\nfs = \"ext4\"\n", id, id[1]-1, b.dirs[id])
	}
	c, err := config.Parse([]byte(text.String()))
	if err != nil {
		b.t.Fatal(err)
	}
	return c
}

// The copies of a conflict come after the one kept by the position of their disks in the pool, whatever order the
// catalog reads them in, which is that of their disks' ids (specs.md §15.7).
func TestAResolutionOrdersTheOtherCopiesByThePool(t *testing.T) {
	b := conflicted(t)
	b.config = b.configInOrder("t3", "t2", "t1")
	items, _ := b.resolved("t3", false)
	if got := outcomesOf(items); got != "t3:kept t2:to-trash t1:to-trash " {
		t.Errorf("%s", got)
	}
}

// TestTheGuardSendsWhatLostItsNameToAnotherFile: a file the user put at the name since, of another inode, is not the
// data the link kept: that data goes to the trash all the same, and the new file stays (specs.md §17).
func TestTheGuardSendsWhatLostItsNameToAnotherFile(t *testing.T) {
	b := newBench(t)
	inode := b.lostItsName()
	b.write("t3", "a", "new")
	items, lost := b.guarded("t3", true)
	if lost || len(items) != 1 || items[0] != (LinkItem{Disk: "t3", Path: "a", Reason: solver.LinkDeleted, Outcome: OutcomeTrashed}) {
		t.Fatalf("%+v, lost %v", items, lost)
	}
	if got := inodeOf(t, b.inTrash(2, "a")); got != inode {
		t.Errorf("the trash holds %d, the link held %d", got, inode)
	}
	if b.read("t3", "a") != "new" || inodeOf(t, b.linkOf("t3", 1)) != 0 {
		t.Errorf("t3 holds %q; the link is there: %v", b.read("t3", "a"), inodeOf(t, b.linkOf("t3", 1)) != 0)
	}
}

// A folder Atoll made that holds something new stays, as it should, and says nothing; one whose removal fails
// otherwise stays too, and the log says so (specs.md §17.5).
func TestAFolderThatStaysIsLoggedOnlyForAFailure(t *testing.T) {
	out := logged(t)
	b := newBench(t)
	b.addFiles("d/x")
	b.own("t3", "d")
	if err := os.WriteFile(filepath.Join(b.dirs["t3"], "media", "d", "new"), []byte("n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.prune()
	if !b.there("t3", "d/new") || strings.Contains(out.String(), "a folder Atoll made stays") {
		t.Errorf("there %v; logged %s", b.there("t3", "d/new"), out.String())
	}
	out.Reset()
	b = newBench(t)
	b.addFiles("d/x")
	b.own("t3", "d")
	b.failOn("t3", "rmdir", syscall.EACCES)
	b.prune()
	if !b.there("t3", "d") || !strings.Contains(out.String(), "a folder Atoll made stays") {
		t.Errorf("there %v; logged %s", b.there("t3", "d"), out.String())
	}
}

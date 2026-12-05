package jobs

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/trash"
)

// linesSink is a Sink that keeps the disks' lines it is told of.
type linesSink struct{ told [][]DiskLine }

func (s *linesSink) Disks(list []DiskLine) error {
	s.told = append(s.told, slices.Clone(list))
	return nil
}
func (*linesSink) Decision(*Decision) error   { return nil }
func (*linesSink) Operation(*Operation) error { return nil }

// A pass tells its sink of the disks' lines once its looks are done, as atoll run prints them before what it decides.
func TestASinkIsToldOfTheDisks(t *testing.T) {
	b := pool(t)
	s := &linesSink{}
	if _, err := RunTo(t.Context(), b.db, b.config, b, true, s); err != nil {
		t.Fatal(err)
	}
	if len(s.told) != 1 {
		t.Fatalf("told %d times: %+v", len(s.told), s.told)
	}
	var ids []string
	for _, line := range s.told[0] {
		ids = append(ids, line.ID)
	}
	if !slices.Equal(ids, []string{"t1", "t2"}) {
		t.Errorf("the lines of %q", ids)
	}
}

// A swap through tmp/ on an NTFS disk waits only for a rename left planned on that disk: one left planned on another
// disk, which a pass cannot resolve while that disk may only be read, holds nothing back there (specs.md §15.12).
func TestASwapOnNTFSWaitsOnlyForARenameOfItsOwnDisk(t *testing.T) {
	b := ntfsSwapPool(t)
	b.exec("INSERT INTO ops(disk_id, kind, path, path2, file_key, started_ns, state) VALUES ('t1', 'rename', CAST('x' AS BLOB), CAST('y' AS BLOB), '', 1, 'planned')")
	b.ro[b.dirs["t1"]] = true
	out := b.pass()
	for _, path := range []string{"a", "b"} {
		if got := outcomeOf(out, KindRename, path); got != trash.OutcomeRenamed {
			t.Errorf("the rename of %s: %q, want %q (%+v)", path, got, trash.OutcomeRenamed, out.Operations)
		}
	}
	if got := b.readMedia("t2", "a"); got != fileAtB {
		t.Errorf("a on t2 holds %q, want %q", got, fileAtB)
	}
	if got := b.readMedia("t2", "b"); got != fileAtA {
		t.Errorf("b on t2 holds %q, want %q", got, fileAtA)
	}
	if n := b.count("SELECT count(*) FROM ops WHERE state = 'planned' AND disk_id = 't1'"); n != 1 {
		t.Errorf("%d operations left planned on t1, want the one", n)
	}
}

// A dry run lists a chain of renames as a pass makes it, round after round: the rename whose target the first frees
// is to-rename too, not path-taken (specs.md §15.12).
func TestADryRunListsAChainOfRenames(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a", "the file at a")
		b.write(id, "b", "the file at b, longer")
	}
	b.scan(true)
	b.rename("t1", "b", "c")
	b.rename("t1", "a", "b")
	b.pass()
	b.now += 30_000_000_000
	out, err := Run(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, op := range out.Operations {
		if op.Disk == "t2" && op.Kind == KindRename {
			got = append(got, op.Path+">"+op.To+":"+op.Outcome)
		}
	}
	slices.Sort(got)
	if want := []string{"a>b:" + OutcomeToRename, "b>c:" + OutcomeToRename}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

// atoll repair by file makes the copy it sent to the trash again at once, as atoll replicate --now does, from the healthy
// copy (specs.md §16.1).
func TestARepairByFileMakesTheCopyAgainAtOnce(t *testing.T) {
	b, data := repairBench(t, "[defaults]\nsettle = \"0s\"\n")
	b.rotChunks("t2", "a.mkv", data, 1)
	b.scrub(ScrubOptions{Apply: true})
	out := b.repair(RepairOptions{Apply: true, Mode: RepairFile})
	if len(out.Items) != 1 || out.Items[0].Outcome != trash.OutcomeRepaired || out.Items[0].Mode != RepairFile {
		t.Fatalf("%+v", out)
	}
	if !b.exists("t2", "media/a.mkv") || b.read("t2", "a.mkv") != string(data) {
		t.Fatal("not made again")
	}
	if got := b.text("SELECT state FROM copies WHERE disk_id = 't2'"); got != "ok" {
		t.Errorf("the copy is %s", got)
	}
}

// atoll repair by chunk writes the bad chunks alone: a copy its file lacks on another disk waits for a pass, as nothing
// repair does places a file (specs.md §16.1, invariant 18).
func TestARepairByChunkLeavesTheOtherCopiesToAPass(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 2\nsettle = \"0s\"\n", "t1", "t2", "t3")
	data := film()
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a.mkv", string(data))
	}
	b.scan(true)
	b.now += int64(month)
	b.rotChunks("t2", "a.mkv", data, 0)
	b.scrub(ScrubOptions{Apply: true})
	out := b.repair(RepairOptions{Apply: true})
	if len(out.Items) != 1 || out.Items[0].Outcome != trash.OutcomeRepaired || out.Items[0].Mode != RepairChunk {
		t.Fatalf("%+v", out)
	}
	if b.read("t2", "a.mkv") != string(data) {
		t.Error("not repaired")
	}
	if b.exists("t3", "media/a.mkv") {
		t.Error("a repair by chunk made the copy of t3")
	}
}

// A corrupt copy left in the root that someone put right by hand is read whole when a scrub takes it again: it holds
// its file's content, so it stays where it is, verified, and its file is no conflict (specs.md §16, §16.1).
func TestACorruptCopyPutRightByHandIsKeptWhenTakenAgain(t *testing.T) {
	b := rottenOnT2(t, "")
	b.scrub(ScrubOptions{Apply: true})
	if got := b.text("SELECT state FROM copies WHERE disk_id = 't2'"); got != "corrupt" {
		t.Fatalf("the copy is %s", got)
	}
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(b.dirs["t2"], "media", "a.mkv"), []byte(healthyFilm), 0o644); err != nil {
		t.Fatal(err)
	}
	out := b.scrub(ScrubOptions{Apply: true, Quarantine: true})
	t2 := diskOf(out, "t2")
	if !slices.Equal(t2.Again, []string{"a.mkv"}) || !slices.Equal(t2.Kept, []string{"a.mkv"}) || len(t2.Conflict) != 0 {
		t.Fatalf("%+v", *t2)
	}
	if got := b.text("SELECT c.state || ' ' || f.state FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = 't2'"); got != "ok ok" {
		t.Errorf("the copy and its file are %s", got)
	}
	if got := b.read("t2", "a.mkv"); got != healthyFilm {
		t.Errorf("the copy holds %q", got)
	}
}

// The view's operations that are a user's deletion are a deletion's, and a replacement's trash of the copy at its new
// name; the trash of the copy a move of a new file leaves on the full disk is the move's own, surplus, never a user's
// deletion of that file (specs.md §21.2; conformance/models/README.md, flaw 18).
func TestOnlyAUsersDeletionThroughTheViewIsSentToTrash(t *testing.T) {
	for _, tc := range []struct {
		name string
		v    catalog.ViewOp
		want string
	}{
		{"a deletion", catalog.ViewOp{Kind: catalog.ViewUnlink, OpID: 4, FileKey: "11", OpKind: catalog.OpTrash, OpFileKey: "11"}, "11"},
		{"a replacement", catalog.ViewOp{Kind: catalog.ViewReplace, OpID: 4, FileKey: "11", OpKind: catalog.OpTrash, OpFileKey: "12"}, "12"},
		{"a replacement that sent nothing", catalog.ViewOp{Kind: catalog.ViewReplace, FileKey: "11"}, ""},
		{"a move's trash of the copy it leaves", catalog.ViewOp{Kind: catalog.ViewMove, OpID: 4, FileKey: "11", OpKind: catalog.OpTrash, OpFileKey: "13"}, ""},
		{"a move's create", catalog.ViewOp{Kind: catalog.ViewMove, OpID: 4, FileKey: "11", OpKind: catalog.OpCreate}, ""},
	} {
		if got := sentToTrash(&tc.v); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

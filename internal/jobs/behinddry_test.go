package jobs

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/trash"
)

// A file deleted whose copy on another disk is still behind its rename, at its old name, its rename's job queued while
// that disk was read-only: a dry run lists that rename before the copy's trash, as a real pass runs the queued rename
// first. A holder giving way alone sends its copy behind to the trash where it is (flaw 99).
func TestADryRunListsTheRenameOfACopyBehindBeforeItsTrash(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "x")
	b.write("t2", "a", "x")
	b.scan(true)
	b.ro[b.dirs["t2"]] = true
	b.rename("t1", "a", "a2")
	b.settle()
	b.scan(true)
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't2' AND old_lpath IS NOT NULL"); got != 1 {
		t.Fatalf("%d copies behind on t2", got)
	}
	delete(b.ro, b.dirs["t2"])
	b.remove("t1", "a2")
	dry := b.dryPass()
	if !slices.Equal(dry.Decisions, []Decision{{Path: "a2", Kind: "deleted"}}) {
		t.Fatalf("the dry run decides %+v", dry.Decisions)
	}
	if len(dry.Operations) != 2 || dry.Operations[0] != (Operation{Disk: "t2", Kind: KindRename, Path: "a", To: "a2", Outcome: OutcomeToRename}) ||
		dry.Operations[1].Disk != "t2" || dry.Operations[1].Kind != KindTrash || dry.Operations[1].Reason != reasonDeleted {
		t.Errorf("the dry run lists %+v", dry.Operations)
	}
	if out := b.pass(); !slices.Equal(out.Operations, []Operation{{Disk: "t2", Kind: KindRename, Path: "a", To: "a2", Outcome: OutcomeRenamed}}) {
		t.Errorf("the pass after it: %+v", out.Operations)
	}
}

// A dry run lists the trash of a copy behind, its file deleted, where that copy is once the renames it lists ran: a real
// pass runs the queued rename, of the copy or of its folder, then the trash, at the copy's new name. It listed the
// trash at the name the rename leaves.
func TestADryRunListsATrashWhereTheCopyIsOnceRenamed(t *testing.T) {
	for _, tc := range []struct {
		name, from, to, path string
	}{
		{"a file", "a", "a2", "a2"},
		{"a folder", "Films", "Movies", "Movies/x.mkv"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			file := map[string]string{"a file": "a", "a folder": "Films/x.mkv"}[tc.name]
			for _, id := range []string{"t1", "t2"} {
				b.write(id, file, "x")
				b.write(id, "keep", "k")
			}
			b.scan(true)
			b.ro[b.dirs["t2"]] = true
			b.rename("t1", tc.from, tc.to)
			b.settle()
			b.scan(true)
			b.remove("t1", tc.path)
			b.pass()
			b.now += settleNS + 60_000_000_000
			b.pass()
			if got := b.count("SELECT count(*) FROM jobs WHERE dst_disk = 't2' AND kind = 'trash'"); got != 1 {
				t.Fatalf("%d trash jobs for t2", got)
			}
			delete(b.ro, b.dirs["t2"])
			b.now += 60_000_000_000
			dry := b.dryPass()
			real := b.pass()
			done := map[string]string{OutcomeToRename: OutcomeRenamed, OutcomeToTrash: trash.OutcomeTrashed}
			var said []Operation
			for _, op := range dry.Operations {
				op.Outcome = done[op.Outcome]
				said = append(said, op)
			}
			if !slices.Equal(said, real.Operations) {
				t.Errorf("the dry run lists %+v, the pass after it does %+v", dry.Operations, real.Operations)
			}
			if !slices.ContainsFunc(real.Operations, func(o Operation) bool { return o.Kind == KindTrash && o.Path == tc.path }) {
				t.Errorf("the pass trashes %+v", real.Operations)
			}
		})
	}
}

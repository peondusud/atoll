package jobs

import (
	"strconv"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/watch"
)

// A folder's rename of the view, done on t1, Shows/D to Shows/E, which t2 missed (viewFolderMoves; specs.md §15.12,
// §21.2; observation 5): it stands, and goes on to t2, while t1 holds the folder its journal names, by its inode, at
// the new name, as t1's entry there already says; not while t1 holds another folder there, or a file, nor while a
// folder's job of t1 takes it back, nor while t1's entry at the new name names another folder or one born after the
// rename, nor while a folder this pass found renamed on t1 comes to either name. A rename taken back leaves the next one
// to be read.
func TestAFolderRenameOfTheViewStandsOnlyOnTheFolderItsJournalNames(t *testing.T) {
	at := time.Now().Add(time.Hour).UnixNano()
	// setup gives t1 with Shows/D and Films/D renamed to E, their entries at E naming them, t2 at D, and the view's
	// rename of Shows/D, keyed by t1's folder at Shows/E.
	setup := func(t *testing.T) (*bench, catalog.ViewOp) {
		t.Helper()
		b := newBench(t, "t1", "t2")
		for _, id := range []string{"t1", "t2"} {
			b.write(id, "Shows/D/e1.mkv", "the episode")
			b.write(id, "Films/D/f1.mkv", "the film")
		}
		b.scan(true)
		for _, top := range []string{"Shows", "Films"} {
			b.rename("t1", top+"/D", top+"/E")
			key := strconv.FormatUint(b.inodeOf("t1", top+"/E"), 10)
			b.exec("UPDATE entries SET lpath = ?, file_key = ?, btime_ns = NULL WHERE disk_id = 't1' AND lpath = ?",
				[]byte(top+"/E"), key, []byte(top+"/D"))
		}
		v := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
			State: catalog.OpDone, Holders: []string{"t1", "t2"}, AtNS: at,
			FileKey: strconv.FormatUint(b.inodeOf("t1", "Shows/E"), 10)}
		return b, v
	}
	// run reads the given operations and says which stand and which go on to the disks that missed them.
	run := func(t *testing.T, b *bench, ops []catalog.ViewOp, set func(p *pass)) (kept []int64, moved map[string]string) {
		t.Helper()
		p := unitPass(t, b, nil)
		p.viewOps = ops
		if set != nil {
			set(p)
		}
		if err := p.viewFolderMoves(t.Context()); err != nil {
			t.Fatal(err)
		}
		for _, s := range p.keptOps {
			kept = append(kept, s.op.ID)
		}
		moved = map[string]string{}
		for k, to := range p.viewMoves {
			moved[k.disk+":"+k.from] = to
		}
		return kept, moved
	}
	t.Run("stands", func(t *testing.T) {
		b, v := setup(t)
		kept, moved := run(t, b, []catalog.ViewOp{v}, nil)
		if len(kept) != 1 || moved["t1:Shows/D"] != "Shows/E" {
			t.Errorf("kept %v, moved %v: want the rename standing and going on", kept, moved)
		}
	})
	t.Run("another folder at the new name", func(t *testing.T) {
		b, v := setup(t)
		b.mkdir("t1", "Other/Z")
		v.FileKey = strconv.FormatUint(b.inodeOf("t1", "Other/Z"), 10)
		if kept, moved := run(t, b, []catalog.ViewOp{v}, nil); len(kept) != 0 || len(moved) != 0 {
			t.Errorf("kept %v, moved %v: want nothing for a folder the journal does not name", kept, moved)
		}
	})
	t.Run("a file at the new name", func(t *testing.T) {
		b, v := setup(t)
		v.Path, v.Path2 = "Shows/D/e1.mkv", "Shows/E/e1.mkv"
		v.FileKey = strconv.FormatUint(b.inodeOf("t1", "Shows/E/e1.mkv"), 10)
		if kept, moved := run(t, b, []catalog.ViewOp{v}, nil); len(kept) != 0 || len(moved) != 0 {
			t.Errorf("kept %v, moved %v: want nothing for a file", kept, moved)
		}
	})
	t.Run("taken back, then another", func(t *testing.T) {
		b, v := setup(t)
		films := v
		films.ID, films.Path, films.Path2 = 2, "Films/D", "Films/E"
		films.FileKey = strconv.FormatUint(b.inodeOf("t1", "Films/E"), 10)
		kept, _ := run(t, b, []catalog.ViewOp{v, films}, func(p *pass) {
			p.backJobs = map[string][]catalog.FolderJob{"t1": {{Src: "t2", Dst: "t1", From: "Shows/E", To: "Shows/D"}}}
		})
		if len(kept) != 1 || kept[0] != 2 {
			t.Errorf("kept %v: want the second rename alone, the first taken back", kept)
		}
	})
	t.Run("the entry names another folder", func(t *testing.T) {
		b, v := setup(t)
		b.exec("UPDATE entries SET file_key = ? WHERE disk_id = 't1' AND lpath = ?", v.FileKey+"9", []byte("Shows/E"))
		if kept, moved := run(t, b, []catalog.ViewOp{v}, nil); len(kept) != 1 || len(moved) != 0 {
			t.Errorf("kept %v, moved %v: want it standing, going on nowhere", kept, moved)
		}
	})
	t.Run("the entry's folder born at the rename", func(t *testing.T) {
		b, v := setup(t)
		b.exec("UPDATE entries SET btime_ns = ? WHERE disk_id = 't1' AND lpath = ?", at, []byte("Shows/E"))
		if kept, moved := run(t, b, []catalog.ViewOp{v}, nil); len(kept) != 1 || moved["t1:Shows/D"] != "Shows/E" {
			t.Errorf("kept %v, moved %v: want it going on, its folder born no later than the rename", kept, moved)
		}
		b.exec("UPDATE entries SET btime_ns = ? WHERE disk_id = 't1' AND lpath = ?", at+1, []byte("Shows/E"))
		if kept, moved := run(t, b, []catalog.ViewOp{v}, nil); len(kept) != 1 || len(moved) != 0 {
			t.Errorf("kept %v, moved %v: want it going on nowhere, its folder born after the rename", kept, moved)
		}
	})
	t.Run("a folder found renamed into the new name", func(t *testing.T) {
		b, v := setup(t)
		kept, moved := run(t, b, []catalog.ViewOp{v}, func(p *pass) {
			p.moves["t1"] = []watch.FolderMove{{From: "Other/A", To: "Shows/E/A"}}
		})
		if len(kept) != 1 || len(moved) != 0 {
			t.Errorf("kept %v, moved %v: want it standing, going on nowhere", kept, moved)
		}
	})
}

// The renames a disk that missed two folders' renames of the view gets (backRenamesOn; "wait then follow"): t2 missed
// both Shows/D's and Films/D's renames to E, made on t1; it already holds something at Shows/E, so it gets Films/D's
// rename alone, the first left out not stopping the second.
func TestADiskGetsTheRenamesItMissedPastOneWhoseNewNameItHolds(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/e1.mkv", "the episode")
		b.write(id, "Films/D/f1.mkv", "the film")
	}
	b.scan(true)
	at := time.Now().Add(time.Hour).UnixNano()
	var ops []catalog.ViewOp
	for i, top := range []string{"Shows", "Films"} {
		b.rename("t1", top+"/D", top+"/E")
		b.exec("UPDATE entries SET file_key = ? WHERE disk_id = 't2' AND lpath = ?",
			strconv.FormatUint(b.inodeOf("t2", top+"/D"), 10), []byte(top+"/D"))
		ops = append(ops, catalog.ViewOp{ID: int64(i + 1), Kind: catalog.ViewRename, Disk: "t1", Path: top + "/D",
			Path2: top + "/E", Folder: true, State: catalog.OpDone, Holders: []string{"t1", "t2"}, AtNS: at,
			FileKey: strconv.FormatUint(b.inodeOf("t1", top+"/E"), 10)})
	}
	b.mkdir("t2", "Shows/E")
	p := unitPass(t, b, nil)
	p.viewOps = ops
	for i := range p.viewOps {
		p.keptOps = append(p.keptOps, standing{op: &p.viewOps[i], chain: catalog.ViewChainOf(p.viewOps, &p.viewOps[i])})
	}
	var t2 *config.Disk
	for i := range b.config.Disks {
		if b.config.Disks[i].ID == "t2" {
			t2 = &b.config.Disks[i]
		}
	}
	jobs, err := p.backRenamesOn(t.Context(), t2)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].From != "Films/D" || jobs[0].To != "Films/E" || !jobs[0].Chain {
		t.Errorf("t2 gets %+v, want Films/D's rename alone", jobs)
	}
}

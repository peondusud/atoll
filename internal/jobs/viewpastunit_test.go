package jobs

import (
	"slices"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/trash"
	"github.com/peondusud/atoll/internal/watch"
)

// unitPass gives a pass on the bench as run gives it once its look is over: every disk walked, a session open, the
// configuration given, so that a test asks one of its steps what it reads of a journal and of the disks.
func unitPass(t *testing.T, b *bench, c *config.Config) *pass {
	t.Helper()
	if c == nil {
		c = b.config
	}
	p := newPass(b.db, c, b, true, nil, nil)
	session, err := trash.Open(t.Context(), b.db, c, b, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	p.session = session
	for i := range c.Disks {
		p.walked[c.Disks[i].ID] = true
	}
	return p
}

// pastRename is the view's rename of Shows/D to Shows/E, made on t1 and t2, its journal keying for t1 the folder t1
// holds at Shows/G, where a user then renamed it directly from Shows/E (readPast; specs.md §21.2; observation 1 of
// 2026-12-05, the maintainer's remedy that day, "follow t1's direct rename").
func pastRename(id int64, state, key string) catalog.ViewOp {
	return catalog.ViewOp{ID: id, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
		State: state, Holders: []string{"t1", "t2"}, HolderKeys: map[string]string{"t1": key, "t2": "1"}}
}

// What readPast finds of a folder renamed directly on t1 from where the view's rename left it: only the rename of
// that folder, done, keyed for t1 by the inode t1 holds at the user's new name, whichever operations come before it
// in the journal; and a disk whose look at that name fails says nothing of a rename that keyed none on it.
func TestWhatAPassReadsOfAFolderRenamedPastTheView(t *testing.T) {
	for _, tc := range []struct {
		name string
		// ops gives the journal from the inode of t1's folder at Shows/G and that of another folder of t1.
		ops  func(key, other string) []catalog.ViewOp
		eio  bool
		want int64 // the operation read as the one the user's rename went past, 0 for none
	}{
		{"the view's rename, done", func(key, _ string) []catalog.ViewOp {
			return []catalog.ViewOp{pastRename(1, catalog.OpDone, key)}
		}, false, 1},
		{"the view's rename, planned still", func(key, _ string) []catalog.ViewOp {
			return []catalog.ViewOp{pastRename(1, catalog.OpPlanned, key)}
		}, false, 0},
		{"a folder made before the view's rename", func(key, _ string) []catalog.ViewOp {
			return []catalog.ViewOp{{ID: 1, Kind: catalog.ViewMkdir, Disk: "t1", Path: "Other", Folder: true, State: catalog.OpDone},
				pastRename(2, catalog.OpDone, key)}
		}, false, 2},
		// A folder the view made, which its journal keys as it keys a folder's rename (migration 0034), is no rename: a
		// user's rename of it, directly on its disk, went past nothing of the view.
		{"a folder the view made at that name, keyed by the folder", func(key, _ string) []catalog.ViewOp {
			return []catalog.ViewOp{{ID: 1, Kind: catalog.ViewMkdir, Disk: "t1", Path: "Shows/E", Folder: true, State: catalog.OpDone,
				Holders: []string{"t1"}, HolderKeys: map[string]string{"t1": key}}}
		}, false, 0},
		{"the view's rename, keying another folder of t1", func(_, other string) []catalog.ViewOp {
			return []catalog.ViewOp{pastRename(1, catalog.OpDone, other)}
		}, false, 0},
		// Its rename on, Shows/E to Shows/F, keyed by the same folder: the user's rename went past both from the chain's
		// end, where the catalog holds t1's folder; the first, whose chain is the whole, is the one read.
		{"the view's rename and its rename on, from the chain's end", func(key, _ string) []catalog.ViewOp {
			on := pastRename(2, catalog.OpDone, key)
			on.Path, on.Path2 = "Shows/E", "Shows/F"
			return []catalog.ViewOp{pastRename(1, catalog.OpDone, key), on}
		}, false, 1},
		{"the view's rename, keying none on t1, whose look fails", func(string, string) []catalog.ViewOp {
			op := pastRename(1, catalog.OpDone, "")
			delete(op.HolderKeys, "t1")
			return []catalog.ViewOp{op}
		}, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			b.write("t1", "Shows/G/e1.mkv", "the episode")
			b.mkdir("t1", "Other")
			p := unitPass(t, b, nil)
			p.viewOps = tc.ops(strconv.FormatUint(b.inode("t1", "Shows/G"), 10), strconv.FormatUint(b.inode("t1", "Other"), 10))
			from := "Shows/E"
			if len(p.viewOps) == 2 && p.viewOps[1].Path == "Shows/E" {
				from = "Shows/F"
			}
			p.moves["t1"] = []watch.FolderMove{{From: from, To: "Shows/G"}}
			if tc.eio {
				b.fail[b.dirs["t1"]] = func(call, name string) error {
					if call == "stat" && name == "G" {
						return syscall.EIO
					}
					return nil
				}
			}
			if err := p.readPast(t.Context()); err != nil {
				t.Fatal(err)
			}
			pm, ok := p.past[folderKey{"t1", from}]
			switch {
			case tc.want == 0 && ok:
				t.Errorf("past read as %+v", pm.op)
			case tc.want != 0 && (!ok || pm.op.ID != tc.want):
				t.Errorf("past %v %+v, want the operation %d", ok, pm.op, tc.want)
			}
		})
	}
}

// A file at the name a folder was found renamed to is not the folder the view's rename keyed there, whatever its inode,
// which a filesystem hands out again once the folder is removed (readPast; specs.md §21.2): the user's rename went past
// nothing of the view. Its age does not tell it apart on a filesystem that keeps no creation time; here the rename is
// journaled after the file was born, which reads the same.
func TestAFileAtTheNewNameIsNoFolderRenamedPastTheView(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "Shows/G", "a file, on the inode the journal keyed")
	p := unitPass(t, b, nil)
	op := pastRename(1, catalog.OpDone, strconv.FormatUint(b.inode("t1", "Shows/G"), 10))
	op.AtNS = time.Now().Add(time.Hour).UnixNano()
	p.viewOps = []catalog.ViewOp{op}
	p.moves["t1"] = []watch.FolderMove{{From: "Shows/E", To: "Shows/G"}}
	if err := p.readPast(t.Context()); err != nil {
		t.Fatal(err)
	}
	if pm, ok := p.past[folderKey{"t1", "Shows/E"}]; ok {
		t.Errorf("past read as %+v", pm.op)
	}
}

// A folder made through the view, which the journal keys as it keys a folder's rename (migration 0034), is no rename:
// viewFolderMoves asks nothing of its holders, no look at its name on their disks and nothing kept of them (madeOn).
func TestAFolderTheViewMadeIsAskedNothingOfItsHolders(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "Shows/E/e1.mkv", "the episode")
	p := unitPass(t, b, nil)
	p.viewOps = []catalog.ViewOp{{ID: 1, Kind: catalog.ViewMkdir, Disk: "t1", Path: "Shows/E", Folder: true, State: catalog.OpDone,
		Holders: []string{"t1"}, HolderKeys: map[string]string{"t1": strconv.FormatUint(b.inode("t1", "Shows/E"), 10)}}}
	looks := 0
	b.fail[b.dirs["t1"]] = func(call, _ string) error {
		if call == "stat" {
			looks++
		}
		return nil
	}
	if err := p.viewFolderMoves(t.Context()); err != nil {
		t.Fatal(err)
	}
	if looks != 0 || len(p.made) != 0 {
		t.Errorf("%d looks at t1, holders kept of %v", looks, p.made)
	}
}

// The renames pastJobs gives for t1's folder renamed past the view's rename: one on each other holder of that rename
// whose catalog holds the folder at its old name or at its chain's end, never on t1 itself, on a holder that made a
// folder at the old name again (madeOn), on a disk failed, or on one whose catalog holds neither name.
func TestTheRenamesThatFollowAFolderRenamedPastTheView(t *testing.T) {
	for _, tc := range []struct {
		name   string
		made   bool // t2 made a folder at the old name again
		failed bool // t2 is failed
		gone   bool // the catalog holds t2's folder at neither name
		want   []string
	}{
		{"t2 holding it", false, false, false, []string{"t2"}},
		{"t2 made it again at the old name", true, false, false, nil},
		{"t2 failed", false, true, false, nil},
		{"t2 holding neither name", false, false, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			b.write("t1", "Shows/D/e1.mkv", "the episode")
			b.write("t2", "Shows/D/e1.mkv", "the episode")
			b.scan(true)
			if tc.gone {
				b.exec("DELETE FROM entries WHERE disk_id = 't2' AND lpath = CAST('Shows/D' AS BLOB)")
			}
			c := b.config
			if tc.failed {
				clone := *b.config
				clone.Disks = slices.Clone(b.config.Disks)
				for i := range clone.Disks {
					if clone.Disks[i].ID == "t2" {
						clone.Disks[i].State = config.DiskFailed
					}
				}
				c = &clone
			}
			p := unitPass(t, b, c)
			p.past, p.made = map[folderKey]pastMove{}, map[int64]map[string]bool{}
			op := pastRename(1, catalog.OpDone, strconv.FormatUint(b.inode("t1", "Shows/D"), 10))
			op.HolderKeys["t2"] = strconv.FormatUint(b.inode("t2", "Shows/D"), 10)
			move := watch.FolderMove{From: "Shows/D", To: "Shows/G"}
			p.past[folderKey{"t1", move.From}] = pastMove{op: &op, chain: catalog.ViewChainOf([]catalog.ViewOp{op}, &op)}
			if tc.made {
				p.made[op.ID] = map[string]bool{"t2": true}
			}
			jobs, err := p.pastJobs(t.Context(), "t1", move)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, j := range jobs {
				if j.Src != "t1" || j.From != "Shows/E" || j.To != "Shows/G" || !j.Past || j.Key != op.HolderKeys[j.Dst] {
					t.Errorf("job %+v", j)
				}
				got = append(got, j.Dst)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("renames on %v, want %v", got, tc.want)
			}
		})
	}
}

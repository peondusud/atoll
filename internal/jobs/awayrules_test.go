package jobs

import (
	"database/sql"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/trash"
	"github.com/peondusud/atoll/internal/watch"
)

func TestAReplacementIsSweptByTheLostOneThatTookItsPlaceAlone(t *testing.T) {
	op := func(id int64, kind, from, to, state string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: kind, Path: from, Path2: to, State: state, Disk: "t1"}
	}
	done := catalog.OpDone
	first := op(3, catalog.ViewReplace, "x", "y", done)
	left := map[int64]replacement{2: {lost: true}, 8: {lost: true}, 9: {}}
	for name, c := range map[string]struct {
		since []catalog.ViewOp
		want  bool
	}{
		"nothing since":                    {nil, false},
		"a lost one":                       {[]catalog.ViewOp{op(8, catalog.ViewReplace, "w", "y", done)}, true},
		"one that is not lost":             {[]catalog.ViewOp{op(9, catalog.ViewReplace, "w", "y", done)}, false},
		"one not lost, then a lost one":    {[]catalog.ViewOp{op(5, catalog.ViewReplace, "w", "y", done), op(8, catalog.ViewReplace, "w", "y", done)}, false},
		"a lost one before it":             {[]catalog.ViewOp{op(2, catalog.ViewReplace, "w", "y", done)}, false},
		"a lost one elsewhere":             {[]catalog.ViewOp{op(8, catalog.ViewReplace, "w", "z", done)}, false},
		"deleted, then a lost one":         {[]catalog.ViewOp{op(5, catalog.ViewUnlink, "y", "", done), op(8, catalog.ViewReplace, "w", "y", done)}, false},
		"another deleted, then a lost one": {[]catalog.ViewOp{op(5, catalog.ViewUnlink, "z", "", done), op(8, catalog.ViewReplace, "w", "y", done)}, true},
		"renamed, a lost one there":        {[]catalog.ViewOp{op(5, catalog.ViewRename, "y", "z", done), op(8, catalog.ViewReplace, "w", "z", done)}, true},
		"renamed, a lost one behind it":    {[]catalog.ViewOp{op(5, catalog.ViewRename, "y", "z", done), op(8, catalog.ViewReplace, "w", "y", done)}, false},
		"a rename undone, then a lost one": {[]catalog.ViewOp{op(5, catalog.ViewRename, "y", "z", catalog.OpUndone), op(8, catalog.ViewReplace, "w", "y", done)}, true},
	} {
		if got := replacedByLost(append([]catalog.ViewOp{first}, c.since...), &first, left); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestAReplacementGoesWithTheLostOneOnlyOnceItsVersionWentToTheTrash(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "x", "a film")
	b.write("t2", "x", "a film")
	b.scan(true)
	key := b.text("SELECT file_key FROM copies WHERE disk_id = 't2'")
	replace := func(id int64, disk, from, key string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: catalog.ViewReplace, Path: from, Path2: "y", State: catalog.OpDone, Disk: disk, FileKey: key, OpID: 1, OpKind: catalog.OpTrash, OpDisk: disk, OpFileKey: "99", AtNS: 100}
	}
	unlink := catalog.ViewOp{ID: 9, Kind: catalog.ViewUnlink, Path: "y", State: catalog.OpDone, Disk: "t1", AtNS: 300}
	last := replace(8, "t2", "w", "40")
	for name, c := range map[string]struct {
		first catalog.ViewOp
		since []catalog.ViewOp
		kind  string
		at    int64
		want  bool
	}{
		"its version in the trash":         {replace(3, "t1", "v", "30"), []catalog.ViewOp{last}, catalog.OpTrash, 200, true},
		"nothing done to its version":      {replace(3, "t1", "v", "30"), []catalog.ViewOp{last}, "", 0, false},
		"in the trash before it":           {replace(3, "t1", "v", "30"), []catalog.ViewOp{last}, catalog.OpTrash, 50, false},
		"put back since":                   {replace(3, "t1", "v", "30"), []catalog.ViewOp{last}, catalog.OpRestore, 200, false},
		"the last deleted":                 {replace(3, "t1", "v", "30"), []catalog.ViewOp{last, unlink}, catalog.OpTrash, 200, false},
		"no other since":                   {replace(3, "t1", "v", "30"), nil, catalog.OpTrash, 200, false},
		"on the disk lost, its file there": {replace(3, "t2", "x", key), []catalog.ViewOp{last}, catalog.OpTrash, 200, false},
	} {
		b.exec("DELETE FROM ops")
		if c.kind != "" {
			b.exec("INSERT INTO ops(disk_id, kind, path, path2, file_key, started_ns, state) VALUES (?, ?, x'79', x'7a', ?, ?, 'done')", c.first.Disk, c.kind, c.first.FileKey, c.at)
		}
		left, err := replacementsOf(t.Context(), b.db, append([]catalog.ViewOp{c.first}, c.since...), func(disk string) bool { return disk == "t2" }, func(disk string) bool { return disk == "t2" })
		if err != nil {
			t.Fatal(err)
		}
		if left[3].lost != c.want {
			t.Errorf("%s: %+v, want lost %v", name, left[3], c.want)
		}
	}
}

func TestAFolderRenamedOnADiskAwayKeepsWhatFollowedIt(t *testing.T) {
	rename := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Folder: true, Path: "A", Path2: "B", State: catalog.OpDone, Disk: "t3"}
	with := func(set func(*catalog.ViewOp)) catalog.ViewOp {
		v := rename
		set(&v)
		return v
	}
	for name, c := range map[string]struct {
		op            catalog.ViewOp
		place, target string
		made          string
		looked        string
		want          bool
	}{
		"moved back against it":          {op: rename, place: "B/f", target: "A/f", want: true},
		"the folder itself":              {op: rename, place: "B", target: "A", want: true},
		"another disk looked at":         {op: rename, place: "B/f", target: "A/f", looked: "t2", want: true},
		"moved elsewhere":                {op: rename, place: "B/f", target: "C/f"},
		"from elsewhere":                 {op: rename, place: "C/f", target: "A/f"},
		"its disk looked at":             {op: rename, place: "B/f", target: "A/f", looked: "t3"},
		"its disk failed":                {op: with(func(v *catalog.ViewOp) { v.Disk = "t4" }), place: "B/f", target: "A/f"},
		"its disk taken out":             {op: with(func(v *catalog.ViewOp) { v.Disk = "t5" }), place: "B/f", target: "A/f"},
		"made again on this disk":        {op: rename, place: "B/f", target: "A/f", made: "t1"},
		"made again on another disk":     {op: rename, place: "B/f", target: "A/f", made: "t2", want: true},
		"a rename planned":               {op: with(func(v *catalog.ViewOp) { v.State = catalog.OpPlanned }), place: "B/f", target: "A/f"},
		"a file's rename":                {op: with(func(v *catalog.ViewOp) { v.Folder = false }), place: "B/f", target: "A/f"},
		"another kind of operation":      {op: with(func(v *catalog.ViewOp) { v.Kind = catalog.ViewRmdir }), place: "B/f", target: "A/f"},
		"a name that begins the same":    {op: rename, place: "Bc/f", target: "A/f"},
		"a target that begins the same ": {op: rename, place: "B/f", target: "Ab/f"},
	} {
		p := &pass{config: &config.Config{Disks: []config.Disk{{ID: "t1"}, {ID: "t2"}, {ID: "t3"}, {ID: "t4", State: config.DiskFailed}}},
			viewOps: []catalog.ViewOp{c.op}, walked: map[string]bool{"t1": true, c.looked: true}, made: map[int64]map[string]bool{1: {c.made: true}}}
		if got := p.awayKeeps("t1", c.place, c.target); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestACopyOnlyFollowsToItsFilesNameOrWhereTheViewTookIt(t *testing.T) {
	rename := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Path: "a", Path2: "b", State: catalog.OpDone, Disk: "t1"}
	gone := catalog.ViewOp{ID: 2, Kind: catalog.ViewUnlink, Path: "b", State: catalog.OpDone, Disk: "t2", FileKey: "7", OpID: 1, OpKind: catalog.OpTrash, OpDisk: "t2"}
	for name, c := range map[string]struct {
		ops         []catalog.ViewOp
		target      string
		throughView bool
		want        bool
	}{
		"its file's name":                               {nil, "a", false, true},
		"another name":                                  {nil, "b", true, false},
		"where the view took it":                        {[]catalog.ViewOp{rename}, "b", true, true},
		"there, the deletion a user's own":              {[]catalog.ViewOp{rename}, "b", false, false},
		"there, the view having deleted its file":       {[]catalog.ViewOp{rename, gone}, "b", false, true},
		"elsewhere, the view having deleted its file":   {[]catalog.ViewOp{rename, gone}, "c", false, false},
		"where the view took it to on another disk yet": {[]catalog.ViewOp{{ID: 1, Kind: catalog.ViewRename, Path: "a", Path2: "b", State: catalog.OpDone, Disk: "t2"}}, "b", true, false},
	} {
		f := &catalog.FileRow{ID: 1, Path: "a", Copies: []catalog.CopyRow{{Disk: "t1"}}}
		p := &pass{viewOps: c.ops}
		if got := p.onlyFollowed(f, &f.Copies[0], c.target, c.throughView); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestWhatTheViewMadeWithNoRowIsLookedAtAgain(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "Films/k", "a film")
	b.scan(true)
	b.write("t1", "Films/new", "made")
	b.write("t2", "Films/there", "made")
	b.mkdir("t1", "Films/dir")
	for name, c := range map[string]struct {
		kind, disk, from, to, state string
		folder, still               bool
		want                        []string
	}{
		"made":                        {kind: "create", disk: "t1", from: "Films/new", state: "done", want: []string{"Films/new"}},
		"renamed there":               {kind: "rename", disk: "t1", from: "Films/tmp", to: "Films/new", state: "done", want: []string{"Films/new"}},
		"renamed from there":          {kind: "rename", disk: "t1", from: "Films/new", to: "Films/tmp", state: "done"},
		"a pass that moved nothing":   {kind: "create", disk: "t1", from: "Films/new", state: "done", still: true},
		"made on another disk":        {kind: "create", disk: "t2", from: "Films/new", state: "done"},
		"there on another disk":       {kind: "create", disk: "t2", from: "Films/there", state: "done"},
		"under way":                   {kind: "create", disk: "t1", from: "Films/new", state: "planned"},
		"a folder's rename":           {kind: "rename", disk: "t1", from: "Films/tmp", to: "Films/new", state: "done", folder: true},
		"written":                     {kind: "write", disk: "t1", from: "Films/new", state: "done"},
		"a name a row of it holds":    {kind: "create", disk: "t1", from: "Films/k", state: "done"},
		"a folder at the name since":  {kind: "create", disk: "t1", from: "Films/dir", state: "done"},
		"nothing at the name anymore": {kind: "create", disk: "t1", from: "Films/none", state: "done"},
	} {
		b.exec("DELETE FROM view_ops")
		for range 2 {
			b.exec("INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, file_key, state, at_ns) VALUES (?, ?, CAST(? AS BLOB), CAST(NULLIF(?, '') AS BLOB), ?, '7', ?, 5)", c.kind, c.disk, c.from, c.to, c.folder, c.state)
		}
		p := newPass(b.db, b.config, b, true, nil, nil)
		session, err := trash.Open(t.Context(), b.db, b.config, b, true)
		if err != nil {
			t.Fatal(err)
		}
		p.session, p.moved, p.walked = session, !c.still, map[string]bool{"t1": true, "t2": true}
		names, err := p.madeWithNoRow(t.Context(), "t1")
		session.Close()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, n := range names {
			got = append(got, n.Path)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestACopyBehindLeavesItsDiskOnlyWhenReplacedOrOverwritten(t *testing.T) {
	for name, c := range map[string]struct {
		seen watch.CopySeen
		kind fsx.Kind
		want int
	}{
		"overwritten":                     {watch.CopySeen{Verdict: solver.VerdictGone, Overwritten: true}, fsx.KindFile, 0},
		"gone, by no other file's move":   {watch.CopySeen{Verdict: solver.VerdictGone}, fsx.KindFile, 1},
		"replaced by a folder":            {watch.CopySeen{Verdict: solver.VerdictReplaced}, fsx.KindDir, 0},
		"replaced by a folder, gone now":  {watch.CopySeen{Verdict: solver.VerdictReplaced}, fsx.KindFile, 1},
		"replaced by a file":              {watch.CopySeen{Verdict: solver.VerdictReplaced, Regular: true}, fsx.KindDir, 1},
		"there":                           {watch.CopySeen{Verdict: solver.VerdictThere, Overwritten: true}, fsx.KindFile, 1},
		"moved, a folder at its old name": {watch.CopySeen{Verdict: solver.VerdictMoved}, fsx.KindDir, 1},
	} {
		b := newBench(t, "t1", "t2")
		b.write("t1", "x", "a film")
		b.write("t2", "x", "a film")
		b.scan(true)
		b.exec("UPDATE copies SET old_lpath = x'77' WHERE disk_id = 't2'")
		p := newPass(b.db, b.config, b, true, nil, nil)
		session, err := trash.Open(t.Context(), b.db, b.config, b, true)
		if err != nil {
			t.Fatal(err)
		}
		p.session = session
		c.seen.FileID = int64(b.count("SELECT id FROM files"))
		p.seen["t2"] = []watch.CopySeen{c.seen}
		err = p.forgetReplaced(t.Context(), "t2", &catalog.RenameRow{FileID: c.seen.FileID, Place: "w", Target: "x"}, &fsx.Stat{Kind: c.kind})
		session.Close()
		if err != nil {
			t.Fatal(err)
		}
		if n := b.count("SELECT COUNT(*) FROM copies WHERE disk_id = 't2'"); n != c.want {
			t.Errorf("%s: %d rows of t2, want %d", name, n, c.want)
		}
	}
}

func TestAFolderRenameLostWithItsDiskCarriesTheCopiesItBroughtAlone(t *testing.T) {
	rename := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Folder: true, Path: "A", Path2: "B", State: catalog.OpDone, Disk: "t3"}
	brought, elsewhere := "B/f", "C/f"
	copyOn := func(disk string, set func(*catalog.CopyRow)) catalog.CopyRow {
		c := catalog.CopyRow{Disk: disk, State: string(solver.CopyOK), OldPath: &brought}
		if set != nil {
			set(&c)
		}
		return c
	}
	gone := func(c *catalog.CopyRow) { c.GoneNS = sql.NullInt64{Int64: 9, Valid: true} }
	atItsName := func(c *catalog.CopyRow) { c.OldPath = nil }
	for name, c := range map[string]struct {
		op     func(*catalog.ViewOp)
		more   []catalog.ViewOp
		path   string
		copies []catalog.CopyRow
		seen   map[string]solver.CopyVerdict
		want   []string
	}{
		"brought to the new name":               {copies: []catalog.CopyRow{copyOn("t1", nil), copyOn("t2", atItsName)}, want: []string{"t1"}},
		"brought on both disks":                 {copies: []catalog.CopyRow{copyOn("t1", nil), copyOn("t2", nil)}, want: []string{"t1", "t2"}},
		"a copy a user moved":                   {copies: []catalog.CopyRow{copyOn("t1", nil), copyOn("t2", atItsName)}, seen: map[string]solver.CopyVerdict{"t2": solver.VerdictMoved}},
		"a copy gone before":                    {copies: []catalog.CopyRow{copyOn("t1", nil), copyOn("t2", gone)}},
		"a copy gone before, on the disk lost":  {copies: []catalog.CopyRow{copyOn("t1", nil), copyOn("t3", gone)}, want: []string{"t1"}},
		"a copy no longer there":                {copies: []catalog.CopyRow{copyOn("t1", nil), copyOn("t2", nil)}, seen: map[string]solver.CopyVerdict{"t1": solver.VerdictGone}, want: []string{"t2"}},
		"a copy behind at another name":         {copies: []catalog.CopyRow{copyOn("t1", func(c *catalog.CopyRow) { c.OldPath = &elsewhere })}},
		"a copy not made yet":                   {copies: []catalog.CopyRow{copyOn("t1", func(c *catalog.CopyRow) { c.State = string(solver.CopyPending) })}},
		"a file outside the folder":             {path: "D/f", copies: []catalog.CopyRow{copyOn("t1", nil)}},
		"one the view renamed there":            {path: "D/f", more: []catalog.ViewOp{{ID: 2, Kind: catalog.ViewRename, Path: "D/f", Path2: "B/f", State: catalog.OpDone, Disk: "t1"}}, copies: []catalog.CopyRow{copyOn("t1", nil)}},
		"a rename not made":                     {op: func(v *catalog.ViewOp) { v.State = catalog.OpPlanned }, copies: []catalog.CopyRow{copyOn("t1", nil)}},
		"a rename on a disk read again":         {op: func(v *catalog.ViewOp) { v.Disk = "t2" }, copies: []catalog.CopyRow{copyOn("t1", nil)}},
		"a disk of the pool this pass left out": {op: func(v *catalog.ViewOp) { v.Disk = "t4" }, copies: []catalog.CopyRow{copyOn("t1", nil)}},
	} {
		v := rename
		if c.op != nil {
			c.op(&v)
		}
		p := &pass{config: &config.Config{Disks: []config.Disk{{ID: "t1"}, {ID: "t2"}, {ID: "t3", State: config.DiskFailed}, {ID: "t4"}}},
			viewOps: append([]catalog.ViewOp{v}, c.more...), walked: map[string]bool{"t1": true, "t2": true}, seen: map[string][]watch.CopySeen{}, brought: map[broughtKey]string{}}
		for disk, verdict := range c.seen {
			p.seen[disk] = []watch.CopySeen{{FileID: 1, Verdict: verdict}}
		}
		f := &catalog.FileRow{ID: 1, Path: "A/f", Copies: c.copies}
		if c.path != "" {
			f.Path = c.path
		}
		carried := p.markCarried(f)
		var got []string
		for _, disk := range []string{"t1", "t2", "t3"} {
			if to, ok := p.brought[broughtKey{1, disk}]; ok && to == brought {
				got = append(got, disk)
			}
		}
		if carried != (len(c.want) > 0) || !slices.Equal(got, c.want) || len(p.brought) != len(got) {
			t.Errorf("%s: carried %v, brought %v, want %v", name, carried, p.brought, c.want)
		}
	}
}

func TestADeletionQueuedFollowsItsCopyFoundElsewhereAlone(t *testing.T) {
	for name, c := range map[string]struct {
		target string
		view   []catalog.ViewOp
		placed bool
	}{
		"at its file's name":     {target: "x"},
		"where the view took it": {"y", []catalog.ViewOp{{ID: 1, Kind: catalog.ViewRename, Path: "x", Path2: "y", State: catalog.OpDone, Disk: "t2"}}, true},
		"where a user moved it":  {target: "y"},
	} {
		b := newBench(t, "t1", "t2")
		b.write("t1", "x", "a film")
		b.write("t2", "x", "a film")
		b.scan(true)
		id := int64(b.count("SELECT id FROM files"))
		b.exec("UPDATE copies SET old_lpath = x'77' WHERE disk_id = 't2'")
		b.exec(`INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state, reason, payload) VALUES ('trash', ?, 't1', 't2', 'queued', 'deleted', '{"through_view":true}')`, id)
		p := newPass(b.db, b.config, b, true, nil, nil)
		p.viewOps = c.view
		p.seen["t2"] = []watch.CopySeen{{FileID: id, Verdict: solver.VerdictMoved, Target: c.target}}
		if err := p.placeLeaving(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, placed := p.placed[broughtKey{id, "t2"}]; placed != c.placed || len(p.seen["t2"]) != map[bool]int{false: 1, true: 0}[c.placed] {
			t.Errorf("%s: placed %v, %d copies left to the decisions, want placed %v", name, placed, len(p.seen["t2"]), c.placed)
		}
	}
}

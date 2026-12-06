package jobs

import (
	"slices"
	"strconv"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/watch"
)

// backRename is the view's rename of Shows/D to Shows/E, made on t1, its journal keying t1 and t2, and naming t3 a holder
// it keyed none on (carriedBack).
func backRename(id int64, state string) catalog.ViewOp {
	return catalog.ViewOp{ID: id, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
		FileKey: "7", State: state, Holders: []string{"t1", "t2", "t3"}, HolderKeys: map[string]string{"t1": "7", "t2": "8"}}
}

// Which holders a user's rename back of Shows/E to Shows/D, found on a disk, carries the view's rename of Shows/D to
// Shows/E back to: each other holder the journal keyed with a folder's job, queued when the pass began, from that
// rename's old name to the end of its chain, the move's new and old names (specs.md §15.12; conformance/models/README.md,
// flaw 50, the maintainer's remedy of 2026-12-06, "back-carried"; CarriedBackOn in ViewNames.tla).
func TestWhichHoldersAUserRenameBackCarriesTheViewsRenameBackTo(t *testing.T) {
	back := watch.FolderMove{From: "Shows/E", To: "Shows/D"}
	job := func(from, to string) []catalog.FolderJob { return []catalog.FolderJob{{From: from, To: to}} }
	done := []catalog.ViewOp{backRename(1, catalog.OpDone)}
	on := backRename(2, catalog.OpDone)
	on.Path, on.Path2 = "Shows/E", "Shows/G"
	unkeyed := backRename(1, catalog.OpDone)
	unkeyed.HolderKeys = nil
	for _, tc := range []struct {
		name string
		ops  []catalog.ViewOp
		jobs map[string][]catalog.FolderJob
		disk string
		move watch.FolderMove
		want []string
	}{
		{"t2's job from the old name to the new", done, map[string][]catalog.FolderJob{"t2": job("Shows/D", "Shows/E")}, "t1", back, []string{"t2"}},
		{"no job", done, nil, "t1", back, nil},
		{"a job to another name", done, map[string][]catalog.FolderJob{"t2": job("Shows/D", "Shows/F")}, "t1", back, nil},
		{"a job from another name", done, map[string][]catalog.FolderJob{"t2": job("Shows/C", "Shows/E")}, "t1", back, nil},
		{"a job below the folder", done, map[string][]catalog.FolderJob{"t2": job("Shows/D/s", "Shows/E/s")}, "t1", back, nil},
		{"a move elsewhere", done, map[string][]catalog.FolderJob{"t2": job("Shows/D", "Shows/E")}, "t1",
			watch.FolderMove{From: "Shows/E", To: "Shows/F"}, nil},
		{"a move from elsewhere", done, map[string][]catalog.FolderJob{"t2": job("Shows/D", "Shows/E")}, "t1",
			watch.FolderMove{From: "Shows/F", To: "Shows/D"}, nil},
		{"the view's rename planned still", []catalog.ViewOp{backRename(1, catalog.OpPlanned)},
			map[string][]catalog.FolderJob{"t2": job("Shows/D", "Shows/E")}, "t1", back, nil},
		{"a file's rename", func() []catalog.ViewOp {
			v := backRename(1, catalog.OpDone)
			v.Folder = false
			return []catalog.ViewOp{v}
		}(), map[string][]catalog.FolderJob{"t2": job("Shows/D", "Shows/E")}, "t1", back, nil},
		{"a holder the journal never keyed", done, map[string][]catalog.FolderJob{"t3": job("Shows/D", "Shows/E")}, "t1", back, nil},
		{"the disk that found the move", done, map[string][]catalog.FolderJob{"t1": job("Shows/D", "Shows/E")}, "t1", back, nil},
		{"the journal's disk and t2, from another disk", done, map[string][]catalog.FolderJob{
			"t1": job("Shows/D", "Shows/E"), "t2": job("Shows/D", "Shows/E")}, "t3", back, []string{"t1", "t2"}},
		// A rename journaled before migration 0029 keys no holder: its own disk alone, by the inode it names.
		{"the journal's disk keyed by its file key alone", []catalog.ViewOp{unkeyed}, map[string][]catalog.FolderJob{
			"t1": job("Shows/D", "Shows/E"), "t2": job("Shows/D", "Shows/E")}, "t3", back, []string{"t1"}},
		// And with no inode named either, none.
		{"no holder keyed, nor the inode named", func() []catalog.ViewOp {
			v := unkeyed
			v.FileKey = ""
			return []catalog.ViewOp{v}
		}(), map[string][]catalog.FolderJob{"t1": job("Shows/D", "Shows/E"), "t2": job("Shows/D", "Shows/E")}, "t3", back, nil},
		{"a chain carried on to Shows/G, a move from its first name", append(slices.Clone(done), on),
			map[string][]catalog.FolderJob{"t2": job("Shows/D", "Shows/E")}, "t1", back, nil},
		{"a chain carried on to Shows/G, a move from its end", append(slices.Clone(done), on),
			map[string][]catalog.FolderJob{"t2": job("Shows/D", "Shows/G")}, "t1", watch.FolderMove{From: "Shows/G", To: "Shows/D"},
			[]string{"t2"}},
		{"a chain broken by a folder removed at its end", append(slices.Clone(done),
			catalog.ViewOp{ID: 2, Kind: catalog.ViewRmdir, Disk: "t1", Path: "Shows/E", Folder: true, State: catalog.OpDone}),
			map[string][]catalog.FolderJob{"t2": job("Shows/D", "Shows/E")}, "t1", back, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &pass{viewOps: tc.ops, backJobs: tc.jobs}
			if got := p.carriedBack(tc.disk, tc.move); !slices.Equal(got, tc.want) {
				t.Errorf("carried back to %v, want %v", got, tc.want)
			}
		})
	}
}

// What a folder's job queued for a disk, Shows/E to Shows/D, takes back of a rename found there: a folder's, or a copy's
// moved with it, from at or below the job's new name to at or below its old name (takesBack; flaw 50, the maintainer's
// remedy of 2026-12-06, "back-carried"; JobBack in ViewNames.tla). One that carries out a rename of the view of its
// own, done and not taken in, from its old name to its new one, takes nothing back; one under way, or a later rename
// back of the view, does not make it its own.
func TestWhatAFolderJobQueuedForADiskTakesBack(t *testing.T) {
	p := &pass{}
	takesBack := p.takesBack
	jobs := []catalog.FolderJob{{From: "Shows/E", To: "Shows/D"}}
	for _, tc := range []struct {
		place, target string
		want          bool
	}{
		{"Shows/D", "Shows/E", true},
		{"Shows/D/e1.mkv", "Shows/E/e1.mkv", true},
		{"Shows/E", "Shows/D", false},
		{"Shows/D", "Shows/F", false},
		{"Shows/C", "Shows/E", false},
		{"Shows/DD/e1.mkv", "Shows/E/e1.mkv", false},
	} {
		if got := takesBack(jobs, tc.place, tc.target); got != tc.want {
			t.Errorf("a rename from %s to %s taken back: %v, want %v", tc.place, tc.target, got, tc.want)
		}
	}
	if takesBack(nil, "Shows/D", "Shows/E") {
		t.Error("no job takes a rename back")
	}
	for _, tc := range []struct {
		op   catalog.ViewOp
		want bool
	}{
		{catalog.ViewOp{Kind: catalog.ViewRename, Folder: true, Path: "Shows/E", Path2: "Shows/D", State: catalog.OpDone}, false},
		{catalog.ViewOp{Kind: catalog.ViewRename, Path: "Shows/E", Path2: "Shows/D", State: catalog.OpDone}, false},
		{catalog.ViewOp{Kind: catalog.ViewRename, Folder: true, Path: "Shows/E", Path2: "Shows/D", State: catalog.OpPlanned}, true},
		{catalog.ViewOp{Kind: catalog.ViewRename, Folder: true, Path: "Shows/D", Path2: "Shows/E", State: catalog.OpDone}, true},
		{catalog.ViewOp{Kind: catalog.ViewRename, Folder: true, Path: "Shows/E", Path2: "Shows/F", State: catalog.OpDone}, true},
		{catalog.ViewOp{Kind: catalog.ViewRename, Folder: true, Path: "Shows/C", Path2: "Shows/D", State: catalog.OpDone}, true},
		{catalog.ViewOp{Kind: catalog.ViewMkdir, Folder: true, Path: "Shows/E", Path2: "Shows/D", State: catalog.OpDone}, true},
	} {
		p := &pass{viewOps: []catalog.ViewOp{tc.op}}
		if got := p.takesBack(jobs, "Shows/D", "Shows/E"); got != tc.want {
			t.Errorf("with %+v, the job takes the rename back: %v, want %v", tc.op, got, tc.want)
		}
	}
}

// A folder found renamed on a disk waits for a folder's job of that disk that takes it back, queued when the pass began
// or since, which renames it back where the catalog holds it; one that takes it elsewhere holds nothing (decideFolder,
// takesBack; flaw 50, the maintainer's remedy of 2026-12-06, "back-carried"; JobBack in FMoves, ViewNames.tla).
func TestAFolderFoundRenamedWaitsForAJobOfItsDiskTakingItBack(t *testing.T) {
	for _, tc := range []struct {
		name, payload string
		waits         bool
	}{
		{"a job from Shows/E to Shows/D", `{"from_b64":"U2hvd3MvRQ==","to_b64":"U2hvd3MvRA=="}`, true},
		{"a job from Shows/E to Shows/F", `{"from_b64":"U2hvd3MvRQ==","to_b64":"U2hvd3MvRg=="}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			b.write("t1", "Shows/D/e1.mkv", "the episode")
			b.scan(true)
			b.exec("INSERT INTO jobs(kind, src_disk, dst_disk, payload, state) VALUES ('rename', 't1', 't2', ?, 'queued')", tc.payload)
			p := unitPass(t, b, nil)
			if err := p.decideFolder(t.Context(), "t2", watch.FolderMove{From: "Shows/D", To: "Shows/E"}, nil); err != nil {
				t.Fatal(err)
			}
			if got := slices.Contains(p.waited["t2"], "Shows/D"); got != tc.waits {
				t.Errorf("t2's folder found renamed from Shows/D to Shows/E waits: %v, want %v", got, tc.waits)
			}
		})
	}
}

// A copy found moved waits for a folder's job of its disk, queued when the pass began, that takes it back: it is not
// due, and the solver decides nothing of it (propFile, takesBack; flaw 50, the maintainer's remedy of 2026-12-06,
// "back-carried"; JobBack in WalkFile, ViewNames.tla). A job of another disk holds nothing.
func TestACopyFoundMovedWaitsForAJobOfItsDiskTakingItBack(t *testing.T) {
	b := newBench(t, "t1", "t2")
	p := unitPass(t, b, nil)
	p.apply = false // a dry run, where a copy found moved is due at once
	f := catalog.FileRow{ID: 1, Path: "Shows/D/e1.mkv", Copies: []catalog.CopyRow{{Disk: "t2", State: string(solver.CopyOK)}}}
	p.seen["t2"] = []watch.CopySeen{{FileID: 1, Verdict: solver.VerdictMoved, Target: "Shows/E/e1.mkv"}}
	back := []catalog.FolderJob{{From: "Shows/E", To: "Shows/D"}}
	for _, tc := range []struct {
		name string
		jobs map[string][]catalog.FolderJob
		due  bool
	}{
		{"no job", nil, true},
		{"t2's job taking it back", map[string][]catalog.FolderJob{"t2": back}, false},
		{"t1's job", map[string][]catalog.FolderJob{"t1": back}, true},
		{"t2's job taking it elsewhere", map[string][]catalog.FolderJob{"t2": {{From: "Shows/E", To: "Shows/F"}}}, true},
	} {
		p.backJobs = tc.jobs
		got := p.propFile(&f, "", nil)
		if len(got.Copies) != 1 || got.Copies[0].Verdict != solver.VerdictMoved || got.Copies[0].Due != tc.due {
			t.Errorf("%s: the copy found moved: %+v, want due %v", tc.name, got.Copies, tc.due)
		}
	}
}

// A folder's job carries a folder's rename of the view back only while a user's rename back of that folder stands on
// another holder, which the pass walked or spared: one that holds at the rename's old name the folder that rename keyed
// it with (catalog.ViewHold.Back; flaw 50, the maintainer's remedy of 2026-12-06, "back-carried", a part the build
// needed, found by TLC on 2026-12-06 in ViewNamesMadePast). The view renamed Shows/D to Shows/E on t1 and t2, keying
// each with the folder it holds at Shows/E. A job of t2 from Shows/E to Shows/D, queued, carries that rename back, and
// renames t2's folder, once a user renamed t1's folder back to Shows/D directly; while t1's folder stands at Shows/E,
// where the view put it, or t1 holds at Shows/D another folder, a user's, or a file whose inode the journal keyed for
// t1, as a recycled inode would be, or the pass looked at no t1, nothing is carried back: the view's rename holds the job, which goes, and t2's folder stays where the view put it. Before, a
// job queued before that rename, as one a pass queued for t2 from Shows/E to Shows/D ahead of a rename of the view
// back to Shows/E made on every holder, read it as carried back, and took t2's folder away from where the view put it.
// Made for a chain, the job carries nothing back either.
func TestAFolderJobCarriesTheViewsRenameBackOnlyWhileAUserRenameBackStands(t *testing.T) {
	for _, tc := range []struct {
		name  string
		chain bool
		// t1 is what is of t1: "back", its folder renamed back to Shows/D by a user; "stands", its folder at Shows/E;
		// "made", its folder at Shows/E and a user's at Shows/D; "file", its folder at Shows/E and a file at Shows/D,
		// whose inode the journal keyed for t1; "unlooked", renamed back, the pass looking at no t1.
		t1    string
		moved bool
	}{
		{"queued, t1's renamed back", false, "back", true},
		{"queued, t1's where the view put it", false, "stands", false},
		{"queued, another folder at t1's old name", false, "made", false},
		{"queued, a file keyed at t1's old name", false, "file", false},
		{"queued, t1 not looked at", false, "unlooked", false},
		{"made for a chain", true, "back", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/D/e1.mkv", "the episode")
			}
			b.scan(true)
			for _, id := range []string{"t1", "t2"} {
				b.rename(id, "Shows/D", "Shows/E")
			}
			key := func(id string) string { return strconv.FormatUint(b.inodeOf(id, "Shows/E"), 10) }
			b.exec("INSERT INTO view_ops(id, kind, disk_id, lpath, lpath2, folder, file_key, state, at_ns) VALUES (1, 'rename', 't1', CAST('Shows/D' AS BLOB), CAST('Shows/E' AS BLOB), 1, ?, 'done', ?)",
				key("t1"), b.now)
			for _, id := range []string{"t1", "t2"} {
				b.exec("INSERT INTO view_holders(view_op_id, disk_id, folder_key) VALUES (1, ?, ?)", id, key(id))
			}
			switch tc.t1 {
			case "back", "unlooked":
				b.rename("t1", "Shows/E", "Shows/D")
			case "made":
				b.mkdir("t1", "Shows/D")
			case "file":
				b.write("t1", "Shows/D", "a file")
				b.exec("UPDATE view_holders SET folder_key = ? WHERE view_op_id = 1 AND disk_id = 't1'",
					strconv.FormatUint(b.inodeOf("t1", "Shows/D"), 10))
			}
			p := unitPass(t, b, nil)
			if tc.t1 == "unlooked" {
				delete(p.walked, "t1")
			}
			handle, err := p.session.Handle(t.Context(), "t2")
			if err != nil || handle == nil {
				t.Fatalf("t2's handle: %v", err)
			}
			at := slices.IndexFunc(b.config.Disks, func(d config.Disk) bool { return d.ID == "t2" })
			job := catalog.FolderJob{From: "Shows/E", To: "Shows/D", Chain: tc.chain}
			if err := p.runFolderJob(t.Context(), &b.config.Disks[at], handle, &job); err != nil {
				t.Fatal(err)
			}
			if got := b.exists("t2", "media/Shows/D"); got != tc.moved || b.exists("t2", "media/Shows/E") == tc.moved {
				t.Errorf("t2's folder renamed to Shows/D: %v, want %v", got, tc.moved)
			}
		})
	}
}

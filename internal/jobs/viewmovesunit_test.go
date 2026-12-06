package jobs

import (
	"slices"
	"strconv"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/watch"
)

// Which folder's rename of the view a pass reads as missed by another disk, and follows there (viewFolderMoves;
// specs.md §21.2; observation 5, the maintainer's choice of 2026-11-24): the view renamed Shows/D to Shows/E on t1,
// whose catalog followed it, t2 still holding Shows/D. Not while a folder this pass found renamed on t1 touches either
// name, nor while t1's catalog holds a folder at the old name too; and a rename of another folder before it in the
// journal that its catalog never followed holds nothing back. Nor, standing, while a folder's job of t1 takes it back.
func TestWhichRenameOfTheViewAPassFollows(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(b *bench, p *pass)
		other bool // a rename of the view of Movies/A to Movies/B on t1 first, which t1's catalog never followed
		want  bool
		// stands says that the rename stands on t1 (keptOps), which a disk that missed it follows (backRenamesOn).
		stands bool
	}{
		{"missed by t2", func(*bench, *pass) {}, false, true, true},
		{"a folder found moved below the new name on t1", func(_ *bench, p *pass) {
			p.moves["t1"] = []watch.FolderMove{{From: "Shows/E/x", To: "Other/x"}}
		}, false, false, true},
		{"t1's catalog holding a folder at the old name too", func(b *bench, _ *pass) {
			b.exec("INSERT INTO entries(lpath, disk_id, kind, created_by, file_key) VALUES (CAST('Shows/D' AS BLOB), 't1', 'dir', 'user', '3')")
		}, false, false, true},
		{"another folder's rename first, its catalog not following", func(*bench, *pass) {}, true, true, true},
		// Nor does it stand while a folder's job of t1, queued when the pass began, takes it back (takesBack; flaw 50,
		// the maintainer's remedy of 2026-12-06, "back-carried"; StandsV in ViewNames.tla): one of t2 does not.
		{"a folder's job of t1 taking it back", func(_ *bench, p *pass) {
			p.backJobs = map[string][]catalog.FolderJob{"t1": {{From: "Shows/E", To: "Shows/D"}}}
		}, false, false, false},
		{"a folder's job of t2 taking it back", func(_ *bench, p *pass) {
			p.backJobs = map[string][]catalog.FolderJob{"t2": {{From: "Shows/E", To: "Shows/D"}}}
		}, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/D/e1.mkv", "the episode")
				b.write(id, "Movies/A/m.mkv", "the film")
			}
			b.scan(true)
			b.rename("t1", "Shows/D", "Shows/E")
			b.exec("UPDATE entries SET lpath = CAST('Shows/E' AS BLOB) WHERE disk_id = 't1' AND lpath = CAST('Shows/D' AS BLOB)")
			key := func(id, path string) string { return strconv.FormatUint(b.inode(id, path), 10) }
			v := catalog.ViewOp{ID: 2, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
				FileKey: key("t1", "Shows/E"), State: catalog.OpDone, Holders: []string{"t1", "t2"},
				HolderKeys: map[string]string{"t1": key("t1", "Shows/E"), "t2": key("t2", "Shows/D")}}
			p := unitPass(t, b, nil)
			p.viewOps = []catalog.ViewOp{v}
			if tc.other {
				b.rename("t1", "Movies/A", "Movies/B")
				p.viewOps = []catalog.ViewOp{{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Movies/A", Path2: "Movies/B", Folder: true,
					FileKey: key("t1", "Movies/B"), State: catalog.OpDone, Holders: []string{"t1", "t2"},
					HolderKeys: map[string]string{"t1": key("t1", "Movies/B"), "t2": key("t2", "Movies/A")}}, v}
			}
			tc.setup(b, p)
			if err := p.viewFolderMoves(t.Context()); err != nil {
				t.Fatal(err)
			}
			to, got := p.viewMoves[folderKey{"t1", "Shows/D"}]
			if got != tc.want || got && to != "Shows/E" {
				t.Errorf("followed: %v to %q, want %v", got, to, tc.want)
			}
			if _, other := p.viewMoves[folderKey{"t1", "Movies/A"}]; other {
				t.Error("Movies/A followed, which t1's catalog never did")
			}
			if stands := slices.ContainsFunc(p.keptOps, func(s standing) bool { return s.op.ID == v.ID }); stands != tc.stands {
				t.Errorf("the view's rename stands: %v, want %v", stands, tc.stands)
			}
		})
	}
}

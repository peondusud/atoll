package jobs

import (
	"slices"
	"strconv"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/watch"
)

// Which copy went with t1's folder past where the view's rename of Shows/D to Shows/E left it, renamed by a user from
// Shows/E to Shows/G (pastCopy; specs.md §21.2; observation 1 of 2026-12-05, "follow t1's direct rename"): one whose
// place is below the folder the walk found renamed, at the same place below the new name; not one whose place is still
// at the old name, though the view presents it at the end, nor a copy of another folder.
func TestWhichCopyWentPastTheView(t *testing.T) {
	v := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
		State: catalog.OpDone, Holders: []string{"t1", "t2"}}
	p := &pass{viewOps: []catalog.ViewOp{v}, moves: map[string][]watch.FolderMove{"t1": {{From: "Shows/E", To: "Shows/G"}}}}
	p.past = map[folderKey]pastMove{{"t1", "Shows/E"}: {op: &p.viewOps[0], chain: catalog.ViewChainOf(p.viewOps, &p.viewOps[0])}}
	for _, tc := range []struct {
		name, path, place, target string
		want                      bool
	}{
		{"below the folder found renamed", "Shows/E/e1.mkv", "", "Shows/G/e1.mkv", true},
		{"still at the old name", "Shows/E/e1.mkv", "Shows/D/e1.mkv", "Shows/G/e1.mkv", false},
		{"of another folder", "a.mkv", "", "Shows/G/a.mkv", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := catalog.FileRow{Path: tc.path}
			c := catalog.CopyRow{Disk: "t1"}
			if tc.place != "" {
				c.OldPath = &tc.place
			}
			if got := p.pastCopy(&f, &c, tc.target); got != tc.want {
				t.Errorf("past: %v, want %v", got, tc.want)
			}
		})
	}
}

// Whether the catalog holds a file of the folder below the old name of the view's rename of Shows/D to Shows/E, made
// on t1 alone, which holds a user's folder at the old name again (filesBelow; specs.md §21.2; flaw 44's cases at the
// old name, "made-past"): a file of the folder there is the folder's still, as no operation of the view made that
// folder; the rename waits for it.
func TestAFileOfTheFolderBelowAUsersFolderAtTheOldNameHoldsTheRename(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Other/k.mkv", "k")
	b.scan(true)
	b.rename("t1", "Shows/D", "Shows/E")
	b.mkdir("t1", "Shows/D")
	key := strconv.FormatUint(b.inode("t1", "Shows/E"), 10)
	v := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
		FileKey: key, State: catalog.OpDone, Holders: []string{"t1"}, HolderKeys: map[string]string{"t1": key}}
	p := unitPass(t, b, nil)
	p.viewOps, p.viewNow, p.viewNext = []catalog.ViewOp{v}, []catalog.ViewOp{v}, 100
	p.made = map[int64]map[string]bool{1: {"t1": true}}
	below, err := p.filesBelow(t.Context(), &p.viewNow[0])
	if err != nil {
		t.Fatal(err)
	}
	if !below {
		t.Error("e1.mkv, below the old name in the catalog, holds nothing")
	}
}

// Every folder's rename of the view a disk may have missed is held (missedViewOps; specs.md §21.2), one after another
// that t2 missed: Movies/A's, which t3, not walked, held.
func TestEveryRenameADiskMayHaveMissedIsHeld(t *testing.T) {
	b := newBench(t, "t1", "t2", "t3")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/e1.mkv", "the episode")
	}
	for _, id := range []string{"t1", "t3"} {
		b.write(id, "Movies/A/m.mkv", "the film")
	}
	b.scan(true)
	b.rename("t1", "Shows/D", "Shows/E")
	b.rename("t1", "Movies/A", "Movies/B")
	key := func(id, path string) string { return strconv.FormatUint(b.inode(id, path), 10) }
	open := []catalog.ViewOp{
		{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: key("t1", "Shows/E"),
			State: catalog.OpDone, Holders: []string{"t1", "t2"}},
		{ID: 2, Kind: catalog.ViewRename, Disk: "t1", Path: "Movies/A", Path2: "Movies/B", Folder: true, FileKey: key("t1", "Movies/B"),
			State: catalog.OpDone, Holders: []string{"t1", "t3"}},
	}
	p := unitPass(t, b, nil)
	p.viewOps, p.viewNow, p.viewNext = open, open, 100
	p.made = map[int64]map[string]bool{}
	p.walked["t3"] = false
	held, _, err := p.missedViewOps(t.Context(), open)
	if err != nil {
		t.Fatal(err)
	}
	if !held[1] || !held[2] {
		t.Errorf("held: %v, want both", held)
	}
}

// The renames a disk missed that it makes (backRenamesOn; specs.md §15.12, §21.2; flaw 23): t2 missed the view's
// rename of Shows/D to Shows/E made on t1, after one the view made on t2 itself, which t2 has nothing to follow of, and
// one of Movies/A to Movies/B made on t1, whose new name t2 holds already, which it does not follow either.
func TestTheRenamesADiskMissedFollowOneItMade(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/e1.mkv", "the episode")
		b.write(id, "Movies/A/m.mkv", "the film")
	}
	b.write("t1", "Films/X/f.mkv", "a film")
	b.write("t2", "Films/X/f.mkv", "a film")
	b.write("t2", "Movies/B/n.mkv", "another film")
	b.scan(true)
	b.rename("t1", "Shows/D", "Shows/E")
	b.rename("t1", "Movies/A", "Movies/B")
	b.rename("t2", "Films/X", "Films/Y")
	own := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Disk: "t2", Path: "Films/X", Path2: "Films/Y", Folder: true,
		State: catalog.OpDone, Holders: []string{"t2"}}
	taken := catalog.ViewOp{ID: 2, Kind: catalog.ViewRename, Disk: "t1", Path: "Movies/A", Path2: "Movies/B", Folder: true,
		State: catalog.OpDone, Holders: []string{"t1", "t2"}}
	missed := catalog.ViewOp{ID: 3, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
		State: catalog.OpDone, Holders: []string{"t1", "t2"}}
	p := unitPass(t, b, nil)
	p.made = map[int64]map[string]bool{}
	for _, v := range []*catalog.ViewOp{&own, &taken, &missed} {
		p.keptOps = append(p.keptOps, standing{op: v, chain: catalog.ViewChainOf([]catalog.ViewOp{*v}, v)})
	}
	at := slices.IndexFunc(b.config.Disks, func(d config.Disk) bool { return d.ID == "t2" })
	jobs, err := p.backRenamesOn(t.Context(), &b.config.Disks[at])
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].From != "Shows/D" || jobs[0].To != "Shows/E" || !jobs[0].Chain {
		t.Errorf("renames on t2: %+v", jobs)
	}
}

// The renames a pass makes on a disk that follow folders renamed past the view's renames on another (pastRenames;
// specs.md §21.2; observation 1 of 2026-12-05, "follow t1's direct rename"): every one of them, Shows/A's after
// Shows/B's.
func TestEveryRenamePastTheViewIsMade(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/A/a.mkv", "the first")
		b.write(id, "Shows/B/b.mkv", "the second")
	}
	b.scan(true)
	p := unitPass(t, b, nil)
	key := func(path string) string { return strconv.FormatUint(b.inode("t2", path), 10) }
	p.pastRuns = map[string][]catalog.FolderJob{"t2": {
		{Src: "t1", Dst: "t2", From: "Shows/B", To: "Shows/Y", Past: true, Key: key("Shows/B")},
		{Src: "t1", Dst: "t2", From: "Shows/A", To: "Shows/X", Past: true, Key: key("Shows/A")},
	}}
	handle, err := p.session.Handle(t.Context(), "t2")
	if err != nil || handle == nil {
		t.Fatalf("t2's handle: %v", err)
	}
	at := slices.IndexFunc(b.config.Disks, func(d config.Disk) bool { return d.ID == "t2" })
	if err := p.pastRenames(t.Context(), &b.config.Disks[at], handle); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"Shows/Y/b.mkv", "Shows/X/a.mkv"} {
		if b.readMedia("t2", path) == "absent" {
			t.Errorf("%s not on t2", path)
		}
	}
}

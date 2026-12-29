package jobs

import (
	"database/sql"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/watch"
)

func TestTheNamesAreRightBelowAFolderJustRenamed(t *testing.T) {
	all := []string{"t1", "t2", "t3"}
	for name, c := range map[string]struct {
		films  map[string][]string
		acts   string
		away   string
		passes int
		want   map[string]string
	}{
		"a late copy the view took to its film's name as another film was saved over it": {
			map[string][]string{"A/g.mkv": all, "A/h.mkv": all, "A/k.mkv": all},
			"rename A C; rename C/g.mkv C/x.mkv; rename C/h.mkv C/g.mkv; save C/g.mkv t2; rename C/x.mkv C/k.mkv", "", 0,
			map[string]string{"C/g.mkv": "saved on t2", "C/h.mkv": "absent", "C/x.mkv": "absent", "C/k.mkv": "film A/g.mkv"},
		},
		"a film saved, renamed and renamed back, the disk of its save away": {
			map[string][]string{"A/g.mkv": all, "A/k.mkv": all},
			"rename A B; save B/g.mkv t2; rename B/g.mkv B/x.mkv; rename B/x.mkv B/g.mkv", "t2", 2,
			map[string]string{"B/g.mkv": "saved on t2", "B/x.mkv": "absent", "B/k.mkv": "film A/k.mkv"},
		},
		"a film saved and renamed over another, a third renamed over it, a disk away": {
			map[string][]string{"A/g.mkv": {"t1", "t3"}, "A/h.mkv": {"t2", "t3"}, "F/k.mkv": all, "F/m.mkv": all},
			"rename A B; save B/h.mkv t2; rename B/h.mkv F/k.mkv; rename B/g.mkv F/k.mkv; rename F/k.mkv F/x.mkv", "t3", 1,
			map[string]string{"B/g.mkv": "absent", "B/h.mkv": "absent", "F/k.mkv": "absent", "F/x.mkv": "film A/g.mkv"},
		},
	} {
		for _, direct := range []string{"propagate", "restore"} {
			t.Run(name+", "+direct, func(t *testing.T) {
				b := benchOnTheKernelsClock(t, direct, 1, c.films)
				b.actsOfForm(t, c.acts)
				if c.away != "" {
					b.gone = map[string]bool{b.dirs[c.away]: true}
					b.passesLater(c.passes)
					b.gone = map[string]bool{}
				}
				b.realClock()
				b.now += settleNS + 60_000_000_000
				b.asTheDaemon(t)
				for _, id := range all {
					for at, want := range c.want {
						if got := b.readMedia(id, at); got != want && got != "absent" {
							t.Errorf("%s holds %q at %s, want %q", id, got, at, want)
						}
					}
				}
				b.settledView()
			})
		}
	}
}

func TestAFilmGoesThroughEveryRenameOfItsSaveWhoseDiskIsAway(t *testing.T) {
	saved := sql.NullInt64{Int64: 1, Valid: true}
	ops := []catalog.ViewOp{
		{ID: 1, Kind: catalog.ViewReplace, Path: "x.save", Path2: "x", FileKey: "5", State: catalog.OpDone, Disk: "t1", Presented: saved},
		{ID: 2, Kind: catalog.ViewRename, Path: "x", Path2: "y", FileKey: "5", State: catalog.OpDone, Disk: "t1"},
		{ID: 3, Kind: catalog.ViewRename, Path: "y", Path2: "x", FileKey: "5", State: catalog.OpDone, Disk: "t1"},
	}
	p := &pass{viewOps: ops, savedKeys: map[string]int64{"t1\x005": 1}, away: map[int64]replacement{1: {lost: true}, 3: {lost: true}}}
	if got := p.viewPathOf(&catalog.FileRow{ID: 1, Path: "x"}); got != "x" {
		t.Errorf("the view presents the film at %s, want x", got)
	}
}

func TestTheNextPassLooksWhereTheViewSentACopyAwayAtANameAFilmCameTo(t *testing.T) {
	sent := func(id int64, disk, name, state string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: catalog.ViewReplace, Path: "from", Path2: name, State: state, Disk: disk, FileKey: "8",
			OpID: id, OpKind: catalog.OpTrash, OpDisk: disk, OpFileKey: "9"}
	}
	nothing := sent(5, "t1", "came2", catalog.OpDone)
	nothing.OpFileKey, nothing.OpID, nothing.OpKind = "", 0, ""
	p := &pass{cameTo: map[string]bool{"came": true, "came2": true, "planned": true}, viewOps: []catalog.ViewOp{
		sent(1, "t1", "came", catalog.OpDone), sent(2, "t1", "came", catalog.OpDone), sent(3, "t2", "came2", catalog.OpDone),
		sent(4, "t1", "elsewhere", catalog.OpDone), nothing, sent(6, "t1", "planned", catalog.OpPlanned),
	}}
	for disk, want := range map[string][]watch.Named{"t1": {{Path: "came", Deleted: true}}, "t2": {{Path: "came2", Deleted: true}}, "t3": nil} {
		if got := p.cameWhereTheViewActed(disk); !slices.Equal(got, want) {
			t.Errorf("%s: %+v, want %+v", disk, got, want)
		}
	}
}

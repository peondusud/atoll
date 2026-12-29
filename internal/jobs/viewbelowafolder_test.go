package jobs

import (
	"database/sql"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/watch"
)

func TestAFilmReplacedBelowAFolderJustRenamedGoesFromADiskThenAwayToo(t *testing.T) {
	all := []string{"t1", "t2", "t3"}
	for name, c := range map[string]struct {
		films map[string][]string
		acts  [][3]string
		want  map[string]string
	}{
		"replaced by another, whose save the disk away holds": {
			map[string][]string{"A/g.mkv": all, "A/h.mkv": {"t2", "t3"}, "A/k.mkv": all, "F/m.mkv": all},
			[][3]string{{"rename", "A", "C"}, {"save", "C/g.mkv", "t3"}, {"rename", "C/h.mkv", "F/h.mkv"}, {"rename", "C/g.mkv", "F/h.mkv"}},
			map[string]string{"C/g.mkv": "absent", "C/h.mkv": "absent", "F/h.mkv": "saved on t3"},
		},
		"renamed over another and saved there, on the disk away": {
			map[string][]string{"A/g.mkv": {"t2", "t3"}, "A/k.mkv": all, "F/k.mkv": all},
			[][3]string{{"rename", "A", "C"}, {"rename", "C/g.mkv", "F/k.mkv"}, {"save", "F/k.mkv", "t3"}},
			map[string]string{"C/g.mkv": "absent", "F/k.mkv": "saved on t3"},
		},
	} {
		for _, direct := range []string{"propagate", "restore"} {
			t.Run(name+", "+direct, func(t *testing.T) {
				b := benchOnTheKernelsClock(t, direct, 1, c.films)
				for _, act := range c.acts {
					pastTick()
					b.realClock()
					if act[0] == "save" {
						saveThroughView(t, b, act[2], act[1], "saved on "+act[2])
					} else if err := b.gatedView().Rename(t.Context(), act[1], act[2], false, viewer); err != nil {
						t.Fatal(err)
					}
				}
				pastTick()
				b.realClock()
				b.gone = map[string]bool{b.dirs["t3"]: true}
				b.passesLater(2)
				b.gone = map[string]bool{}
				b.passesLater(4)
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
		"two films renamed one after the other onto a third, that name saved on two disks": {
			map[string][]string{"A/g.mkv": {"t1", "t2"}, "A/h.mkv": {"t2", "t3"}, "F/k.mkv": all, "F/m.mkv": all},
			"rename A C; rename C/h.mkv F/k.mkv; rename C/g.mkv F/k.mkv; save F/k.mkv t3; save F/k.mkv t2", "", 0,
			map[string]string{"C/g.mkv": "absent", "C/h.mkv": "absent", "F/k.mkv": "saved on t2"},
		},
		"a film saved twice, renamed to the name of one deleted between": {
			map[string][]string{"A/g.mkv": {"t2", "t3"}, "A/h.mkv": all, "A/k.mkv": all},
			"rename A B; save B/h.mkv t3; delete B/g.mkv; save B/h.mkv t2; rename B/h.mkv B/g.mkv", "", 0,
			map[string]string{"B/h.mkv": "absent", "B/g.mkv": "saved on t2"},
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

func TestTheVersionASaveReplacedGoesWhereverThePassTookItSince(t *testing.T) {
	all := []string{"t1", "t2", "t3"}
	for name, c := range map[string]struct {
		acts string
		want map[string]string
	}{
		"renamed once more, then onto another": {
			"rename A C; save C/h.mkv t1; rename C/h.mkv C/x.mkv; rename C/x.mkv C/g.mkv; away t1; later; later; back",
			map[string]string{"C/g.mkv": "saved on t1", "C/h.mkv": "absent", "C/x.mkv": "absent"},
		},
		"renamed twice more, then onto another": {
			"rename A C; save C/h.mkv t1; rename C/h.mkv C/x.mkv; rename C/x.mkv C/y.mkv; rename C/y.mkv C/g.mkv; away t1; later; later; back",
			map[string]string{"C/g.mkv": "saved on t1", "C/h.mkv": "absent", "C/x.mkv": "absent", "C/y.mkv": "absent"},
		},
		"edited directly since": {
			"rename A C; save C/h.mkv t1; rename C/h.mkv C/x.mkv; rename C/x.mkv C/g.mkv; away t1; later; later; edit t2 C/x.mkv; later; back",
			map[string]string{"C/g.mkv": "saved on t1", "C/h.mkv": "absent", "C/x.mkv": "edited on t2 at C/x.mkv"},
		},
	} {
		for _, direct := range []string{"propagate", "restore"} {
			t.Run(name+", "+direct, func(t *testing.T) {
				b := benchOnTheKernelsClock(t, direct, 1, map[string][]string{"A/g.mkv": {"t2", "t3"}, "A/h.mkv": {"t1", "t2"}, "A/k.mkv": all})
				b.actsOfForm(t, c.acts)
				for _, id := range all {
					for at, want := range c.want {
						if got := b.readMedia(id, at); got != want && got != "absent" {
							t.Errorf("%s holds %q at %s, want %q", id, got, at, want)
						}
					}
				}
				for at, want := range c.want {
					held := slices.DeleteFunc(slices.Clone(all), func(id string) bool { return b.readMedia(id, at) == "absent" })
					if want != "absent" && len(held) != 2 {
						t.Errorf("%s is on %v, want two disks", at, held)
					}
				}
				b.settledView()
			})
		}
	}
}

package jobs

import (
	"database/sql"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

func TestAFilmSavedRenamedTwiceThenDeletedThroughTheViewIsGone(t *testing.T) {
	const h, a, z = "Films/h.mkv", "Films/a.mkv", "Shows/z.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, tc := range []struct {
			name string
			end  func(t *testing.T, b *bench)
			left string
		}{
			{"deleted", func(t *testing.T, b *bench) { actThroughView(t, b, viewAct{h, z}, viewAct{z, ""}) }, ""},
			{"replaced", func(t *testing.T, b *bench) {
				actThroughView(t, b, viewAct{h, z})
				saveThroughView(t, b, "t2", z, "a better z, saved")
			}, "a better z, saved"},
		} {
			t.Run(direct+", "+tc.name, func(t *testing.T) {
				b := filmsBench(t, "replicas = 1", direct, map[string][]string{h: {"t2", "t3"}, a: {"t2", "t3"}}, h, a)
				saveThroughView(t, b, "t1", a, "a, saved")
				b.realClock()
				b.pass()
				actThroughView(t, b, viewAct{a, h})
				b.passesLater(3)
				tc.end(t, b)
				b.passesLater(6)
				for _, name := range []string{h, a} {
					if on := b.holding(name); on != "" {
						t.Errorf("%sstill hold %s, which the view's user renamed away: %s", on, name, b.filesLine())
					}
				}
				if tc.left == "" {
					if on := b.holding(z); on != "" {
						t.Errorf("%sstill hold %s, deleted through the view: %s", on, z, b.filesLine())
					}
					return
				}
				b.holdsEverywhere(z, tc.left, 2)
			})
		}
	}
}

func TestASecondSaveOfTheSameSizeIsTakenInOnceDecided(t *testing.T) {
	const h, a = "Films/h.mkv", "Films/a.mkv"
	b := filmsBench(t, "replicas = 1", "propagate", map[string][]string{h: {"t1", "t2"}, a: {"t1", "t2", "t3"}}, h, a)
	saveThroughView(t, b, "t2", a, "version 1")
	b.passesLater(1)
	saveThroughView(t, b, "t3", a, "version 2")
	b.realClock()
	b.pass()
	actThroughView(t, b, viewAct{a, h})
	for i := range 4 {
		b.passesLater(1)
		n, err := b.gatedView().Tree().Lookup(t.Context(), h)
		if err != nil || n == nil {
			t.Fatalf("pass %d: the view presents nothing at %s: %v", i+1, h, err)
		}
		if got := b.readMedia(n.Disk, h); got != "version 2" {
			t.Errorf("pass %d: the view presents %q from %s, not the last version saved: %s", i+1, got, n.Disk, b.filesLine())
		}
	}
	actThroughView(t, b, viewAct{h, ""})
	b.passesLater(5)
	if on := b.holding(h); on != "" {
		t.Errorf("%sstill hold %s, deleted through the view: %s", on, h, b.filesLine())
	}
}

func TestTheInodeOfACopySavedThroughTheViewIsItsJournals(t *testing.T) {
	const at = "Films/h.mkv"
	op := func(kind, disk, from, to, key string, ns int64) catalog.ViewOp {
		return catalog.ViewOp{ID: ns, Kind: kind, Disk: disk, Path: from, Path2: to, FileKey: key, AtNS: ns, State: catalog.OpDone}
	}
	save := func(key string, ns int64) catalog.ViewOp {
		return op(catalog.ViewReplace, "t1", at+".save", at, key, ns)
	}
	planned, folder := save("9", 6), op(catalog.ViewRename, "t1", "Shows", at, "9", 6)
	planned.State, folder.Folder = catalog.OpPlanned, true
	behind := "Shows/x.mkv"
	for _, tc := range []struct {
		name string
		copy catalog.CopyRow
		ops  []catalog.ViewOp
		want string
	}{
		{"saved there", catalog.CopyRow{FirstSeenNS: 5}, []catalog.ViewOp{save("7", 5)}, "7"},
		{"saved there twice", catalog.CopyRow{FirstSeenNS: 5}, []catalog.ViewOp{save("6", 4), save("7", 5)}, "7"},
		{"saved, then renamed there", catalog.CopyRow{FirstSeenNS: 3}, []catalog.ViewOp{op(catalog.ViewReplace, "t1", "Films/a.mkv", at, "7", 5)}, "7"},
		{"moved there", catalog.CopyRow{FirstSeenNS: 3}, []catalog.ViewOp{op(catalog.ViewRename, "t1", "Films/a.mkv", at, "7", 5)}, "7"},
		{"another there once it left", catalog.CopyRow{FirstSeenNS: 5}, []catalog.ViewOp{save("7", 5), op(catalog.ViewRename, "t1", at, "Films/z.mkv", "7", 6), save("8", 7)}, "7"},
		{"another there before it", catalog.CopyRow{FirstSeenNS: 5}, []catalog.ViewOp{save("6", 2), op(catalog.ViewUnlink, "t1", at, "", "6", 3), op(catalog.ViewRename, "t1", "Films/a.mkv", at, "7", 6)}, "7"},
		{"behind its file", catalog.CopyRow{FirstSeenNS: 5, OldPath: &behind}, []catalog.ViewOp{save("6", 5), op(catalog.ViewRename, "t1", "Films/a.mkv", "Shows/x.mkv", "7", 6)}, "7"},
		{"on another disk", catalog.CopyRow{FirstSeenNS: 5}, []catalog.ViewOp{op(catalog.ViewReplace, "t2", at+".save", at, "7", 5)}, ""},
		{"at another name", catalog.CopyRow{FirstSeenNS: 5}, []catalog.ViewOp{op(catalog.ViewReplace, "t1", at+".save", "Films/a.mkv", "7", 5)}, ""},
		{"made there, no file moved", catalog.CopyRow{FirstSeenNS: 5}, []catalog.ViewOp{op(catalog.ViewLink, "t1", "Films/a.mkv", at, "7", 5)}, ""},
		{"written into since", catalog.CopyRow{FirstSeenNS: 5}, []catalog.ViewOp{save("7", 5), op(catalog.ViewWrite, "t1", at, "", "7", 5)}, "7"},
		{"linked to since", catalog.CopyRow{FirstSeenNS: 5}, []catalog.ViewOp{save("7", 5), op(catalog.ViewLink, "t1", at, "Films/a.mkv", "7", 5)}, "7"},
		{"not done yet", catalog.CopyRow{FirstSeenNS: 5}, []catalog.ViewOp{save("7", 5), planned}, "7"},
		{"a folder's rename", catalog.CopyRow{FirstSeenNS: 7}, []catalog.ViewOp{save("7", 5), folder}, "7"},
		{"known", catalog.CopyRow{FirstSeenNS: 5, FileKey: sql.NullString{String: "3", Valid: true}}, []catalog.ViewOp{save("7", 5)}, "3"},
		{"still to make", catalog.CopyRow{FirstSeenNS: 5, State: "pending"}, []catalog.ViewOp{save("7", 5)}, ""},
		{"no operation of the view", catalog.CopyRow{FirstSeenNS: 5}, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.copy.Disk = "t1"
			if got := (&pass{viewOps: tc.ops}).keyOfCopy(&catalog.FileRow{ID: 1, Path: at}, &tc.copy); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

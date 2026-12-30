package jobs

import (
	"database/sql"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

func TestAFilmReplacedElsewhereWentWhereItWasShown(t *testing.T) {
	const film = 7
	renamed := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "a", Path2: "b", State: catalog.OpDone}
	replaced := func(at string, presented int64) catalog.ViewOp {
		return catalog.ViewOp{
			ID: 2, Kind: catalog.ViewReplace, Disk: "t1", Path: "n.tmp", Path2: at, State: catalog.OpDone,
			Presented: sql.NullInt64{Int64: presented, Valid: true},
		}
	}
	for _, tc := range []struct {
		name string
		ops  []catalog.ViewOp
		op   int64
		want bool
	}{
		{"replaced where the view showed it", []catalog.ViewOp{renamed, replaced("b", film)}, 2, true},
		{"replaced at the name the catalog knows", []catalog.ViewOp{replaced("a", film)}, 2, false},
		{"another film replaced there", []catalog.ViewOp{renamed, replaced("b", 8)}, 2, false},
		{"replaced at another name", []catalog.ViewOp{renamed, replaced("c", film)}, 2, false},
		{"renamed alone", []catalog.ViewOp{renamed}, 1, false},
		{"by another operation", []catalog.ViewOp{renamed, replaced("b", film)}, 1, false},
	} {
		p := &pass{viewOps: tc.ops}
		if got := p.wentWhereShown(tc.op, &catalog.FileRow{ID: film, Path: "a"}); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAFilmsOwnSaveReplacesNoFilm(t *testing.T) {
	const film = 7
	replaced := func(change func(*catalog.ViewOp)) []catalog.ViewOp {
		v := catalog.ViewOp{
			ID: 1, Kind: catalog.ViewReplace, Disk: "t1", Path: "n.tmp", Path2: "a", FileKey: "5", State: catalog.OpDone,
			Presented: sql.NullInt64{Int64: film, Valid: true},
		}
		change(&v)
		return []catalog.ViewOp{v}
	}
	for _, tc := range []struct {
		name      string
		ops       []catalog.ViewOp
		key, save int64
		want      bool
	}{
		{"by a file no row holds", replaced(func(*catalog.ViewOp) {}), 0, 0, true},
		{"by another film", replaced(func(*catalog.ViewOp) {}), 8, 8, true},
		{"by a copy of its own", replaced(func(*catalog.ViewOp) {}), film, 0, false},
		{"by its own save", replaced(func(*catalog.ViewOp) {}), 0, film, false},
		{"at another name", replaced(func(v *catalog.ViewOp) { v.Path2 = "b" }), 0, 0, false},
		{"another film there", replaced(func(v *catalog.ViewOp) { v.Presented.Int64 = 8 }), 0, 0, false},
		{"not yet", replaced(func(v *catalog.ViewOp) { v.State = catalog.OpPlanned }), 0, 0, false},
		{"a folder", replaced(func(v *catalog.ViewOp) { v.Folder = true }), 0, 0, false},
		{"a rename", replaced(func(v *catalog.ViewOp) { v.Kind = catalog.ViewRename }), 0, 0, false},
	} {
		p := &pass{keyFiles: map[string]int64{"t1\x005": tc.key}, savedKeys: map[string]int64{"t1\x005": tc.save}}
		if got := p.replacedBefore(tc.ops, "a", film, "a"); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

package jobs

import (
	"database/sql"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/watch"
)

func valid(n int64) sql.NullInt64 { return sql.NullInt64{Int64: n, Valid: true} }

// changedAlone reads a copy as changed alone in its change time only when the look holds what its row says of every
// other time, size, mode and owner, its change time later; a row that does not say its change time, size or
// modification time is read, as one that says no mode or owner gives none to compare.
func TestChangedAloneComparesEveryRecordedField(t *testing.T) {
	row := func() *catalog.CopyRow {
		return &catalog.CopyRow{CtimeNS: valid(100), Size: valid(7), MtimeNS: valid(50), Mode: valid(0o644), UID: valid(1000), GID: valid(100)}
	}
	look := func() *watch.FoundFile {
		return &watch.FoundFile{CtimeNS: 200, Size: 7, MtimeNS: 50, Mode: 0o644, UID: 1000, GID: 100}
	}
	cases := []struct {
		name string
		row  func(*catalog.CopyRow)
		look func(*watch.FoundFile)
		want bool
	}{
		{"the change time alone", nil, nil, true},
		{"no mode or owner recorded", func(c *catalog.CopyRow) { c.Mode, c.UID, c.GID = sql.NullInt64{}, sql.NullInt64{}, sql.NullInt64{} }, func(l *watch.FoundFile) { l.Mode, l.UID, l.GID = 0o600, 1, 2 }, true},
		{"no change time recorded", func(c *catalog.CopyRow) { c.CtimeNS = sql.NullInt64{} }, nil, false},
		{"the same change time", nil, func(l *watch.FoundFile) { l.CtimeNS = 100 }, false},
		{"an earlier change time", nil, func(l *watch.FoundFile) { l.CtimeNS = 99 }, false},
		{"no size recorded", func(c *catalog.CopyRow) { c.Size = sql.NullInt64{} }, nil, false},
		{"another size", nil, func(l *watch.FoundFile) { l.Size = 8 }, false},
		{"no modification time recorded", func(c *catalog.CopyRow) { c.MtimeNS = sql.NullInt64{} }, nil, false},
		{"another modification time", nil, func(l *watch.FoundFile) { l.MtimeNS = 51 }, false},
		{"another mode", nil, func(l *watch.FoundFile) { l.Mode = 0o600 }, false},
		{"another user", nil, func(l *watch.FoundFile) { l.UID = 1001 }, false},
		{"another group", nil, func(l *watch.FoundFile) { l.GID = 101 }, false},
	}
	for _, tc := range cases {
		c, l := row(), look()
		if tc.row != nil {
			tc.row(c)
		}
		if tc.look != nil {
			tc.look(l)
		}
		if got := changedAlone(c, l); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// touchedAlone reads a journal of the view since a copy's row: only links from its names and attribute changes at them,
// done and keyed by its inode, explain a change; anything else of the view at its names, or above them, does not.
func TestTouchedAloneReadsTheJournalAtTheCopysNames(t *testing.T) {
	link := catalog.ViewOp{Kind: catalog.ViewLink, Path: "Films/a.mkv", Path2: "Films/b.mkv", FileKey: "42", State: catalog.OpDone}
	xattr := catalog.ViewOp{Kind: catalog.ViewXattr, Path: "Films/a.mkv", FileKey: "42", State: catalog.OpDone}
	with := func(v catalog.ViewOp, change func(*catalog.ViewOp)) catalog.ViewOp {
		change(&v)
		return v
	}
	cases := []struct {
		name    string
		journal []catalog.ViewOp
		key     string
		want    bool
	}{
		{"nothing journaled", nil, "42", false},
		{"a link", []catalog.ViewOp{link}, "42", true},
		{"an attribute", []catalog.ViewOp{xattr}, "42", true},
		{"elsewhere alone", []catalog.ViewOp{with(link, func(v *catalog.ViewOp) { v.Path, v.Path2 = "Films/c.mkv", "Films/d.mkv" })}, "42", false},
		{"a link, and an attribute elsewhere", []catalog.ViewOp{link, with(xattr, func(v *catalog.ViewOp) { v.Path = "Films/c.mkv" })}, "42", true},
		{"a link elsewhere, then one", []catalog.ViewOp{with(link, func(v *catalog.ViewOp) { v.Path, v.Path2 = "Films/c.mkv", "Films/d.mkv" }), link}, "42", true},
		{"a link, then an attribute at its new name", []catalog.ViewOp{link, with(xattr, func(v *catalog.ViewOp) { v.Path = "Films/b.mkv" })}, "42", true},
		{"a link, then a write at its new name", []catalog.ViewOp{link, {Kind: catalog.ViewWrite, Path: "Films/b.mkv", State: catalog.OpDone}}, "42", false},
		{"an attribute at a name no link gave", []catalog.ViewOp{with(xattr, func(v *catalog.ViewOp) { v.Path = "Films/b.mkv" })}, "42", false},
		{"a link to the copy's name", []catalog.ViewOp{with(link, func(v *catalog.ViewOp) { v.Path, v.Path2 = "Films/b.mkv", "Films/a.mkv" })}, "42", false},
		{"a write", []catalog.ViewOp{{Kind: catalog.ViewWrite, Path: "Films/a.mkv", State: catalog.OpDone}}, "42", false},
		{"a folder's rename above", []catalog.ViewOp{xattr, {Kind: catalog.ViewRename, Folder: true, Path: "Films", Path2: "Movies", State: catalog.OpDone}}, "42", false},
		{"a link planned", []catalog.ViewOp{with(link, func(v *catalog.ViewOp) { v.State = catalog.OpPlanned })}, "42", false},
		{"a link undone", []catalog.ViewOp{with(link, func(v *catalog.ViewOp) { v.State = catalog.OpUndone })}, "42", false},
		{"a folder's attribute", []catalog.ViewOp{with(xattr, func(v *catalog.ViewOp) { v.Folder = true })}, "42", false},
		{"another inode's link", []catalog.ViewOp{link}, "43", false},
		{"a copy with no inode", []catalog.ViewOp{with(link, func(v *catalog.ViewOp) { v.FileKey = "" })}, "", false},
	}
	for _, tc := range cases {
		if got := touchedAlone(tc.journal, "Films/a.mkv", tc.key); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

package writer

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A folder's rename left planned on t1, Shows/D to Shows/E, that t1 never made: t1 holds its folder at Shows/D still.
// Its check resolves it done when a later folder's rename of the view, done, took a folder from Shows/E on a disk it
// journaled as a holder, any disk for a row that names none, as that one found the folder there, which only this
// rename put there (specs.md §21.2; conformance/models/README.md, flaw 41, "later-reached"); undone by anything else
// the journal holds: a rename before it, one still planned, one elsewhere, a file's, a folder made at its new name, or
// one on a disk that held none of it.
func TestAFolderRenameLeftPlannedIsReachedOnlyByALaterRenameFromItsNewNameOnAHolder(t *testing.T) {
	later := func(kind, disk, path, path2 string, folder bool, state string) catalog.ViewOp {
		return catalog.ViewOp{Kind: kind, Disk: disk, Path: path, Path2: path2, Folder: folder, State: state}
	}
	for _, tc := range []struct {
		name    string
		holders []string
		before  []catalog.ViewOp
		after   []catalog.ViewOp
		want    string
	}{
		{"a later rename from its new name on a holder", []string{"t1", "t2"}, nil,
			[]catalog.ViewOp{later(catalog.ViewRename, "t2", "Shows/E", "Shows/F", true, catalog.OpDone)}, catalog.OpDone},
		{"a later rename from its new name, the rename naming no holders", nil, nil,
			[]catalog.ViewOp{later(catalog.ViewRename, "t2", "Shows/E", "Shows/F", true, catalog.OpDone)}, catalog.OpDone},
		{"a rename from its new name before it", []string{"t1", "t2"},
			[]catalog.ViewOp{later(catalog.ViewRename, "t2", "Shows/E", "Shows/F", true, catalog.OpDone)}, nil, catalog.OpUndone},
		{"a later rename from its new name still planned", []string{"t1", "t2"}, nil,
			[]catalog.ViewOp{later(catalog.ViewRename, "t2", "Shows/E", "Shows/F", true, catalog.OpPlanned)}, catalog.OpUndone},
		{"a later rename elsewhere", []string{"t1", "t2"}, nil,
			[]catalog.ViewOp{later(catalog.ViewRename, "t2", "Shows/X", "Shows/Y", true, catalog.OpDone)}, catalog.OpUndone},
		{"a later file's rename from its new name", []string{"t1", "t2"}, nil,
			[]catalog.ViewOp{later(catalog.ViewRename, "t2", "Shows/E", "Shows/F", false, catalog.OpDone)}, catalog.OpUndone},
		{"a later folder made at its new name", []string{"t1", "t2"}, nil,
			[]catalog.ViewOp{later(catalog.ViewMkdir, "t2", "Shows/E", "", true, catalog.OpDone)}, catalog.OpUndone},
		{"a later rename from its new name on a disk that held none of it", []string{"t1"}, nil,
			[]catalog.ViewOp{later(catalog.ViewRename, "t2", "Shows/E", "Shows/F", true, catalog.OpDone)}, catalog.OpUndone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "ext4")
			if err := os.MkdirAll(filepath.Join(b.mount["t1"], "media", "Shows", "D"), 0o755); err != nil {
				t.Fatal(err)
			}
			journal := func(ops []catalog.ViewOp) {
				t.Helper()
				for i := range ops {
					v := &ops[i]
					state := v.State
					if err := catalog.BeginViewOp(t.Context(), b.w.db, v); err != nil {
						t.Fatal(err)
					}
					if state == catalog.OpDone {
						if err := catalog.FinishViewOp(t.Context(), b.w.db, v, state, false, 0); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			journal(tc.before)
			v := &catalog.ViewOp{
				Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
				FileKey: strconv.FormatUint(b.inode("t1", "Shows/D"), 10), Holders: tc.holders,
			}
			if err := catalog.BeginViewOp(t.Context(), b.w.db, v); err != nil {
				t.Fatal(err)
			}
			journal(tc.after)
			if err := b.w.Recheck(t.Context(), everything); err != nil {
				t.Fatal(err)
			}
			var got string
			if err := b.w.db.QueryRowContext(t.Context(), "SELECT state FROM view_ops WHERE id = ?", v.ID).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("the rename left planned is resolved %s, not %s", got, tc.want)
			}
		})
	}
}

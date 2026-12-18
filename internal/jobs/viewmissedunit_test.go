package jobs

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
)

// Whether missedOn finds the view's rename of Shows/D to Shows/E, made on t1, missed by t2 or t3, which held the folder
// (specs.md §21.2; flaw 44, the maintainer's remedy of 2026-12-05, "wait then follow"): a holder missed it when it
// holds a folder at the old name, nothing at the new one, and its catalog records that folder there, whatever a holder
// before it in the order of their names holds. A chain a later operation of the view breaks, a rename of its new name
// still planned, says nothing; nor does a file at the old name, though its number is the one the catalog records there,
// nor a file at the new name on the rename's own disk, though its number is the one the journal records.
func TestWhetherAHolderMissedTheViewsRename(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(b *bench)
		later []catalog.ViewOp // operations of the view after the rename
		want  bool
	}{
		{"t2 and t3 missed it", func(*bench) {}, nil, true},
		{"t2 holds nothing at the old name, t3 missed it", func(b *bench) {
			b.t.Helper()
			if err := os.RemoveAll(filepath.Join(b.dirs["t2"], "media", "Shows/D")); err != nil {
				b.t.Fatal(err)
			}
		}, nil, true},
		{"t2 holds a folder its catalog does not record, t3 missed it", func(b *bench) {
			b.exec("UPDATE entries SET file_key = '1' WHERE disk_id = 't2' AND lpath = CAST('Shows/D' AS BLOB)")
		}, nil, true},
		{"a rename of the new name planned still", func(*bench) {}, []catalog.ViewOp{{ID: 2, Kind: catalog.ViewRename, Disk: "t1",
			Path: "Shows/E", Path2: "Shows/F", Folder: true, State: catalog.OpPlanned, Holders: []string{"t1"}}}, false},
		{"files at the old name, of the numbers the catalogs record there", func(b *bench) {
			b.t.Helper()
			for _, id := range []string{"t2", "t3"} {
				if err := os.RemoveAll(filepath.Join(b.dirs[id], "media", "Shows/D")); err != nil {
					b.t.Fatal(err)
				}
				b.write(id, "Shows/D", "a file")
				b.exec("UPDATE entries SET file_key = ?, btime_ns = NULL WHERE disk_id = ? AND lpath = CAST('Shows/D' AS BLOB)",
					strconv.FormatUint(b.inode(id, "Shows/D"), 10), id)
			}
		}, nil, false},
		{"a file at the new name on t1, of the number the journal records, journaled after it was made", func(b *bench) {
			b.t.Helper()
			b.rename("t1", "Shows/E", "Shows/G")
			b.write("t1", "Shows/E", "a file")
		}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2", "t3")
			for _, id := range []string{"t1", "t2", "t3"} {
				b.write(id, "Shows/D/e1.mkv", "the episode")
			}
			b.scan(true)
			b.rename("t1", "Shows/D", "Shows/E")
			tc.setup(b)
			p := unitPass(t, b, nil)
			p.made = map[int64]map[string]bool{}
			v := catalog.ViewOp{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true,
				FileKey: strconv.FormatUint(b.inode("t1", "Shows/E"), 10), State: catalog.OpDone, Holders: []string{"t1", "t2", "t3"}}
			if strings.HasPrefix(tc.name, "a file at the new name") {
				// Its number alone names it: journaled after the file was made, as a number used again would be.
				v.FileKey, v.AtNS = strconv.FormatUint(b.inode("t1", "Shows/E"), 10), time.Now().Add(time.Hour).UnixNano()
			}
			open := append([]catalog.ViewOp{v}, tc.later...)
			got, err := p.missedOn(t.Context(), open, &open[0], v.Holders)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("missed: %v, want %v", got, tc.want)
			}
		})
	}
}

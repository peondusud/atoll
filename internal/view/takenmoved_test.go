package view

import (
	"context"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A file's rename of the view, both of whose names present nothing once a later rename of its folder is laid over it,
// waits while the catalog holds the file at the old name with a copy a look found moved and no pass has decided: the
// catalog has not said yet where it goes. Taken in then, the view laid the folder's rename alone over the catalog and
// presented the file at a name no disk holds (conformance/models/README.md, flaw 36, the maintainer's remedy,
// 2026-12-04, "follow"). Once a pass decided the move, the catalog holding the file where the view presents it, it is
// taken in; with its copies at the old name, as before any look, it waits, as it always did.
func TestAFileRenameOfTheViewWaitsForAMoveUndecided(t *testing.T) {
	for _, tc := range []struct {
		name   string
		folder string // the folder the catalog holds the file in
		file   string // and its name there
		gone   string // the clock of its copies: their gone_kind, or none
		taken  bool
	}{
		{"its copies found moved and undecided", "Shows/D", "x.mkv", "moved", false},
		{"its copies at the old name", "Shows/D", "x.mkv", "", false},
		{"decided, where the view presents it", "Shows/E", "y.mkv", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db := takenCatalog(t)
			var goneNS, goneKind any
			if tc.gone != "" {
				goneNS, goneKind = int64(20), tc.gone
			}
			for _, q := range []struct {
				sql  string
				args []any
			}{
				{`INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns)
					VALUES (1, CAST(? AS BLOB), 10, 9, 1, 'immediate', 'ok', 300, 300)`, []any{tc.folder + "/" + tc.file}},
				{`INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, btime_ns, state, mode, uid, gid, nlink, gone_ns, gone_kind)
					VALUES (1, 't1', 10, 9, 'user', 300, 100, 'ok', 420, 1, 2, 1, ?1, ?2), (1, 't2', 10, 9, 'atoll', 300, 200, 'ok', 420, 1, 2, 1, ?1, ?2)`,
					[]any{goneNS, goneKind}},
				{`INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by) VALUES
					(CAST('Shows' AS BLOB), 't1', 'dir', 493, 5, 'user'), (CAST('Shows' AS BLOB), 't2', 'dir', 493, 5, 'user'),
					(CAST(?1 AS BLOB), 't1', 'dir', 493, 5, 'user'), (CAST(?1 AS BLOB), 't2', 'dir', 493, 5, 'user')`, []any{tc.folder}},
			} {
				if _, err := db.ExecContext(ctx, q.sql, q.args...); err != nil {
					t.Fatal(err)
				}
			}
			for _, v := range []*catalog.ViewOp{
				{Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D/x.mkv", Path2: "Shows/D/y.mkv", FileKey: "11", AtNS: 10},
				{Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "21", Holders: []string{"t1", "t2"}, AtNS: 12},
			} {
				if err := catalog.BeginViewOp(ctx, db, v); err != nil {
					t.Fatal(err)
				}
				if err := catalog.FinishViewOp(ctx, db, v, catalog.OpDone, false, v.AtNS+1); err != nil {
					t.Fatal(err)
				}
			}
			open, err := catalog.OpenViewOps(ctx, db)
			if err != nil || len(open) != 2 {
				t.Fatalf("the view's operations: %+v, %v", open, err)
			}
			// t1 holds the file where the view's operations put it, at Shows/E/y.mkv, as a look finds it: a file's
			// operation is compared there too, where the folder's rename carried its new name (carriedOn).
			look := func(_ context.Context, disk, path string) (*Node, bool, error) {
				if disk == "t1" && path == "Shows/E/y.mkv" {
					return &Node{Kind: NodeFile, Disk: "t1", Mode: 420, UID: 1, GID: 2, Size: 10, MtimeNS: 9, Nlink: 1}, true, nil
				}
				return nil, true, nil
			}
			taken, err := TakenIn(ctx, db, open, true, false, look, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := slices.Contains(taken, open[0].ID); got != tc.taken {
				t.Errorf("the file's rename taken in: %v, want %v", got, tc.taken)
			}
		})
	}
}

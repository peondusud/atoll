package view

import (
	"context"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A removal of the view done on two disks, the first of which it keyed nothing on, the second keyed with a folder that
// holds a file a walk found below its name: the second is filled, past the first, and left out of the take-in as the
// first is; the removal is taken in, and what the second holds presented again (filledOn; flaw 102's remedy,
// "filled-kept"; specs.md §21.2).
func TestAFilledHolderPastAnUnkeyedOneIsLeftOut(t *testing.T) {
	ctx := t.Context()
	db := takenCatalog(t)
	for _, disk := range []string{"t1", "t2"} {
		for _, path := range []string{"Shows", "Shows/D"} {
			if _, err := db.ExecContext(ctx, `INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by, file_key, btime_ns)
				VALUES (CAST(? AS BLOB), ?, 'dir', 493, 5, 'user', '7', 5)`, path, disk); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, q := range []string{
		`INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns)
			VALUES (1, CAST('Shows/D/x.mkv' AS BLOB), 10, 9, 1, 'immediate', 'ok', 300, 300)`,
		`INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, btime_ns, state, mode, uid, gid, nlink)
			VALUES (1, 't2', 10, 9, 'user', 300, NULL, 'ok', 420, 1, 2, 1)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	v := &catalog.ViewOp{Kind: catalog.ViewRmdir, Disk: "t1", Path: "Shows/D", Folder: true, Holders: []string{"t1", "t2"}, AtNS: 12}
	if err := catalog.BeginViewOp(ctx, db, v); err != nil {
		t.Fatal(err)
	}
	if err := catalog.KeyViewHolder(ctx, db, v.ID, "t2", "7"); err != nil {
		t.Fatal(err)
	}
	if err := catalog.FinishViewOp(ctx, db, v, catalog.OpDone, false, 13); err != nil {
		t.Fatal(err)
	}
	open, err := catalog.OpenViewOps(ctx, db)
	if err != nil || len(open) != 1 || open[0].Holders[0] != "t1" || open[0].HolderKeys["t2"] != "7" {
		t.Fatalf("the view's operations: %+v, %v", open, err)
	}
	look := func(_ context.Context, disk, _ string) (*Node, bool, error) {
		return &Node{Kind: NodeDir, Disk: disk, Mode: 493, Nlink: 1}, true, nil
	}
	taken, err := TakenIn(ctx, db, open, true, false, look, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(taken) != 1 {
		t.Errorf("taken in: %v", taken)
	}
}

// A file the view made that is gone since from its disk, which the catalog holds nothing of either, agrees: the make
// is taken in. One the catalog still holds, gone from the disk, does not (agrees; specs.md §21.2).
func TestAMakeOfTheViewWhoseFileIsGoneEverywhereIsTakenIn(t *testing.T) {
	for _, tc := range []struct {
		name    string
		catalog bool
		taken   int
	}{
		{"gone everywhere", false, 1},
		{"the catalog still holds it", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db := takenCatalog(t)
			if _, err := db.ExecContext(ctx, `INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by)
				VALUES (CAST('Films' AS BLOB), 't1', 'dir', 493, 5, 'user')`); err != nil {
				t.Fatal(err)
			}
			if tc.catalog {
				for _, q := range []string{
					`INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns)
						VALUES (1, CAST('Films/a.mkv' AS BLOB), 10, 9, 1, 'immediate', 'ok', 300, 300)`,
					`INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, btime_ns, state, mode, uid, gid, nlink)
						VALUES (1, 't1', 10, 9, 'user', 300, NULL, 'ok', 420, 1, 2, 1)`,
				} {
					if _, err := db.ExecContext(ctx, q); err != nil {
						t.Fatal(err)
					}
				}
			}
			v := &catalog.ViewOp{Kind: catalog.ViewCreate, Disk: "t1", Path: "Films/a.mkv", AtNS: 10}
			if err := catalog.BeginViewOp(ctx, db, v); err != nil {
				t.Fatal(err)
			}
			if err := catalog.FinishViewOp(ctx, db, v, catalog.OpDone, false, 11); err != nil {
				t.Fatal(err)
			}
			open, err := catalog.OpenViewOps(ctx, db)
			if err != nil || len(open) != 1 {
				t.Fatalf("the view's operations: %+v, %v", open, err)
			}
			look := func(_ context.Context, disk, path string) (*Node, bool, error) {
				if path == "Films" {
					return &Node{Kind: NodeDir, Disk: disk, Mode: 493, Nlink: 1}, true, nil
				}
				return nil, true, nil
			}
			taken, err := TakenIn(ctx, db, open, true, false, look, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(taken) != tc.taken {
				t.Errorf("taken in: %v, want %d", taken, tc.taken)
			}
		})
	}
}

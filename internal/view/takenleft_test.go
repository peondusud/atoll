package view

import (
	"context"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// At the name of a folder the view removed, the take-in leaves out what a disk the removal never held holds there
// ("keyed-left", the maintainer's remedy of 2026-12-08, conformance/models/README.md, observation 13): a user's
// folder, which the removal never takes, presented once the removal is taken in. But not what a later operation of the
// view put there on such a disk: the view presents that folder from its disk, and the catalog alone must too. Left out
// there, the make never agreed, nor the operations before it at that name, and none of them was taken in, for good
// (TLC, ViewNamesRmdirLive, 2026-12-08).
func TestAFolderTheViewMakesAgainWhereItRemovedOneIsTakenIn(t *testing.T) {
	for _, tc := range []struct {
		name string
		ops  []*catalog.ViewOp
	}{
		{"a user's folder the removal never reached", []*catalog.ViewOp{
			{Kind: catalog.ViewMkdir, Disk: "t1", Path: "Shows/D", Folder: true, Holders: []string{"t1"}, AtNS: 10},
			{Kind: catalog.ViewRmdir, Disk: "t1", Path: "Shows/D", Folder: true, Holders: []string{"t1"}, AtNS: 12},
		}},
		{"the view's own folder made again on a disk the removal never held", []*catalog.ViewOp{
			{Kind: catalog.ViewMkdir, Disk: "t1", Path: "Shows/D", Folder: true, Holders: []string{"t1"}, AtNS: 10},
			{Kind: catalog.ViewRmdir, Disk: "t1", Path: "Shows/D", Folder: true, Holders: []string{"t1"}, AtNS: 12},
			{Kind: catalog.ViewMkdir, Disk: "t2", Path: "Shows/D", Folder: true, Holders: []string{"t2"}, AtNS: 14},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A pass recorded what the disks hold: Shows on both, Shows/D on t2 alone.
			takenInAll(t, map[string][]string{"t1": {"Shows"}, "t2": {"Shows", "Shows/D"}}, tc.ops)
		})
	}
}

// takenInAll journals the view's operations given, each done, over a catalog that records the folders given on each
// disk, as a look finds them there and nothing else, and fails unless a take-in takes every one in.
func takenInAll(t *testing.T, folders map[string][]string, ops []*catalog.ViewOp) {
	t.Helper()
	ctx := t.Context()
	db := takenCatalog(t)
	for disk, paths := range folders {
		for _, path := range paths {
			if _, err := db.ExecContext(ctx, `INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by)
				VALUES (CAST(? AS BLOB), ?, 'dir', 493, 5, 'user')`, path, disk); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, v := range ops {
		if err := catalog.BeginViewOp(ctx, db, v); err != nil {
			t.Fatal(err)
		}
		if err := catalog.FinishViewOp(ctx, db, v, catalog.OpDone, false, v.AtNS+1); err != nil {
			t.Fatal(err)
		}
	}
	open, err := catalog.OpenViewOps(ctx, db)
	if err != nil || len(open) != len(ops) {
		t.Fatalf("the view's operations: %+v, %v", open, err)
	}
	look := func(_ context.Context, disk, path string) (*Node, bool, error) {
		if slices.Contains(folders[disk], path) {
			return &Node{Kind: NodeDir, Disk: disk, Mode: 493, Nlink: 1}, true, nil
		}
		return nil, true, nil
	}
	taken, err := TakenIn(ctx, db, open, true, false, look, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var want []int64
	for _, v := range open {
		want = append(want, v.ID)
	}
	if !slices.Equal(taken, want) {
		t.Errorf("taken in: %v, want every operation, %v", taken, want)
	}
}

// Flaw 57 of conformance/models/README.md: the view makes a folder at Shows/C on t1 alone, renames it to Shows/B, then
// makes a folder at Shows/C again, on t2, which held none of the folder renamed. The take-in left out at the old name
// what such a disk holds there (dropUnheld, the maintainer's remedy of 2026-12-04): t2's folder, which the view presents
// from t2. The first make never agreed at Shows/C, nor the rename, nor the second make, and none was taken in, for good.
// A rename's old name keeps the disks a later operation of the view named there now, as a removal's name does (the
// maintainer's remedy of 2026-12-08, "later-own").
func TestAFolderTheViewMakesAgainWhereItRenamedOneIsTakenIn(t *testing.T) {
	takenInAll(t, map[string][]string{"t1": {"Shows", "Shows/B"}, "t2": {"Shows", "Shows/C"}}, []*catalog.ViewOp{
		{Kind: catalog.ViewMkdir, Disk: "t1", Path: "Shows/C", Folder: true, Holders: []string{"t1"}, AtNS: 10},
		{Kind: catalog.ViewRename, Disk: "t1", Path: "Shows/C", Path2: "Shows/B", Folder: true, Holders: []string{"t1"}, AtNS: 12},
		{Kind: catalog.ViewMkdir, Disk: "t2", Path: "Shows/C", Folder: true, Holders: []string{"t2"}, AtNS: 14},
	})
}

// The maintainer's remedy of 2026-12-16, "keyed-gone" (conformance/models/README.md, flaw 101): at the name of a folder
// the view removed, the take-in leaves out what a disk it keyed a folder on holds there once that disk's entry records
// another folder, by its inode, or born after the removal was journaled: a user's, made there since, which the catalog
// alone presents once the removal is taken in. The folder it keyed, still recorded there, holds it back, as one left
// on a disk the view held no handle on, which a pass takes away first. A disk it keyed nothing on, as it held no handle
// there and neither the journal nor the catalog knew a folder there, is left out as one it never reached: the folder
// there is presented again (the maintainer's remedy of 2026-12-17 for flaw 101's second form, "unkeyed-left").
func TestARemovalOfTheViewIsTakenInOnceTheFolderItKeyedIsGone(t *testing.T) {
	for _, tc := range []struct {
		name  string
		keyed string
		key   string
		born  any
		taken bool
	}{
		{"another folder there", "7", "8", nil, true},
		{"its inode, born after the removal", "7", "7", int64(20), true},
		{"its inode, born at the removal's very time", "7", "7", int64(12), false},
		{"its folder still there", "7", "7", int64(5), false},
		{"its inode, no creation time", "7", "7", nil, false},
		{"a folder where it keyed nothing", "", "7", int64(5), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db := takenCatalog(t)
			for _, path := range []string{"Shows", "Shows/D"} {
				if _, err := db.ExecContext(ctx, `INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by, file_key, btime_ns)
					VALUES (CAST(? AS BLOB), 't1', 'dir', 493, 5, 'user', ?, ?)`, path, tc.key, tc.born); err != nil {
					t.Fatal(err)
				}
			}
			v := &catalog.ViewOp{Kind: catalog.ViewRmdir, Disk: "t1", Path: "Shows/D", Folder: true, Holders: []string{"t1"}, AtNS: 12}
			if err := catalog.BeginViewOp(ctx, db, v); err != nil {
				t.Fatal(err)
			}
			if tc.keyed != "" {
				if err := catalog.KeyViewHolder(ctx, db, v.ID, "t1", tc.keyed); err != nil {
					t.Fatal(err)
				}
			}
			if err := catalog.FinishViewOp(ctx, db, v, catalog.OpDone, false, 13); err != nil {
				t.Fatal(err)
			}
			open, err := catalog.OpenViewOps(ctx, db)
			if err != nil || len(open) != 1 || open[0].HolderKeys["t1"] != tc.keyed {
				t.Fatalf("the view's operations: %+v, %v", open, err)
			}
			look := func(_ context.Context, disk, path string) (*Node, bool, error) {
				return &Node{Kind: NodeDir, Disk: disk, Mode: 493, Nlink: 1}, true, nil
			}
			taken, err := TakenIn(ctx, db, open, true, false, look, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := len(taken) == 1; got != tc.taken {
				t.Errorf("taken in: %v, want %v", taken, tc.taken)
			}
		})
	}
}

// The maintainer's remedy of 2026-12-17, "filled-kept" (conformance/models/README.md, flaw 102): a removal of the view
// leaves out of its take-in a disk whose folder it keyed, still there, holds something a walk found below its name: a
// user's file, put there directly before the removal reached that disk, which refused it, not empty. The folder and the
// file are presented again once the removal is taken in. Before, that folder never emptied, no pass took it away, and
// the removal was never taken in, the view hiding the folder and the user's file for good. Not while an operation of
// the view before it at a name below is open: what that one deleted, which a pass has yet to take away, is no user's.
// But one at its very name, the view's make of that folder, which the user's folder answered, is taken in with it: held
// back while it was open, the make waited for the removal and the removal for the make, for good (TLC,
// FlawViewRmdirFilledLive, 2026-12-17).
func TestARemovalOfTheViewIsTakenInOnceAFolderItKeyedHoldsWhatAWalkFound(t *testing.T) {
	for _, tc := range []struct {
		name   string
		copyOn string // the disk of the copy of Shows/D/x.mkv, if any
		unlink bool   // whether the view deleted that file before the removal
		taken  int
	}{
		{"a user's file below", "t1", false, 1},
		{"nothing below", "", false, 0},
		{"a file below on a disk the removal never held", "t2", false, 0},
		{"a file the view deleted below before", "t1", true, 0},
		{"a user's file below, the view's make at the name before", "t1", false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db := takenCatalog(t)
			for _, path := range []string{"Shows", "Shows/D"} {
				if _, err := db.ExecContext(ctx, `INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by, file_key, btime_ns)
					VALUES (CAST(? AS BLOB), 't1', 'dir', 493, 5, 'user', '7', 5)`, path); err != nil {
					t.Fatal(err)
				}
			}
			if tc.copyOn != "" {
				for _, q := range []string{
					`INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns)
						VALUES (1, CAST('Shows/D/x.mkv' AS BLOB), 10, 9, 1, 'immediate', 'ok', 300, 300)`,
					`INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, btime_ns, state, mode, uid, gid, nlink)
						VALUES (1, '` + tc.copyOn + `', 10, 9, 'user', 300, NULL, 'ok', 420, 1, 2, 1)`,
				} {
					if _, err := db.ExecContext(ctx, q); err != nil {
						t.Fatal(err)
					}
				}
			}
			var ops []*catalog.ViewOp
			if tc.unlink {
				ops = append(ops, &catalog.ViewOp{Kind: catalog.ViewUnlink, Disk: "t1", Path: "Shows/D/x.mkv", AtNS: 10})
			}
			if tc.taken == 2 {
				ops = append(ops, &catalog.ViewOp{Kind: catalog.ViewMkdir, Disk: "t1", Path: "Shows/D", Folder: true, Holders: []string{"t1"}, AtNS: 10})
			}
			ops = append(ops, &catalog.ViewOp{Kind: catalog.ViewRmdir, Disk: "t1", Path: "Shows/D", Folder: true, Holders: []string{"t1"}, AtNS: 12})
			for _, v := range ops {
				if err := catalog.BeginViewOp(ctx, db, v); err != nil {
					t.Fatal(err)
				}
				if v.Kind == catalog.ViewRmdir {
					if err := catalog.KeyViewHolder(ctx, db, v.ID, "t1", "7"); err != nil {
						t.Fatal(err)
					}
				}
				if err := catalog.FinishViewOp(ctx, db, v, catalog.OpDone, false, v.AtNS+1); err != nil {
					t.Fatal(err)
				}
			}
			open, err := catalog.OpenViewOps(ctx, db)
			if err != nil || len(open) != len(ops) {
				t.Fatalf("the view's operations: %+v, %v", open, err)
			}
			look := func(_ context.Context, disk, path string) (*Node, bool, error) {
				return &Node{Kind: NodeDir, Disk: disk, Mode: 493, Nlink: 1}, true, nil
			}
			taken, err := TakenIn(ctx, db, open, true, false, look, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(taken) != tc.taken {
				t.Errorf("taken in: %v, want %d of %d", taken, tc.taken, len(open))
			}
		})
	}
}

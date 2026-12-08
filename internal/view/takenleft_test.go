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
	taken, err := TakenIn(ctx, db, open, true, false, look, nil)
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

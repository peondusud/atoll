package view

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// takenCase is a catalog, the view's open operations and what a pass looks at on the disks, and the operations a pass
// takes in then.
type takenCase struct {
	name string
	// files are the catalog's files, as disks:path, each at size 10 and time 9 with a copy in sync on each disk named
	// (t1,t2:path), gone of that kind when gone is set; entries its folders, as disk:path, a folder Films on both disks
	// when nil.
	files []string
	gone  string
	// goneOn is the one disk whose copy is gone, every one when empty; deleting the one whose copy waits for the trash.
	goneOn, deleting string
	entries          []string
	open             []catalog.ViewOp
	walkedAll        bool
	moot, apart      map[int64]bool
	// looks: what a look finds at a disk:path, a file of size 10 and time 9, or lookTime when set, or a folder;
	// nothing anywhere else.
	looks    map[string]NodeKind
	lookTime int64
	// recorded and found are the inodes the rows of the copies hold, and a look finds, by disk:path, none for the others.
	recorded, found map[string]string
	want            []int64
}

func (tc *takenCase) run(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	db := takenCatalog(t)
	entries := tc.entries
	if entries == nil {
		entries = []string{"t1:Films", "t2:Films"}
	}
	for _, e := range entries {
		disk, path, _ := strings.Cut(e, ":")
		if _, err := db.ExecContext(ctx, `INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by) VALUES (CAST(? AS BLOB), ?, 'dir', 493, 5, 'user')`, path, disk); err != nil {
			t.Fatal(err)
		}
	}
	for i, f := range tc.files {
		id := int64(i + 1)
		disks, path, _ := strings.Cut(f, ":")
		if _, err := db.ExecContext(ctx, `INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns)
			VALUES (?, CAST(? AS BLOB), 10, 9, 1, 'immediate', 'ok', 300, 300)`, id, path); err != nil {
			t.Fatal(err)
		}
		for _, disk := range strings.Split(disks, ",") {
			if _, err := db.ExecContext(ctx, `INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, btime_ns, state, mode, uid, gid, nlink, file_key)
				VALUES (?, ?, 10, 9, 'user', 300, NULL, 'ok', 420, 1, 2, 1, NULLIF(?, ''))`, id, disk, tc.recorded[disk+":"+path]); err != nil {
				t.Fatal(err)
			}
		}
		if tc.gone != "" {
			if _, err := db.ExecContext(ctx, `UPDATE copies SET gone_ns = 50, gone_kind = ?1 WHERE file_id = ?2 AND ?3 IN (disk_id, '')`, tc.gone, id, tc.goneOn); err != nil {
				t.Fatal(err)
			}
		}
		if tc.deleting != "" {
			if _, err := db.ExecContext(ctx, `INSERT INTO jobs(kind, file_id, dst_disk, state, reason) VALUES ('trash', ?, ?, 'queued', 'deleted')`, id, tc.deleting); err != nil {
				t.Fatal(err)
			}
		}
	}
	look := func(_ context.Context, disk, path string) (*Node, bool, error) {
		kind, ok := tc.looks[disk+":"+path]
		switch {
		case !ok:
			return nil, true, nil
		case kind == NodeDir:
			return &Node{Kind: NodeDir, Disk: disk, Mode: 0o755, Nlink: 1}, true, nil
		case kind == NodeSymlink:
			return &Node{Kind: NodeSymlink, Disk: disk, Nlink: 1}, true, nil
		}
		return &Node{Kind: NodeFile, Disk: disk, Size: 10, MtimeNS: cmp.Or(tc.lookTime, 9), Mode: 0o644, Nlink: 1, FileKey: tc.found[disk+":"+path]}, true, nil
	}
	got, err := TakenIn(ctx, db, tc.open, tc.walkedAll, false, look, tc.moot, tc.apart)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, tc.want) {
		t.Errorf("taken in %v, want %v", got, tc.want)
	}
}

// A name the view emptied, given since to another file, or a folder, directly on a disk, holds its operation back no more
// (refilled; specs.md §21.2; conformance/models/README.md, flaw 111, the maintainer's remedy of 2026-12-19).
func TestWhatAPassTakesInAtANameTheViewEmptiedAndAnotherTook(t *testing.T) {
	const done, planned = catalog.OpDone, catalog.OpPlanned
	const name, to = "Films/a.mkv", "Films/b.mkv"
	op := func(id int64, kind, path2, state string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: kind, Disk: "t1", Path: name, Path2: path2, State: state}
	}
	both := map[string]NodeKind{"t1:" + name: NodeFile, "t1:" + to: NodeFile}
	for _, tc := range []takenCase{
		{
			name:  "renamed, then another file there",
			files: []string{"t1:" + name, "t1:" + to}, walkedAll: true,
			open: []catalog.ViewOp{op(1, catalog.ViewRename, to, done)}, looks: both, want: []int64{1},
		},
		{
			name:  "renamed onto a file, then another there",
			files: []string{"t1:" + name, "t1:" + to}, walkedAll: true,
			open: []catalog.ViewOp{op(1, catalog.ViewReplace, to, done)}, looks: both, want: []int64{1},
		},
		{
			name:  "renamed, another file there, the catalog not holding the new name yet",
			files: []string{"t1:" + name}, walkedAll: true,
			open: []catalog.ViewOp{op(1, catalog.ViewRename, to, done)}, looks: both,
		},
		{
			name:  "deleted, then another file there",
			files: []string{"t1:" + name}, walkedAll: true,
			open:  []catalog.ViewOp{op(1, catalog.ViewUnlink, "", done)},
			looks: both, recorded: map[string]string{"t1:" + name: "7"}, found: map[string]string{"t1:" + name: "7"}, want: []int64{1},
		},
		{
			name:  "deleted, then another file there on another disk",
			files: []string{"t2:" + name}, walkedAll: true,
			open:  []catalog.ViewOp{op(1, catalog.ViewUnlink, "", done)},
			looks: map[string]NodeKind{"t2:" + name: NodeFile}, want: []int64{1},
		},
		{
			name:    "deleted, then a folder there",
			entries: []string{"t1:Films", "t1:" + name}, walkedAll: true,
			open:  []catalog.ViewOp{op(1, catalog.ViewUnlink, "", done)},
			looks: map[string]NodeKind{"t1:" + name: NodeDir}, want: []int64{1},
		},
		{
			// The view made the folder there, and the catalog still holds the file deleted, on another disk (flaw 116).
			name:    "deleted, then a folder there through the view, the file still in the catalog",
			entries: []string{"t1:Films", "t1:" + name}, files: []string{"t2:" + name}, walkedAll: true,
			open:  []catalog.ViewOp{op(1, catalog.ViewUnlink, "", done), op(2, catalog.ViewMkdir, "", done)},
			looks: map[string]NodeKind{"t1:" + name: NodeDir, "t2:" + name: NodeFile},
		},
		{
			name:  "deleted, then a symbolic link there through the view, the file still in the catalog",
			files: []string{"t1:" + name}, walkedAll: true,
			open:  []catalog.ViewOp{op(1, catalog.ViewUnlink, "", done), op(2, catalog.ViewSymlink, "", done)},
			looks: map[string]NodeKind{"t1:" + name: NodeSymlink},
		},
		{
			name:    "deleted, then a folder there through the view, the file gone from the catalog",
			entries: []string{"t1:Films", "t1:" + name}, walkedAll: true,
			open:  []catalog.ViewOp{op(1, catalog.ViewUnlink, "", done), op(2, catalog.ViewMkdir, "", done)},
			looks: map[string]NodeKind{"t1:" + name: NodeDir}, want: []int64{1, 2},
		},
		{
			name:  "deleted twice, a file between",
			files: []string{"t1:" + name}, walkedAll: true,
			open:  []catalog.ViewOp{op(1, catalog.ViewUnlink, "", done), op(2, catalog.ViewUnlink, "", done)},
			looks: both, want: []int64{1, 2},
		},
		{
			name:  "deleted, the disk holding nothing there yet recorded so",
			files: []string{"t1:" + name}, walkedAll: true,
			open: []catalog.ViewOp{op(1, catalog.ViewUnlink, "", done)},
		},
		{
			name:  "deleted, the disk holding another inode than its row's",
			files: []string{"t1:" + name}, walkedAll: true,
			open:  []catalog.ViewOp{op(1, catalog.ViewUnlink, "", done)},
			looks: both, recorded: map[string]string{"t1:" + name: "7"}, found: map[string]string{"t1:" + name: "8"},
		},
		{
			// The catalog presents the copy on t1, the first by position, and the view deleted the one on t2.
			name:  "deleted on another disk than the one presented, not recorded so yet",
			files: []string{"t1,t2:" + name}, walkedAll: true,
			open:  []catalog.ViewOp{{ID: 1, Kind: catalog.ViewUnlink, Disk: "t2", Path: name, State: done}},
			looks: map[string]NodeKind{"t1:" + name: NodeFile},
		},
		{
			name:  "deleted, then deleted again, still planned",
			files: []string{"t1:" + name}, walkedAll: true,
			open:  []catalog.ViewOp{op(1, catalog.ViewUnlink, "", done), op(2, catalog.ViewUnlink, "", planned)},
			looks: both,
		},
		{
			name:  "deleted, the disk holding a folder where the catalog holds a file",
			files: []string{"t1:" + name}, walkedAll: true,
			open:  []catalog.ViewOp{op(1, catalog.ViewUnlink, "", done)},
			looks: map[string]NodeKind{"t1:" + name: NodeDir},
		},
		{
			// The pass decided the deletion, and the copy the catalog presents is to go.
			name:  "deleted, its other copy still to go to the trash",
			files: []string{"t2:" + name}, deleting: "t2", walkedAll: true,
			open:  []catalog.ViewOp{op(1, catalog.ViewUnlink, "", done)},
			looks: map[string]NodeKind{"t2:" + name: NodeFile},
		},
		{
			name:  "deleted, a copy of the file there moved or gone, nothing decided yet",
			files: []string{"t1,t2:" + name}, gone: "moved", goneOn: "t2", walkedAll: true,
			open:  []catalog.ViewOp{op(1, catalog.ViewUnlink, "", done)},
			looks: both,
		},
		{
			name:  "deleted, then another renamed there through the view, the catalog holding another time",
			files: []string{"t1:" + name}, walkedAll: true, lookTime: 8,
			open: []catalog.ViewOp{op(1, catalog.ViewUnlink, "", done),
				{ID: 2, Kind: catalog.ViewRename, Disk: "t1", Path: to, Path2: name, State: done}},
			looks: map[string]NodeKind{"t1:" + name: NodeFile},
		},
		{
			name:    "a folder renamed, the catalog holding one at its old name",
			entries: []string{"t1:Films", "t1:Shows"}, walkedAll: true,
			open:  []catalog.ViewOp{{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Films", Path2: "Shows", Folder: true, State: done}},
			looks: map[string]NodeKind{"t1:Films": NodeDir, "t1:Shows": NodeDir},
		},
		{
			// The folder is renamed away, so that nothing is presented below its old name.
			name:  "deleted, then its folder renamed, not walked",
			files: []string{"t1:" + name},
			open: []catalog.ViewOp{op(1, catalog.ViewUnlink, "", done),
				{ID: 2, Kind: catalog.ViewRename, Disk: "t1", Path: "Films", Path2: "Shows", Folder: true, State: done}},
			looks: both,
		},
	} {
		t.Run(tc.name, tc.run)
	}
}

// An operation of the view is taken in once done, held back by none before it at, below or above one of its paths, the
// catalog alone presenting at each of them what the view presents with it, a folder's once every disk was walked; one a
// user undid directly on a disk is taken in as it is (TakenIn; specs.md §21.2).
func TestWhatAPassTakesInOfTheViewsOperations(t *testing.T) {
	const done, planned = catalog.OpDone, catalog.OpPlanned
	made := func(id int64, path, state string) catalog.ViewOp {
		return catalog.ViewOp{ID: id, Kind: catalog.ViewCreate, Disk: "t1", Path: path, State: state}
	}
	for _, tc := range []takenCase{
		{
			name:  "a file made, the catalog holding it",
			files: []string{"t1:Films/new.mkv"}, walkedAll: true,
			open:  []catalog.ViewOp{made(1, "Films/new.mkv", done)},
			looks: map[string]NodeKind{"t1:Films/new.mkv": NodeFile}, want: []int64{1},
		},
		{
			name:  "a file made, not every disk walked",
			files: []string{"t1:Films/new.mkv"},
			open:  []catalog.ViewOp{made(1, "Films/new.mkv", done)},
			looks: map[string]NodeKind{"t1:Films/new.mkv": NodeFile}, want: []int64{1},
		},
		{
			name:  "a file made, still planned",
			files: []string{"t1:Films/new.mkv"}, walkedAll: true,
			open:  []catalog.ViewOp{made(1, "Films/new.mkv", planned)},
			looks: map[string]NodeKind{"t1:Films/new.mkv": NodeFile},
		},
		{
			name:  "a file made, the catalog holding another time",
			files: []string{"t1:Films/new.mkv"}, walkedAll: true, lookTime: 8,
			open:  []catalog.ViewOp{made(1, "Films/new.mkv", done)},
			looks: map[string]NodeKind{"t1:Films/new.mkv": NodeFile},
		},
		{
			// The catalog presents the copy on t1; the one the view made, on t2, it holds in sync too.
			name:  "a file made on a disk the catalog does not present it from",
			files: []string{"t1,t2:Films/new.mkv"}, walkedAll: true,
			open:  []catalog.ViewOp{{ID: 1, Kind: catalog.ViewCreate, Disk: "t2", Path: "Films/new.mkv", State: done}},
			looks: map[string]NodeKind{"t2:Films/new.mkv": NodeFile}, want: []int64{1},
		},
		{
			name:  "a file deleted, the catalog holding it gone",
			files: []string{"t1:Films/old.mkv"}, gone: "gone", walkedAll: true,
			open: []catalog.ViewOp{{ID: 1, Kind: catalog.ViewUnlink, Disk: "t1", Path: "Films/old.mkv", State: done}},
			want: []int64{1},
		},
		{
			// Where the file goes is still to decide.
			name:  "a file deleted, the catalog holding a copy of it moved",
			files: []string{"t1:Films/old.mkv"}, gone: "moved", walkedAll: true,
			open: []catalog.ViewOp{{ID: 1, Kind: catalog.ViewUnlink, Disk: "t1", Path: "Films/old.mkv", State: done}},
		},
		{
			name: "a file made the catalog does not hold yet", walkedAll: true,
			open:  []catalog.ViewOp{made(1, "Films/new.mkv", done)},
			looks: map[string]NodeKind{"t1:Films/new.mkv": NodeFile},
		},
		{
			name: "a file made the catalog does not hold yet, undone by a user", walkedAll: true,
			open:  []catalog.ViewOp{made(1, "Films/new.mkv", done)},
			moot:  map[int64]bool{1: true},
			looks: map[string]NodeKind{"t1:Films/new.mkv": NodeFile}, want: []int64{1},
		},
		{
			// What a disk never read again held there presents nothing: the rename before is compared without it, at the name
			// it emptied too, which another file took on the other disks since (flaw 134).
			name:  "renamed, then another file there on a disk never read again",
			files: []string{"t1:Films/b.mkv"}, walkedAll: true,
			open: []catalog.ViewOp{
				{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Films/a.mkv", Path2: "Films/b.mkv", State: done},
				made(2, "Films/a.mkv", done),
			},
			moot: map[int64]bool{2: true}, apart: map[int64]bool{2: true},
			looks: map[string]NodeKind{"t1:Films/b.mkv": NodeFile, "t2:Films/a.mkv": NodeFile}, want: []int64{1, 2},
		},
		{
			name:  "renamed, then another file there on a disk still read",
			files: []string{"t1:Films/b.mkv"}, walkedAll: true,
			open: []catalog.ViewOp{
				{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Films/a.mkv", Path2: "Films/b.mkv", State: done},
				made(2, "Films/a.mkv", done),
			},
			moot:  map[int64]bool{2: true},
			looks: map[string]NodeKind{"t1:Films/a.mkv": NodeFile, "t1:Films/b.mkv": NodeFile, "t2:Films/a.mkv": NodeFile},
		},
		{
			name:  "deleted, the name taken by another file of the pool from a disk never read again",
			files: []string{"t1:Films/a.mkv"}, walkedAll: true,
			open: []catalog.ViewOp{
				{ID: 1, Kind: catalog.ViewUnlink, Disk: "t1", Path: "Films/a.mkv", State: done},
				{ID: 2, Kind: catalog.ViewRename, Disk: "t2", Path: "Films/c.mkv", Path2: "Films/a.mkv", State: done},
			},
			moot: map[int64]bool{2: true}, apart: map[int64]bool{2: true},
			looks: map[string]NodeKind{"t1:Films/a.mkv": NodeFile}, want: []int64{1, 2},
		},
		{
			name:  "held back at the new name of a rename not taken in",
			files: []string{"t1:Films/a.mkv", "t1:Films/b.mkv"}, walkedAll: true,
			open: []catalog.ViewOp{
				{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Films/a.mkv", Path2: "Films/b.mkv", State: done},
				made(2, "Films/b.mkv", done),
			},
			looks: map[string]NodeKind{"t1:Films/b.mkv": NodeFile},
		},
		{
			// The name a hard link was made from presents the catalog's rows, which the catalog alone presents too.
			name:  "a hard link made, the catalog holding both names",
			files: []string{"t1:Films/a.mkv", "t1:Films/b.mkv"}, walkedAll: true,
			open:  []catalog.ViewOp{{ID: 1, Kind: catalog.ViewLink, Disk: "t1", Path: "Films/a.mkv", Path2: "Films/b.mkv", State: done}},
			looks: map[string]NodeKind{"t1:Films/b.mkv": NodeFile}, want: []int64{1},
		},
		{
			// In a folder the view renamed, taken in, the name a hard link was made from presents the catalog's rows at
			// the folder's old name first: the link is taken in once the catalog alone presents the same there.
			name:    "a hard link made in a folder renamed, the catalog holding its source at the old name alone",
			files:   []string{"t1:Films/a.mkv", "t1:Movies/b.mkv"},
			entries: []string{"t1:Movies", "t2:Movies"}, walkedAll: true,
			open: []catalog.ViewOp{
				{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Films", Path2: "Movies", Folder: true, Holders: []string{"t1", "t2"}, State: done},
				{ID: 2, Kind: catalog.ViewLink, Disk: "t1", Path: "Movies/a.mkv", Path2: "Movies/b.mkv", State: done},
			},
			looks: map[string]NodeKind{"t1:Movies/b.mkv": NodeFile}, want: []int64{1},
		},
		{
			name:    "a hard link made in a folder renamed, the catalog holding its source at both names on two disks",
			files:   []string{"t1:Films/a.mkv", "t2:Movies/a.mkv", "t1:Movies/b.mkv"},
			entries: []string{"t1:Movies", "t2:Movies"}, walkedAll: true,
			open: []catalog.ViewOp{
				{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Films", Path2: "Movies", Folder: true, Holders: []string{"t1", "t2"}, State: done},
				{ID: 2, Kind: catalog.ViewLink, Disk: "t1", Path: "Movies/a.mkv", Path2: "Movies/b.mkv", State: done},
			},
			looks: map[string]NodeKind{"t1:Movies/b.mkv": NodeFile}, want: []int64{1},
		},
		{
			name:    "a hard link made in a folder renamed, the catalog holding its source at its new name",
			files:   []string{"t1:Movies/a.mkv", "t1:Movies/b.mkv"},
			entries: []string{"t1:Movies", "t2:Movies"}, walkedAll: true,
			open: []catalog.ViewOp{
				{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Films", Path2: "Movies", Folder: true, Holders: []string{"t1", "t2"}, State: done},
				{ID: 2, Kind: catalog.ViewLink, Disk: "t1", Path: "Movies/a.mkv", Path2: "Movies/b.mkv", State: done},
			},
			looks: map[string]NodeKind{"t1:Movies/b.mkv": NodeFile}, want: []int64{1, 2},
		},
		{
			name: "a folder held back below it", walkedAll: true,
			open: []catalog.ViewOp{
				made(1, "Films/a.mkv", done),
				{ID: 2, Kind: catalog.ViewMkdir, Disk: "t1", Path: "Films", Folder: true, State: done},
			},
			looks: map[string]NodeKind{"t1:Films/a.mkv": NodeFile, "t1:Films": NodeDir},
		},
		{
			// A disk the rename did not hold the folder on holds a user's folder at its old name, which the view
			// presents once the rename is taken in, as the catalog does.
			name: "a folder renamed, a user's folder at its old name on a disk it did not hold", walkedAll: true,
			entries: []string{"t2:Films", "t1:Movies"},
			open: []catalog.ViewOp{{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Films", Path2: "Movies", Folder: true,
				Holders: []string{"t1"}, State: done}},
			looks: map[string]NodeKind{"t1:Movies": NodeDir}, want: []int64{1},
		},
		{
			// A file the view renamed since into the old name, on a disk the rename did not hold the folder on, keeps
			// that disk there: what the view put there is its own, and holds the rename back while the catalog alone
			// presents it there.
			name: "a folder renamed, a file renamed since into its old name on a disk it did not hold", walkedAll: true,
			files:   []string{"t2:Films/x.mkv"},
			entries: []string{"t2:Films", "t1:Movies"},
			open: []catalog.ViewOp{
				{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Films", Path2: "Movies", Folder: true, Holders: []string{"t1"}, State: done},
				{ID: 2, Kind: catalog.ViewRename, Disk: "t2", Path: "Other/x.mkv", Path2: "Films/x.mkv", State: done},
			},
			looks: map[string]NodeKind{"t1:Movies": NodeDir, "t2:Films/x.mkv": NodeFile},
		},
		{
			// A file renamed elsewhere since keeps no disk at the folder's old name.
			name: "a folder renamed, a file renamed elsewhere since on a disk it did not hold", walkedAll: true,
			files:   []string{"t2:Other/b.mkv"},
			entries: []string{"t2:Films", "t1:Movies"},
			open: []catalog.ViewOp{
				{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Films", Path2: "Movies", Folder: true, Holders: []string{"t1"}, State: done},
				{ID: 2, Kind: catalog.ViewRename, Disk: "t2", Path: "Other/a.mkv", Path2: "Other/b.mkv", State: done},
			},
			looks: map[string]NodeKind{"t1:Movies": NodeDir, "t2:Other/b.mkv": NodeFile}, want: []int64{1, 2},
		},
		{
			// Each folder's rename leaves out at its own old name the disks it did not hold, whatever rename came first.
			name: "two folders renamed, a user's folder at the second's old name on a disk it did not hold", walkedAll: true,
			entries: []string{"t1:Else", "t2:Films", "t1:Movies"},
			open: []catalog.ViewOp{
				{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Other", Path2: "Else", Folder: true, Holders: []string{"t1"}, State: done},
				{ID: 2, Kind: catalog.ViewRename, Disk: "t1", Path: "Films", Path2: "Movies", Folder: true, Holders: []string{"t1"}, State: done},
			},
			looks: map[string]NodeKind{"t1:Else": NodeDir, "t1:Movies": NodeDir}, want: []int64{1, 2},
		},
		{
			// A rename journaled before its holders were (migration 0028) leaves out no disk.
			name: "a folder renamed, its holders not journaled", walkedAll: true,
			entries: []string{"t2:Films", "t1:Movies"},
			open: []catalog.ViewOp{{ID: 1, Kind: catalog.ViewRename, Disk: "t1", Path: "Films", Path2: "Movies", Folder: true,
				State: done}},
			looks: map[string]NodeKind{"t1:Movies": NodeDir},
		},
		{
			name: "a folder removed, a user's folder at its name on a disk it did not hold", walkedAll: true,
			entries: []string{"t2:Old"},
			open: []catalog.ViewOp{{ID: 1, Kind: catalog.ViewRmdir, Disk: "t1", Path: "Old", Folder: true,
				Holders: []string{"t1"}, HolderKeys: map[string]string{"t1": "5"}, State: done}},
			want: []int64{1},
		},
		{
			// A folder made leaves no disk out below it: a copy on another disk of a file deleted below it through
			// the view holds the deletion back.
			name: "a folder made, a file deleted below it whose copy another disk still holds", walkedAll: true,
			files:   []string{"t2:New/x.mkv"},
			entries: []string{"t1:New", "t2:New"},
			open: []catalog.ViewOp{
				{ID: 1, Kind: catalog.ViewMkdir, Disk: "t1", Path: "New", Folder: true, Holders: []string{"t1"}, State: done},
				{ID: 2, Kind: catalog.ViewUnlink, Disk: "t1", Path: "New/x.mkv", State: done},
			},
			looks: map[string]NodeKind{"t1:New": NodeDir}, want: []int64{1},
		},
		{
			name: "a folder made, every disk walked", walkedAll: true,
			open:  []catalog.ViewOp{{ID: 1, Kind: catalog.ViewMkdir, Disk: "t1", Path: "Films", Folder: true, State: done}},
			looks: map[string]NodeKind{"t1:Films": NodeDir}, want: []int64{1},
		},
		{
			name:  "a folder made, not every disk walked",
			open:  []catalog.ViewOp{{ID: 1, Kind: catalog.ViewMkdir, Disk: "t1", Path: "Films", Folder: true, State: done}},
			looks: map[string]NodeKind{"t1:Films": NodeDir},
		},
	} {
		t.Run(tc.name, tc.run)
	}
}

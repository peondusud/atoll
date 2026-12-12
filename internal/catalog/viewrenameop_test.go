package catalog

import (
	"slices"
	"testing"
)

// The rename of a file through Atoll's own view, on a disk whose driver has no RENAME_NOREPLACE, runs under an operation
// of ops of its own, a rename, whose id names its place in <workdir>/tmp/ (migration 0035; specs.md §9, §17.1, §21.2;
// the maintainer, 2026-12-10). It is journaled with the view's row, takes that row's state, and is the view's: no
// reprise of a command or of the daemon resolves it while the view answers for it, no pass reads it as a move of
// Atoll's own, and the folder it left is no folder Atoll emptied.

func twoDisks(t *testing.T) *testDB {
	t.Helper()
	b := openForOps(t)
	b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES
		('u1', 'a', 'ntfs', '/a', 'media', 'Atoll', 'data', 0, '[]', 'online'), ('u2', 'b', 'ntfs', '/b', 'media', 'Atoll', 'data', 1, '[]', 'online')`)
	return b
}

func plannedIDs(t *testing.T, b *testDB) (ids []int64, given []bool) {
	t.Helper()
	list, err := PlannedOps(t.Context(), b.sql())
	if err != nil {
		t.Fatal(err)
	}
	for i := range list {
		ids, given = append(ids, list[i].ID), append(given, list[i].GivenUp)
	}
	return ids, given
}

// A file's rename that asks for it journals its operation with its row, with no event, and reads it back; one that
// does not, and a folder's, journal none.
func TestAViewsRenameJournalsTheOperationItRunsUnder(t *testing.T) {
	b := twoDisks(t)
	ctx := t.Context()
	v := &ViewOp{Kind: ViewRename, Disk: "u1", Path: "F/x", Path2: "G/y", FileKey: "7", AtNS: 10, ThroughTmp: true}
	if err := BeginViewOp(ctx, b.sql(), v); err != nil {
		t.Fatal(err)
	}
	if v.RenameOp == 0 {
		t.Fatal("the rename names no operation")
	}
	got := b.text("SELECT kind || ' ' || disk_id || ' ' || CAST(path AS TEXT) || ' ' || CAST(path2 AS TEXT) || ' ' || file_key || ' ' || state || ' ' || started_ns FROM ops WHERE id = ?", v.RenameOp)
	if want := "rename u1 F/x G/y 7 planned 10"; got != want {
		t.Errorf("the operation is %q, want %q", got, want)
	}
	if n := b.count("SELECT count(*) FROM events"); n != 0 {
		t.Errorf("%d events for a rename through the view, want none", n)
	}
	open, err := OpenViewOps(ctx, b.sql())
	if err != nil || len(open) != 1 || open[0].RenameOp != v.RenameOp || open[0].OpID != 0 {
		t.Errorf("read back: %+v, %v", open, err)
	}
	for _, other := range []*ViewOp{
		// One that does not ask for it names none, whatever its caller left in the field.
		{Kind: ViewRename, Disk: "u1", Path: "F/a", Path2: "G/b", FileKey: "8", AtNS: 11, RenameOp: v.RenameOp},
		{Kind: ViewRename, Disk: "u1", Path: "F/d", Path2: "G/d", FileKey: "9", AtNS: 12, Folder: true, ThroughTmp: true, Holders: []string{"u1"}},
		{Kind: ViewLink, Disk: "u1", Path: "F/l", Path2: "G/l", FileKey: "3", AtNS: 13, ThroughTmp: true},
	} {
		if err := BeginViewOp(ctx, b.sql(), other); err != nil {
			t.Fatal(err)
		}
		if other.RenameOp != 0 {
			t.Errorf("%s of %s names operation %d, want none", other.Kind, other.Path, other.RenameOp)
		}
	}
	if n := b.count("SELECT count(*) FROM ops"); n != 1 {
		t.Errorf("%d operations of ops, want the one", n)
	}
	if n := b.count("SELECT count(*) FROM view_ops WHERE rename_op_id IS NOT NULL"); n != 1 {
		t.Errorf("%d rows of the view name an operation, want the one", n)
	}
}

// The operation takes the state the view gives its row, done or undone.
func TestAViewsRenameAndItsOperationEndTogether(t *testing.T) {
	for _, state := range []string{OpDone, OpUndone} {
		t.Run(state, func(t *testing.T) {
			b := twoDisks(t)
			ctx := t.Context()
			v := &ViewOp{Kind: ViewRename, Disk: "u1", Path: "F/x", Path2: "G/y", FileKey: "7", AtNS: 10, ThroughTmp: true}
			if err := BeginViewOp(ctx, b.sql(), v); err != nil {
				t.Fatal(err)
			}
			if err := FinishViewOp(ctx, b.sql(), v, state, false, 20); err != nil {
				t.Fatal(err)
			}
			if got := b.opState(v.RenameOp); got != state {
				t.Errorf("the operation is %s, want %s", got, state)
			}
			if got := b.text("SELECT state FROM view_ops WHERE id = ?", v.ID); got != state {
				t.Errorf("the view's row is %s, want %s", got, state)
			}
		})
	}
}

// A replacement that asks for it names two operations: the move to the trash of the copy it replaces, on that copy's
// disk, and the rename it runs under, on its own; both take its state, and an undone one loses its trash row.
func TestAReplacementNamesItsTrashAndItsRename(t *testing.T) {
	b := twoDisks(t)
	ctx := t.Context()
	v := &ViewOp{Kind: ViewReplace, Disk: "u1", Path: "F/tmp", Path2: "F/b.nfo", FileKey: "5", AtNS: 11, ThroughTmp: true}
	trash, err := BeginViewTrash(ctx, b.sql(), v, &TrashStart{Disk: "u2", Path: "F/b.nfo", FileKey: "8", Reason: "overwritten", NowNS: 11, ExpiresNS: 99})
	if err != nil {
		t.Fatal(err)
	}
	if v.RenameOp == 0 || v.RenameOp == trash.ID || v.OpID != trash.ID {
		t.Fatalf("the replacement names trash %d and rename %d, its trash being %d", v.OpID, v.RenameOp, trash.ID)
	}
	if got := b.text("SELECT kind || ' ' || disk_id FROM ops WHERE id = ?", v.RenameOp); got != "rename u1" {
		t.Errorf("the rename's operation is %q", got)
	}
	if ids, _ := plannedIDs(t, b); len(ids) != 0 {
		t.Errorf("a reprise is given %v of a replacement the view answers for", ids)
	}
	// What waits on each disk: the replacement once, on the disk of its rename and on the disk of its trash.
	for _, disk := range []string{"u1", "u2"} {
		if holds, err := ReadDiskHolds(ctx, b.sql(), disk, 0); err != nil || holds.Planned != 1 {
			t.Errorf("what waits on %s: %+v, %v; want 1", disk, holds, err)
		}
	}
	// And once where one disk holds both its operations.
	same := &ViewOp{Kind: ViewReplace, Disk: "u2", Path: "G/tmp", Path2: "G/c.nfo", FileKey: "6", AtNS: 12, ThroughTmp: true}
	both, err := BeginViewTrash(ctx, b.sql(), same, &TrashStart{Disk: "u2", Path: "G/c.nfo", FileKey: "9", Reason: "overwritten", NowNS: 12, ExpiresNS: 99})
	if err != nil {
		t.Fatal(err)
	}
	if holds, err := ReadDiskHolds(ctx, b.sql(), "u2", 0); err != nil || holds.Planned != 2 {
		t.Errorf("what waits on u2 with a replacement of its own: %+v, %v; want 2, each replacement once", holds, err)
	}
	// Its copy in the trash, its rename still to make: the replacement waits there still.
	if err := EndOps(ctx, b.sql(), []int64{both.ID}, OpDone); err != nil {
		t.Fatal(err)
	}
	if holds, err := ReadDiskHolds(ctx, b.sql(), "u2", 0); err != nil || holds.Planned != 2 {
		t.Errorf("what waits on u2, the trash of its replacement done: %+v, %v; want 2", holds, err)
	}
	if err := FinishViewOp(ctx, b.sql(), same, OpDone, false, 19); err != nil || b.opState(both.ID) != OpDone || b.opState(same.RenameOp) != OpDone {
		t.Fatalf("the replacement of one disk, done: %v, trash %s, rename %s", err, b.opState(both.ID), b.opState(same.RenameOp))
	}
	if err := FinishViewOp(ctx, b.sql(), v, OpUndone, false, 20); err != nil {
		t.Fatal(err)
	}
	if b.opState(trash.ID) != OpUndone || b.opState(v.RenameOp) != OpUndone {
		t.Errorf("undone: trash %s, rename %s", b.opState(trash.ID), b.opState(v.RenameOp))
	}
	if n := b.count("SELECT count(*) FROM trash WHERE op_id = ?", trash.ID); n != 0 {
		t.Errorf("%d trash rows of a replacement undone", n)
	}
}

// While the view answers for the rename, no reprise is given its operation, the disk counts it once, and nothing reads
// it as a move of Atoll's own; given up, it is a reprise's, and said so.
func TestAViewsRenameOperationIsTheViews(t *testing.T) {
	b := twoDisks(t)
	ctx := t.Context()
	v := &ViewOp{Kind: ViewRename, Disk: "u1", Path: "F/x", Path2: "G/y", FileKey: "7", AtNS: 10, ThroughTmp: true}
	if err := BeginViewOp(ctx, b.sql(), v); err != nil {
		t.Fatal(err)
	}
	own, err := BeginRename(ctx, b.sql(), "u1", "F/o", "G/o", "9", 12)
	if err != nil {
		t.Fatal(err)
	}
	if ids, given := plannedIDs(t, b); !slices.Equal(ids, []int64{own.ID}) || given[0] {
		t.Errorf("a reprise is given %v (given up %v), want Atoll's own rename alone", ids, given)
	}
	// The record of the folders looked at stops below Atoll's own rename, never below the view's, which came first.
	if first, err := FirstPlannedMove(ctx, b.sql()); err != nil || first != own.ID || v.RenameOp >= own.ID {
		t.Errorf("the first planned move is %d, %v; want Atoll's own, %d, the view's being %d", first, err, own.ID, v.RenameOp)
	}
	if holds, err := ReadDiskHolds(ctx, b.sql(), "u1", 0); err != nil || holds.Planned != 2 {
		t.Errorf("what waits on u1: %+v, %v; want 2, the view's rename counted once", holds, err)
	}
	// Where the journal put the file of the inode: nowhere, of the view's rename; where Atoll's own put its file.
	if err := FinishViewOp(ctx, b.sql(), v, OpDone, false, 20); err != nil {
		t.Fatal(err)
	}
	b.exec("UPDATE ops SET state = 'done' WHERE id = ?", own.ID)
	if places, err := PlacesOf(ctx, b.sql(), "u1", "7"); err != nil || len(places) != 0 {
		t.Errorf("the journal puts the file the view renamed at %q, %v; want nowhere", places, err)
	}
	if places, err := PlacesOf(ctx, b.sql(), "u1", "9"); err != nil || !slices.Equal(places, []string{"G/o"}) {
		t.Errorf("the journal puts the file Atoll renamed at %q, %v", places, err)
	}
	// The folders its own operations left: the one of Atoll's own rename, never the one a user's rename left.
	var left []string
	if err := LeftSince(ctx, b.sql(), 0, 100, func(disk, place string) { left = append(left, disk+" "+place) }); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(left, []string{"u1 F/o"}) {
		t.Errorf("the places left are %q, want that of Atoll's own rename alone", left)
	}
}

// A rename the view gave up is a reprise's, said given up; and the removal of a failed disk undoes the rename left
// planned there with its operation.
func TestAViewsRenameGivenUp(t *testing.T) {
	b := twoDisks(t)
	ctx := t.Context()
	v := &ViewOp{Kind: ViewRename, Disk: "u1", Path: "F/x", Path2: "G/y", FileKey: "7", AtNS: 10, ThroughTmp: true}
	if err := BeginViewOp(ctx, b.sql(), v); err != nil {
		t.Fatal(err)
	}
	// A replacement whose rename is u2's and whose copy went to the trash of u1.
	across := &ViewOp{Kind: ViewReplace, Disk: "u2", Path: "F/tmp", Path2: "F/b.nfo", FileKey: "5", AtNS: 11, ThroughTmp: true}
	trash, err := BeginViewTrash(ctx, b.sql(), across, &TrashStart{Disk: "u1", Path: "F/b.nfo", FileKey: "8", Reason: "overwritten", NowNS: 11, ExpiresNS: 99})
	if err != nil {
		t.Fatal(err)
	}
	b.exec("UPDATE disks SET state = 'failed' WHERE id = 'u1'")
	n, err := DropPlannedOn(ctx, b.sql(), "u1", 30)
	if err != nil || n != 2 {
		t.Fatalf("dropped %d, %v; want 2: the rename's operation and the replacement's trash", n, err)
	}
	if b.opState(v.RenameOp) != OpUndone || b.text("SELECT state FROM view_ops WHERE id = ?", v.ID) != OpUndone {
		t.Error("the rename left planned on the disk taken out is not undone with its operation")
	}
	if b.opState(trash.ID) != OpUndone || b.text("SELECT state FROM view_ops WHERE id = ?", across.ID) != OpUndone {
		t.Error("the replacement whose trash was on the disk taken out is not undone")
	}
	// Its rename on u2 is no longer the view's: planned, a reprise's, given up.
	if ids, given := plannedIDs(t, b); !slices.Equal(ids, []int64{across.RenameOp}) || !given[0] {
		t.Errorf("a reprise is given %v (given up %v), want the replacement's rename on u2, given up", ids, given)
	}
}

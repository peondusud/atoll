package catalog

import (
	"slices"
	"strings"
	"testing"
)

// A replacement through the view whose rename's disk held no copy at the new name sends the copy presented to the
// trash on the disk it is presented from (specs.md §9, §21.2; the maintainer's decision 8 of 2026-12-09): its row
// names the rename's disk, and the operation of ops it names says where the copy went, read back as OpDisk. It is an
// operation of the view on either disk; and undone with a warning, its event names the disk of the trash.
func TestAReplacementAcrossTwoDisks(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES
		('u1', 'a', 'ext4', '/a', 'media', 'Atoll', 'data', 0, '[]', 'online'), ('u2', 'b', 'ext4', '/b', 'media', 'Atoll', 'data', 1, '[]', 'online')`)

	across := &ViewOp{Kind: ViewReplace, Disk: "u1", Path: "F/tmp", Path2: "F/b.nfo", FileKey: "5", AtNS: 15}
	if _, err := BeginViewTrash(ctx, b.sql(), across, &TrashStart{Disk: "u2", Path: "F/b.nfo", FileKey: "8", Reason: "overwritten", NowNS: 15, ExpiresNS: 99}); err != nil {
		t.Fatal(err)
	}
	if across.OpDisk != "u2" || across.TrashDisk() != "u2" {
		t.Errorf("as journaled, the copy went to the trash of %q, %q", across.OpDisk, across.TrashDisk())
	}
	same := &ViewOp{Kind: ViewReplace, Disk: "u1", Path: "F/tmp2", Path2: "F/c.nfo", FileKey: "6", AtNS: 16}
	if _, err := BeginViewTrash(ctx, b.sql(), same, &TrashStart{Disk: "u1", Path: "F/c.nfo", FileKey: "9", Reason: "overwritten", NowNS: 16, ExpiresNS: 99}); err != nil {
		t.Fatal(err)
	}
	renamed := &ViewOp{Kind: ViewRename, Disk: "u1", Path: "F/x", Path2: "F/y", FileKey: "7", AtNS: 17}
	if err := BeginViewOp(ctx, b.sql(), renamed); err != nil {
		t.Fatal(err)
	}

	open, err := OpenViewOps(ctx, b.sql())
	if err != nil || len(open) != 3 {
		t.Fatalf("open: %+v, %v", open, err)
	}
	for i, want := range []struct{ disk, op, trash string }{{"u1", "u2", "u2"}, {"u1", "u1", "u1"}, {"u1", "", "u1"}} {
		if v := &open[i]; v.Disk != want.disk || v.OpDisk != want.op || v.TrashDisk() != want.trash {
			t.Errorf("operation %d read back on %q, its operation of ops on %q, its trash on %q; want %+v", v.ID, v.Disk, v.OpDisk, v.TrashDisk(), want)
		}
	}

	for _, tc := range []struct {
		disk  string
		since int64
		want  []int64
	}{
		{"u2", 15, []int64{across.ID}},
		{"u2", 16, []int64{}},
		{"u1", 15, []int64{across.ID, same.ID, renamed.ID}},
		{"u1", 17, []int64{renamed.ID}},
	} {
		on, err := ViewOpsOnSince(ctx, b.sql(), tc.disk, tc.since)
		if err != nil || !slices.Equal(idsOf(on), tc.want) {
			t.Errorf("the view's operations on %s since %d: %v, %v; want %v", tc.disk, tc.since, idsOf(on), err, tc.want)
		}
	}

	// A move of the view names an operation of ops on the disk it leaves, once its part is at its name: no trash of
	// a replacement, it is an operation of the disk it goes to alone, where its row says.
	moved := &ViewOp{Disk: "u1", Disk2: "u2", Path: "F/new.mkv", FileKey: "17", AtNS: 18}
	if _, err := BeginViewMove(ctx, b.sql(), moved); err != nil {
		t.Fatal(err)
	}
	if _, err := ViewMoveTrash(ctx, b.sql(), moved, &TrashStart{Disk: "u2", Path: "F/new.mkv", FileKey: "18", Reason: ReasonSurplus, NowNS: 19, ExpiresNS: 99}); err != nil {
		t.Fatal(err)
	}
	if open, err = OpenViewOps(ctx, b.sql()); err != nil || len(open) != 4 || open[3].OpDisk != "u2" || open[3].TrashDisk() != "u1" {
		t.Fatalf("the move read back: %+v, %v", open, err)
	}
	if on, err := ViewOpsOnSince(ctx, b.sql(), "u2", 0); err != nil || !slices.Equal(idsOf(on), []int64{across.ID}) {
		t.Errorf("the view's operations on u2, a move leaving it: %v, %v; want %v", idsOf(on), err, []int64{across.ID})
	}
	if on, err := ViewOpsOnSince(ctx, b.sql(), "u1", 18); err != nil || !slices.Equal(idsOf(on), []int64{moved.ID}) {
		t.Errorf("the view's operations on u1 since the move: %v, %v; want %v", idsOf(on), err, []int64{moved.ID})
	}

	if err := FinishViewOp(ctx, b.sql(), across, OpUndone, true, 20); err != nil {
		t.Fatal(err)
	}
	var data string
	if err := b.db.QueryRowContext(ctx, "SELECT data FROM events WHERE kind = 'op-undone'").Scan(&data); err != nil || !strings.Contains(data, `"disk":"u2"`) {
		t.Errorf("the event of the replacement undone: %s, %v", data, err)
	}
	if b.opState(across.OpID) != OpUndone || b.opState(same.OpID) != OpPlanned {
		t.Errorf("the operations of ops: %s, %s", b.opState(across.OpID), b.opState(same.OpID))
	}
	var trashed int
	if err := b.db.QueryRowContext(ctx, "SELECT count(*) FROM trash WHERE disk_id = 'u2' AND CAST(lpath AS TEXT) = 'F/b.nfo'").Scan(&trashed); err != nil || trashed != 0 {
		t.Errorf("the trash rows of u2 for the copy once its replacement is undone: %d, %v", trashed, err)
	}
}

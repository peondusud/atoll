package catalog

import (
	"database/sql"
	"slices"
	"testing"
)

// The maintainer's remedy (a) of 2026-12-10 (specs.md §17.2, §21.2, §25): an operation of Atoll's own view left planned
// that needs a failed disk atoll disk remove takes out is given up there, undone in the catalog, as nothing reads that
// disk again and no reprise of the view would ever end it: it held the folders' gate closed at its names for good.
// What it journaled in ops on a disk that stays is no longer the view's: a move to the trash and a part stay planned,
// for the reprise of a command or of the daemon, which puts the copy back; a purge is undone, never run, and the move
// to the trash it was to end planned again, for its entry to go back too. What the view left planned on another disk
// stays the view's.
func TestARemovalGivesUpWhatTheViewLeftPlanned(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES
		('u1', 'a', 'ext4', '/a', 'media', 'Atoll', 'data', 0, '[]', 'failed'), ('u2', 'b', 'ext4', '/b', 'media', 'Atoll', 'data', 1, '[]', 'online')`)
	begin := func(v *ViewOp) *ViewOp {
		t.Helper()
		if err := BeginViewOp(ctx, b.sql(), v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	// A rename the view left planned on u1, which names no operation of ops.
	renamed := begin(&ViewOp{Kind: ViewRename, Disk: "u1", Path: "F/x", Path2: "F/y", FileKey: "7", AtNS: 10})
	// A replacement whose rename is u1's, and whose copy went to the trash of u2, which presented the new name.
	across := &ViewOp{Kind: ViewReplace, Disk: "u1", Path: "F/tmp", Path2: "F/b.nfo", FileKey: "5", AtNS: 11}
	put, err := BeginViewTrash(ctx, b.sql(), across, &TrashStart{Disk: "u2", Path: "F/b.nfo", FileKey: "8", Reason: "overwritten", NowNS: 11, ExpiresNS: 99})
	if err != nil {
		t.Fatal(err)
	}
	// A file moved to u1, at its name there, whose copy left on u2 is in its trash, about to be purged.
	moved := &ViewOp{Disk: "u1", Disk2: "u2", Path: "F/new.mkv", FileKey: "17", AtNS: 12}
	if _, err := BeginViewMove(ctx, b.sql(), moved); err != nil {
		t.Fatal(err)
	}
	trashed, err := ViewMoveTrash(ctx, b.sql(), moved, &TrashStart{Disk: "u2", Path: "F/new.mkv", FileKey: "17", Reason: ReasonSurplus, NowNS: 13, ExpiresNS: 99})
	if err != nil {
		t.Fatal(err)
	}
	purge, err := ViewMovePurge(ctx, b.sql(), moved, trashed, 14)
	if err != nil {
		t.Fatal(err)
	}
	// Another moved to u1, whose copy left on u2 found no room in its trash, and was to be removed at its path.
	here := &ViewOp{Disk: "u1", Disk2: "u2", Path: "F/here.mkv", FileKey: "21", AtNS: 14}
	if _, err := BeginViewMove(ctx, b.sql(), here); err != nil {
		t.Fatal(err)
	}
	noRoom, err := ViewMoveTrash(ctx, b.sql(), here, &TrashStart{Disk: "u2", Path: "F/here.mkv", FileKey: "21", Reason: ReasonSurplus, NowNS: 14, ExpiresNS: 99})
	if err != nil {
		t.Fatal(err)
	}
	removal, err := ViewMoveRemoveHere(ctx, b.sql(), here, noRoom, 14)
	if err != nil {
		t.Fatal(err)
	}
	// A file that leaves u1 for u2, its part on u2 not at its name yet.
	leaving := &ViewOp{Disk: "u2", Disk2: "u1", Path: "F/big.mkv", FileKey: "18", AtNS: 15}
	part, err := BeginViewMove(ctx, b.sql(), leaving)
	if err != nil {
		t.Fatal(err)
	}
	// A deletion through the view on u1, whose move to the trash is u1's, and a move of Atoll's own there.
	deleted := &ViewOp{Kind: ViewUnlink, Disk: "u1", Path: "F/d.mkv", FileKey: "19", AtNS: 16}
	gone, err := BeginViewTrash(ctx, b.sql(), deleted, &TrashStart{Disk: "u1", Path: "F/d.mkv", FileKey: "19", Reason: "deleted", NowNS: 16, ExpiresNS: 99})
	if err != nil {
		t.Fatal(err)
	}
	own, err := BeginTrash(ctx, b.sql(), &TrashStart{Disk: "u1", Path: "F/e.mkv", FileKey: "20", Size: sql.NullInt64{Int64: 1, Valid: true}, Hash: make([]byte, 32),
		Reason: "deleted", NowNS: 17, ExpiresNS: 99})
	if err != nil {
		t.Fatal(err)
	}
	// And a rename the view left planned on u2 alone.
	other := begin(&ViewOp{Kind: ViewRename, Disk: "u2", Path: "G/x", Path2: "G/y", FileKey: "9", AtNS: 18})

	// What waits on u1 counts the view's own: two operations of ops there, and the five of the view that need it.
	holds, err := ReadDiskHolds(ctx, b.sql(), "u1", 0)
	if err != nil || holds.Planned != 7 {
		t.Fatalf("operations that wait on u1: %+v, %v; want 7", holds, err)
	}
	if holds, err = ReadDiskHolds(ctx, b.sql(), "u2", 0); err != nil || holds.Planned != 5 {
		t.Errorf("operations that wait on u2: %+v, %v; want 5: its four of ops, each the view's, counted once, and its rename", holds, err)
	}
	if planned, err := PlannedOps(ctx, b.sql()); err != nil || len(planned) != 1 || planned[0].ID != own.ID || planned[0].GivenUp {
		t.Fatalf("before the removal, a command's reprise has Atoll's own move alone: %+v, %v", planned, err)
	}

	n, err := DropPlannedOn(ctx, b.sql(), "u1", 30)
	if err != nil || n != 7 {
		t.Fatalf("dropped %d, %v; want 7", n, err)
	}
	states := func() map[int64]string {
		out := map[int64]string{}
		rows, err := b.db.QueryContext(ctx, "SELECT id, state FROM view_ops")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id int64
			var state string
			if err := rows.Scan(&id, &state); err != nil {
				t.Fatal(err)
			}
			out[id] = state
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}()
	for _, v := range []*ViewOp{renamed, across, moved, here, leaving, deleted} {
		if states[v.ID] != OpUndone {
			t.Errorf("the view's %s of %q: %s, want it undone", v.Kind, v.Path, states[v.ID])
		}
	}
	if states[other.ID] != OpPlanned {
		t.Errorf("the view's rename on u2: %s, want it planned still", states[other.ID])
	}
	for _, tc := range []struct {
		what string
		id   int64
		want string
	}{
		{"the trash of the replacement's copy, on u2", put.ID, OpPlanned},
		{"the purge of the copy the move left, on u2", purge.ID, OpUndone},
		{"the trash of the copy the move left, on u2, which the purge was to end", trashed.ID, OpPlanned},
		{"the removal at its path of the copy the other move left, on u2", removal.ID, OpUndone},
		{"the trash that found no room, on u2, undone before", noRoom.ID, OpUndone},
		{"the part of the move that left u1, on u2", part.ID, OpPlanned},
		{"the trash of the view's deletion, on u1", gone.ID, OpUndone},
		{"the move of Atoll's own, on u1", own.ID, OpUndone},
	} {
		if got := b.opState(tc.id); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.what, got, tc.want)
		}
	}
	// The entries on u2 stay: the copy the replacement sent there, for its reprise, and the one the move left, unpurged.
	var entries int
	if err := b.db.QueryRowContext(ctx, "SELECT count(*) FROM trash WHERE disk_id = 'u2'").Scan(&entries); err != nil || entries != 2 {
		t.Errorf("entries of u2's trash: %d, %v; want 2", entries, err)
	}
	if err := b.db.QueryRowContext(ctx, "SELECT count(*) FROM trash WHERE disk_id = 'u1'").Scan(&entries); err != nil || entries != 0 {
		t.Errorf("entries of u1's trash: %d, %v; want none", entries, err)
	}
	var events int
	if err := b.db.QueryRowContext(ctx, "SELECT count(*) FROM events WHERE kind = 'op-undone'").Scan(&events); err != nil || events != 4 {
		t.Errorf("op-undone events: %d, %v; want 4: the two of u1, the purge and the removal at its path", events, err)
	}

	// The view no longer answers for them: its journal holds its rename on u2 alone, and the gate's names with it.
	open, err := OpenViewOps(ctx, b.sql())
	if err != nil || !slices.Equal(idsOf(open), []int64{other.ID}) {
		t.Errorf("the view's open operations: %v, %v; want %d alone", idsOf(open), err, other.ID)
	}
	// What stays planned on u2 is a command's or the daemon's to resolve, marked as given up.
	planned, err := PlannedOps(ctx, b.sql())
	if err != nil || len(planned) != 3 || planned[0].ID != put.ID || planned[1].ID != trashed.ID || planned[2].ID != part.ID ||
		!planned[0].GivenUp || !planned[1].GivenUp || !planned[2].GivenUp || planned[0].Kind != OpTrash || planned[0].Disk != "u2" ||
		planned[1].Kind != OpTrash || planned[1].Path2 != purge.Path2 || planned[2].Kind != OpCreate {
		t.Errorf("a command's reprise has %+v, %v; want the trashes %d and %d and the part %d, given up", planned, err, put.ID, trashed.ID, part.ID)
	}
	// And a move of Atoll's own of that copy is planned, for what would write to it.
	if is, err := MovePlannedAt(ctx, b.sql(), "u2", "F/b.nfo"); err != nil || !is {
		t.Errorf("a move of Atoll's own planned at F/b.nfo on u2: %v, %v", is, err)
	}
	if holds, err = ReadDiskHolds(ctx, b.sql(), "u1", 0); err != nil || holds.Planned != 0 {
		t.Errorf("operations that wait on u1 once dropped: %+v, %v", holds, err)
	}
	if n, err := DropPlannedOn(ctx, b.sql(), "u1", 31); err != nil || n != 0 {
		t.Errorf("dropped again: %d, %v", n, err)
	}
}

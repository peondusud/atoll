package catalog

import (
	"maps"
	"math"
	"slices"
	"testing"
)

// A folder's rename through the view journals the disks that held the folder, each once, in byte order, in the
// transaction of its row, and OpenViewOps gives them back; so does a folder made, its disk, since migration 0034
// ("keyed-left"); any other operation journals none, and is held on every disk, as a folder's rename from before
// migration 0028 is (specs.md §9, §21.2; the maintainer's remedy of 2026-12-04, "Journal the holders"). Once a pass took
// a rename in, the view's open operations leave it out, its holders with it, and its rows stay.
func TestAFolderRenameOfTheViewJournalsItsHolders(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	journal := func(v *ViewOp) {
		t.Helper()
		v.AtNS = 10
		if err := BeginViewOp(ctx, b.sql(), v); err != nil {
			t.Fatal(err)
		}
	}
	file := &ViewOp{Kind: ViewRename, Disk: "u2", Path: "Shows/D/x.mkv", Path2: "Shows/D/y.mkv", FileKey: "7", Holders: []string{"u2"}}
	folder := &ViewOp{Kind: ViewRename, Disk: "u3", Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "5", Holders: []string{"u3", "u1", "u3"}}
	made := &ViewOp{Kind: ViewMkdir, Disk: "u1", Path: "Shows/F", Folder: true, Holders: []string{"u1"}}
	journal(file)
	journal(folder)
	journal(made)
	if got := b.count("SELECT count(*) FROM view_holders"); got != 3 {
		t.Errorf("the journal holds %d holders, not the folder's two and the folder made's one", got)
	}
	open, err := OpenViewOps(ctx, b.sql())
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 3 {
		t.Fatalf("the view has %d operations open, not 3", len(open))
	}
	if open[0].Holders != nil || !slices.Equal(open[2].Holders, []string{"u1"}) {
		t.Errorf("a file's rename has holders %v, a folder made %v, not none and [u1]", open[0].Holders, open[2].Holders)
	}
	if got := open[1].Holders; !slices.Equal(got, []string{"u1", "u3"}) {
		t.Errorf("the folder's rename has holders %v, not [u1 u3]", got)
	}
	for disk, want := range map[string]bool{"u1": true, "u2": false, "u3": true} {
		if got := open[1].HeldOn(disk); got != want {
			t.Errorf("the folder's rename held on %s: %v, not %v", disk, got, want)
		}
	}
	if !open[0].HeldOn("u9") {
		t.Error("an operation that journaled no holders is not held on every disk")
	}

	if err := TakeViewOps(ctx, b.sql(), []int64{folder.ID}, 20); err != nil {
		t.Fatal(err)
	}
	if open, err = OpenViewOps(ctx, b.sql()); err != nil {
		t.Fatal(err)
	}
	if len(open) != 2 || open[0].ID != file.ID || open[1].ID != made.ID || open[0].Holders != nil || len(open[1].Holders) != 1 {
		t.Errorf("past the take-in, the view's open operations are %+v", open)
	}
	if got := b.count("SELECT count(*) FROM view_holders WHERE view_op_id = ?", folder.ID); got != 2 {
		t.Errorf("past the take-in, the journal holds %d of the folder's holders, not 2", got)
	}
}

// The view journals each holder's folder by its inode before it renames it there, while the rename is planned, and
// OpenViewOps gives the keys back with the holders: none for a holder not keyed yet, as for a rename from before
// migration 0029; a rename no longer planned keeps the keys it had (specs.md §9, §21.2; conformance/models/README.md,
// flaw 42, the maintainer's remedy of 2026-12-05, "holder-keys").
func TestAFolderRenameOfTheViewKeysEachHolderBeforeItsRename(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	folder := &ViewOp{Kind: ViewRename, Disk: "u1", Path: "Shows/D", Path2: "Shows/E", Folder: true, Holders: []string{"u1", "u2", "u3"}, AtNS: 10}
	if err := BeginViewOp(ctx, b.sql(), folder); err != nil {
		t.Fatal(err)
	}
	keys := func() map[string]string {
		t.Helper()
		open, err := OpenViewOps(ctx, b.sql())
		if err != nil {
			t.Fatal(err)
		}
		if len(open) != 1 {
			t.Fatalf("the view has %d operations open, not 1", len(open))
		}
		return open[0].HolderKeys
	}
	if got := keys(); got != nil {
		t.Errorf("a holder is keyed before the view looked at it: %v", got)
	}
	for disk, key := range map[string]string{"u1": "11", "u3": "33"} {
		if err := KeyViewHolder(ctx, b.sql(), folder.ID, disk, key); err != nil {
			t.Fatal(err)
		}
	}
	if err := KeyViewHolder(ctx, b.sql(), folder.ID, "u9", "99"); err != nil {
		t.Fatal(err)
	}
	if got := keys(); len(got) != 2 || got["u1"] != "11" || got["u3"] != "33" {
		t.Errorf("the holders' keys are %v, not u1 11 and u3 33", got)
	}
	if got := b.count("SELECT count(*) FROM view_holders WHERE view_op_id = ?", folder.ID); got != 3 {
		t.Errorf("keying a disk that is no holder made a row: %d rows", got)
	}
	if err := FinishViewOp(ctx, b.sql(), folder, OpDone, false, 20); err != nil {
		t.Fatal(err)
	}
	if err := KeyViewHolder(ctx, b.sql(), folder.ID, "u2", "22"); err != nil {
		t.Fatal(err)
	}
	if got := keys(); len(got) != 2 || got["u2"] != "" {
		t.Errorf("a holder is keyed once the rename is done: %v", got)
	}
}

// The view keys the folder it makes, on its disk, and the folder each holder holds at the name it removes, as it keys a
// folder's rename (KeyViewHolder): ViewMadeKey gives the key of the last make at a name on a disk that keyed one, not
// undone, which a removal that holds no handle on that disk keys there; and a folder's removal finished takes the disk's
// entry at its name only where the entry records the folder removed, or none (specs.md §9, §21.2; conformance/models/
// README.md, flaw 54 and observation 13, the maintainer's remedy of 2026-12-08, "keyed-left").
func TestTheViewKeysTheFoldersItMakesAndRemoves(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	journal := func(v *ViewOp, key, state string) {
		t.Helper()
		v.AtNS = 10
		if err := BeginViewOp(ctx, b.sql(), v); err != nil {
			t.Fatal(err)
		}
		if key != "" {
			if err := KeyViewHolder(ctx, b.sql(), v.ID, v.Disk, key); err != nil {
				t.Fatal(err)
			}
		}
		if state != OpPlanned {
			if err := FinishViewOp(ctx, b.sql(), v, state, false, 20); err != nil {
				t.Fatal(err)
			}
		}
	}
	mkdir := func(disk string) *ViewOp {
		return &ViewOp{Kind: ViewMkdir, Disk: disk, Path: "Shows/D", Folder: true, Holders: []string{disk}}
	}
	journal(mkdir("u1"), "11", OpDone)
	journal(mkdir("u2"), "21", OpDone)
	journal(mkdir("u1"), "13", OpPlanned)
	open, err := OpenViewOps(ctx, b.sql())
	if err != nil {
		t.Fatal(err)
	}
	if got := open[len(open)-1]; !slices.Equal(got.Holders, []string{"u1"}) || got.HolderKeys["u1"] != "13" {
		t.Errorf("the make planned holds %v, keyed %v", got.Holders, got.HolderKeys)
	}

	removal := &ViewOp{Kind: ViewRmdir, Disk: "u1", Path: "Shows/D", Folder: true, Holders: []string{"u2", "u1"}}
	journal(removal, "", OpPlanned)
	for disk, key := range map[string]string{"u1": "13", "u2": "21"} {
		if err := KeyViewHolder(ctx, b.sql(), removal.ID, disk, key); err != nil {
			t.Fatal(err)
		}
	}
	if open, err = OpenViewOps(ctx, b.sql()); err != nil {
		t.Fatal(err)
	}
	got := open[len(open)-1]
	if got.ID != removal.ID || !slices.Equal(got.Holders, []string{"u1", "u2"}) || got.HolderKeys["u1"] != "13" || got.HolderKeys["u2"] != "21" {
		t.Errorf("the removal's holders are %v, keyed %v", got.Holders, got.HolderKeys)
	}

	b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES ('u1', 'a', 'ext4', '/a', 'media', 'Atoll', 'data', 0, '[]', 'online')`)
	for _, tc := range []struct {
		entry string
		stays bool
	}{{"5", true}, {"13", false}, {"", false}} {
		b.exec("DELETE FROM entries")
		b.exec("INSERT INTO entries(lpath, disk_id, kind, created_by, file_key) VALUES (?, 'u1', 'dir', 'user', NULLIF(?, ''))", []byte("Shows/D"), tc.entry)
		op, err := BeginRmdir(ctx, b.sql(), "u1", "Shows/D", "13", 30)
		if err != nil {
			t.Fatal(err)
		}
		if err := FinishRmdir(ctx, b.sql(), op); err != nil {
			t.Fatal(err)
		}
		if got := b.count("SELECT count(*) FROM entries") == 1; got != tc.stays {
			t.Errorf("an entry that records %q stays: %v, not %v", tc.entry, got, tc.stays)
		}
	}
}

// keyed-left (the maintainer's remedy of 2026-12-08, conformance/models/README.md, flaw 54): the folder a removal of the
// view keys on a disk it holds no handle on is the one the journal last put at its name on that disk, by a make there or
// a folder's rename onto it, unless a removal there or a folder's rename from it took a folder away since; else the
// disk's entry's, but for a folder the view took away from that name; and the entry's where it records a folder born
// after the view put its own there, a user's. Operations undone, journaled from the removal on, or of another disk or
// name play no part. Before, the last make alone, else the entry's: a rename onto the name, a removal there or a user's
// folder recorded since left its key stale, and the folder stayed, the removal held for good.
func TestTheKeyOfAFolderLeftFollowsTheJournal(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES ('u1', 'a', 'ext4', '/a', 'media', 'Atoll', 'data', 0, '[]', 'online')`)
	var at int64
	journal := func(v *ViewOp, keys map[string]string, state string) int64 {
		t.Helper()
		at += 10
		v.AtNS, v.Folder = at, true
		if err := BeginViewOp(ctx, b.sql(), v); err != nil {
			t.Fatal(err)
		}
		for _, disk := range slices.Sorted(maps.Keys(keys)) {
			if err := KeyViewHolder(ctx, b.sql(), v.ID, disk, keys[disk]); err != nil {
				t.Fatal(err)
			}
		}
		if state != OpPlanned {
			if err := FinishViewOp(ctx, b.sql(), v, state, false, at+1); err != nil {
				t.Fatal(err)
			}
		}
		return v.ID
	}
	entry := func(key string, born int64) {
		t.Helper()
		b.exec("DELETE FROM entries")
		b.exec("INSERT INTO entries(lpath, disk_id, kind, created_by, file_key, btime_ns) VALUES (?, 'u1', 'dir', 'user', ?, NULLIF(?, 0))", []byte("Shows/D"), key, born)
	}
	left := func(what string, before int64, want string) {
		t.Helper()
		got, err := ViewLeftKey(ctx, b.sql(), before, "u1", "Shows/D")
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: the folder left is %q, not %q", what, got, want)
		}
	}
	const now = math.MaxInt64
	left("no operation, no entry", now, "")
	entry("5", 0)
	left("no operation", now, "5")
	journal(&ViewOp{Kind: ViewMkdir, Disk: "u1", Path: "Shows/D", Holders: []string{"u1"}}, map[string]string{"u1": "11"}, OpDone)
	left("a make, the entry recording another folder of no creation time", now, "11")
	entry("5", 5)
	left("a make, the entry recording a folder born before it", now, "11")
	entry("5", 15)
	left("a make, the entry recording a folder born after it, a user's", now, "5")
	entry("11", 0)
	journal(&ViewOp{Kind: ViewMkdir, Disk: "u1", Path: "Shows/D", Holders: []string{"u1"}}, map[string]string{"u1": "12"}, OpUndone)
	journal(&ViewOp{Kind: ViewMkdir, Disk: "u2", Path: "Shows/D", Holders: []string{"u2"}}, map[string]string{"u2": "21"}, OpDone)
	journal(&ViewOp{Kind: ViewMkdir, Disk: "u1", Path: "Shows/E", Holders: []string{"u1"}}, map[string]string{"u1": "15"}, OpDone)
	journal(&ViewOp{Kind: ViewMkdir, Disk: "u1", Path: "Shows/D", Holders: []string{"u1"}}, nil, OpDone)
	left("past a make undone, one of another disk, one at another name and one that keyed nothing", now, "11")
	removed := journal(&ViewOp{Kind: ViewRmdir, Disk: "u1", Path: "Shows/D", Holders: []string{"u1", "u2"}}, map[string]string{"u1": "11", "u2": "21"}, OpDone)
	left("a removal journaled from then on", removed, "11")
	left("a removal took the folder made away, the entry recording it", now, "")
	entry("5", 0)
	left("a removal took the folder made away, the entry recording another", now, "5")
	journal(&ViewOp{Kind: ViewRename, Disk: "u1", Path: "Shows/E", Path2: "Shows/D", Holders: []string{"u1"}}, map[string]string{"u1": "15"}, OpDone)
	left("a folder's rename onto the name", now, "15")
	journal(&ViewOp{Kind: ViewRename, Disk: "u1", Path: "Shows/D", Path2: "Shows/F", Holders: []string{"u1"}}, map[string]string{"u1": "15"}, OpDone)
	entry("15", 0)
	left("a folder's rename from the name, the entry recording the folder it took away", now, "")
	entry("5", 0)
	left("a folder's rename from the name, the entry recording another", now, "5")
	journal(&ViewOp{Kind: ViewRename, Disk: "u1", Path: "Shows/F", Path2: "Shows/D", Holders: []string{"u1"}}, map[string]string{"u1": "15"}, OpDone)
	entry("15", 0)
	left("a folder taken away, then brought back", now, "15")
	journal(&ViewOp{Kind: ViewMkdir, Disk: "u1", Path: "Shows/D", Holders: []string{"u1"}}, map[string]string{"u1": "13"}, OpPlanned)
	left("a make planned that keyed its folder", now, "13")
}

package catalog

import "testing"

// The key a pass's rename of a folder between two names on a disk must find is the one the last folder's rename of the
// view between those names, done, keyed for that disk, taken in or not: none for a disk it did not key, nor without
// such a rename, an undone one or a file's left out (conformance/models/README.md, flaw 48, "keyed-rename").
func TestTheKeyOfAFolderIsTheLastRenameOfTheViewsBetweenItsNames(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	for _, id := range []string{"u1", "u2", "u3"} {
		b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES (?, ?, 'ext4', ?, 'media', 'Atoll', 'data', 0, '[]', 'online')`,
			id, id, "/"+id)
	}
	at := int64(10)
	journal := func(v *ViewOp, state string, keys map[string]string) {
		t.Helper()
		v.Disk, v.AtNS = "u1", at
		at++
		if err := BeginViewOp(ctx, b.sql(), v); err != nil {
			t.Fatal(err)
		}
		for disk, key := range keys {
			if err := KeyViewHolder(ctx, b.sql(), v.ID, disk, key); err != nil {
				t.Fatal(err)
			}
		}
		if state != OpPlanned {
			if err := FinishViewOp(ctx, b.sql(), v, state, false, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	key := func(disk, from, to string) string {
		t.Helper()
		got, err := ViewFolderKey(ctx, b.sql(), disk, from, to)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	holders := []string{"u1", "u2", "u3"}
	if got := key("u1", "Shows/D", "Shows/E"); got != "" {
		t.Errorf("no rename journaled, key %q", got)
	}
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "5", Holders: holders},
		OpDone, map[string]string{"u1": "5", "u2": "6"})
	b.exec("UPDATE view_ops SET taken_ns = 20")
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "7", Holders: holders},
		OpDone, map[string]string{"u1": "7"})
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "8", Holders: holders},
		OpUndone, map[string]string{"u1": "8", "u2": "9"})
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "10", Holders: holders},
		OpPlanned, map[string]string{"u1": "10", "u2": "11"})
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/D", Path2: "Shows/E", FileKey: "12"}, OpDone, nil)
	journal(&ViewOp{Kind: ViewRename, Path: "Shows/E", Path2: "Shows/D", Folder: true, FileKey: "7", Holders: holders},
		OpDone, map[string]string{"u1": "7", "u2": "13"})
	for _, tc := range []struct{ disk, from, to, want string }{
		{"u1", "Shows/D", "Shows/E", "7"},
		{"u2", "Shows/D", "Shows/E", ""},
		{"u3", "Shows/D", "Shows/E", ""},
		{"u2", "Shows/E", "Shows/D", "13"},
		{"u1", "Shows/D", "Shows/F", ""},
	} {
		if got := key(tc.disk, tc.from, tc.to); got != tc.want {
			t.Errorf("%s, %s to %s: key %q, want %q", tc.disk, tc.from, tc.to, got, tc.want)
		}
	}
}

// On a holder the last folder's rename of the view between two names never keyed, of one that keyed another holder,
// done, taken in or not, a pass reads as born after it a folder born after that rename was journaled: that time it
// gives; none on a holder it keyed, on a disk it did not hold, without such a rename, or when it keyed no holder at all
// (conformance/models/README.md, flaw 47, the maintainer's remedy of 2026-12-06, "born-after").
func TestAHolderTheViewNeverKeyedGetsTheTimeItsRenameWasJournaled(t *testing.T) {
	b := openForOps(t)
	ctx := t.Context()
	for _, id := range []string{"u1", "u2", "u3", "u4"} {
		b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES (?, ?, 'ext4', ?, 'media', 'Atoll', 'data', 0, '[]', 'online')`,
			id, id, "/"+id)
	}
	journal := func(v *ViewOp, at int64, state string, keys map[string]string) {
		t.Helper()
		v.Kind, v.Disk, v.AtNS = ViewRename, "u1", at
		if err := BeginViewOp(ctx, b.sql(), v); err != nil {
			t.Fatal(err)
		}
		for _, disk := range []string{"u1", "u2", "u3"} {
			if key := keys[disk]; key != "" {
				if err := KeyViewHolder(ctx, b.sql(), v.ID, disk, key); err != nil {
					t.Fatal(err)
				}
			}
		}
		if state != OpPlanned {
			if err := FinishViewOp(ctx, b.sql(), v, state, false, at+1); err != nil {
				t.Fatal(err)
			}
		}
	}
	holders := []string{"u1", "u2", "u3"}
	journal(&ViewOp{Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "5", Holders: holders}, 10, OpDone,
		map[string]string{"u1": "5"})
	b.exec("UPDATE view_ops SET taken_ns = 20")
	journal(&ViewOp{Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "7", Holders: holders}, 30, OpDone,
		map[string]string{"u1": "7"})
	journal(&ViewOp{Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "8", Holders: holders}, 40, OpUndone,
		map[string]string{"u1": "8"})
	journal(&ViewOp{Path: "Shows/D", Path2: "Shows/E", Folder: true, FileKey: "9", Holders: holders}, 50, OpPlanned,
		map[string]string{"u1": "9"})
	journal(&ViewOp{Path: "Shows/D", Path2: "Shows/E", FileKey: "10"}, 60, OpDone, nil)
	journal(&ViewOp{Path: "Shows/D", Path2: "Shows/F", Folder: true, FileKey: "11", Holders: holders}, 70, OpDone, nil)
	journal(&ViewOp{Path: "Shows/E", Path2: "Shows/D", Folder: true, FileKey: "7", Holders: holders}, 80, OpDone,
		map[string]string{"u2": "12"})
	for _, tc := range []struct {
		disk, from, to string
		want           int64
		unkeyed        bool
	}{
		{"u2", "Shows/D", "Shows/E", 30, true},
		{"u3", "Shows/D", "Shows/E", 30, true},
		{"u1", "Shows/D", "Shows/E", 0, false},
		{"u4", "Shows/D", "Shows/E", 0, false},
		{"u2", "Shows/D", "Shows/F", 0, false},
		{"u1", "Shows/E", "Shows/D", 80, true},
		{"u2", "Shows/E", "Shows/D", 0, false},
		{"u1", "Shows/D", "Shows/G", 0, false},
	} {
		got, unkeyed, err := ViewFolderUnkeyedSince(ctx, b.sql(), tc.disk, tc.from, tc.to)
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want || unkeyed != tc.unkeyed {
			t.Errorf("%s, %s to %s: %d, %v, want %d, %v", tc.disk, tc.from, tc.to, got, unkeyed, tc.want, tc.unkeyed)
		}
	}
}

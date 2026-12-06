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

package catalog

import (
	"database/sql"
	"fmt"
	"slices"
	"testing"
)

func TestAWalkPreparesNoStatementForEachCopy(t *testing.T) {
	for _, journal := range []string{"empty", "elsewhere"} {
		fb := newFaultBench(t, func(b *testDB) {
			for i, id := range []string{"u1", "u2"} {
				b.exec("INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES (?, ?, 'ext4', ?, 'media', 'Atoll', 'data', ?, '[]', 'online')",
					id, id, "/"+id, i)
			}
			if journal == "elsewhere" {
				b.viewOp("rename", "x/a", "x/b", false, "done")
				b.viewOp("unlink", "y", "", false, "done")
			}
		})
		fb.reset()
		copies := make([]NewCopy, 40)
		for i := range copies {
			copies[i] = NewCopy{Path: fmt.Sprintf("f/%02d", i), Size: 3, MtimeNS: 1, CtimeNS: 1, FileKey: fmt.Sprint(100 + i), Nlink: 1}
		}
		for _, disk := range []string{"u1", "u2"} {
			fb.f.asked = map[string]int{}
			if _, err := WriteWalk(t.Context(), fb.db, disk, 20, &Walk{Copies: copies, StampNS: 10}); err != nil {
				t.Fatal(err)
			}
			for query, n := range fb.f.asked {
				if n > 2 {
					t.Errorf("journal %s, disk %s: prepared %d times for %d copies: %.160s", journal, disk, n, len(copies), query)
				}
			}
		}
		fb.f.asked = nil
	}
}

func TestWhatAWalkReadsOfTheViewsJournal(t *testing.T) {
	b := newPropagationDB(t)
	b.viewOp("rename", "d", "e", true, "done")
	b.viewOp("rename", "a", "b", false, "done")
	b.viewOp("unlink", "u", "", false, "done")
	b.viewOp("rename", "p", "q", false, OpPlanned)
	taken := b.viewOp("rename", "t", "s", false, "done")
	b.exec("UPDATE view_ops SET taken_ns = 5 WHERE id = ?", taken.ID)
	b.exec("INSERT INTO ops(id, disk_id, kind, path, started_ns, state) VALUES (90, 'u1', 'trash', ?, 1, 'done')", []byte("r"))
	b.exec("INSERT INTO view_ops(id, kind, disk_id, lpath, lpath2, folder, file_key, op_id, at_ns, state) VALUES (91, 'replace', 'u1', ?, ?, 0, '77', 90, 9, 'done')",
		[]byte("r.part"), []byte("r"))
	var j *journalled
	if err := inTransaction(t.Context(), b.db, func(tx *sql.Tx) (err error) {
		j, err = readJournalled(t.Context(), tx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		"d": false, "d/x": true, "d/x/y": true, "dd/x": false, "e/x": false, "a": true, "b": false, "a/x": false, "u": false, "p": false, "t": false, "r.part": true, "r": false,
	} {
		if got := j.movedAway(path); got != want {
			t.Errorf("%s moved away: %v, want %v", path, got, want)
		}
	}
	sorted := func(m map[string]bool) string {
		var list []string
		for k := range m {
			list = append(list, k)
		}
		slices.Sort(list)
		return fmt.Sprint(list)
	}
	for what, got := range map[string][2]string{"replaced": {sorted(j.replaced), "[r]"}, "unlinked": {sorted(j.unlinked), "[u]"}, "keys": {sorted(j.keys), "[77]"}} {
		if got[0] != got[1] {
			t.Errorf("%s: %s, want %s", what, got[0], got[1])
		}
	}
}

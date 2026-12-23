package catalog

import (
	"fmt"
	"testing"
)

// The row of a copy a save through the view put on a disk, gone from there before any walk, is the user's, of the size
// of the version it replaced, with no inode and no times. It takes the place of a stale row and of a pending one, whose
// job goes; a row that holds the file's version stays, so does one behind a rename, one a job is making, and one of a
// file in conflict, or corrupt.
func TestASaveNoWalkFoundGetsItsRow(t *testing.T) {
	const saved = "user ok 3 none none none 50 none"
	for name, c := range map[string]struct {
		before []string
		want   string
		jobs   int
	}{
		"no row":              {nil, saved, 0},
		"stale":               {[]string{"stale"}, saved, 0},
		"stale, gone":         {[]string{"stale", "UPDATE copies SET gone_ns = 9, gone_kind = 'gone' WHERE disk_id = 't2'"}, saved, 0},
		"pending":             {[]string{"pending", "job queued"}, saved, 0},
		"in sync":             {[]string{"ok"}, "atoll ok 2 7 5 6 40 8", 0},
		"pending, its job":    {[]string{"pending", "job running"}, "atoll pending 2 7 5 6 40 8", 1},
		"stale, behind":       {[]string{"stale", "UPDATE copies SET old_lpath = x'7a' WHERE disk_id = 't2'"}, "atoll stale 2 7 5 6 40 8", 0},
		"a file in conflict":  {[]string{"stale", "UPDATE files SET state = 'conflict'"}, "atoll stale 2 7 5 6 40 8", 0},
		"in conflict, queued": {[]string{"pending", "job queued", "UPDATE files SET state = 'conflict'"}, "atoll pending 2 7 5 6 40 8", 1},
		"a file corrupt":      {[]string{"UPDATE files SET state = 'corrupt'"}, "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := newPool(t)
			ctx := t.Context()
			if err := SyncDisks(ctx, db, []Disk{oneDisk("t1", "u1", 0), oneDisk("t2", "u2", 1)}); err != nil {
				t.Fatal(err)
			}
			if _, err := WriteWalk(ctx, db, "t1", 10, &Walk{StampNS: 10, Copies: []NewCopy{{Path: "a", Size: 3, FileKey: "1", Nlink: 1, Mode: 0o644}}}); err != nil {
				t.Fatal(err)
			}
			for _, b := range c.before {
				switch b {
				case "stale", "pending", "ok":
					exec(t, db, `INSERT INTO copies(file_id, disk_id, created_by, state, size, file_key, mtime_ns, ctime_ns, first_seen_ns, verified_ns)
						SELECT id, 't2', 'atoll', '`+b+`', 2, '7', 5, 6, 40, 8 FROM files`)
				case "job queued", "job running":
					exec(t, db, `INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state)
						SELECT 'replicate', id, 't1', 't2', '`+b[4:]+`' FROM files`)
				default:
					exec(t, db, b)
				}
			}
			var id int64
			if err := db.QueryRowContext(ctx, "SELECT id FROM files").Scan(&id); err != nil {
				t.Fatal(err)
			}
			if err := RecordSaved(ctx, db, "t2", []SavedCopy{{FileID: id, AtNS: 50}}); err != nil {
				t.Fatal(err)
			}
			var got string
			if err := db.QueryRowContext(ctx, `SELECT COALESCE(group_concat(created_by||' '||state||' '||size||' '||COALESCE(file_key, 'none')||' '||COALESCE(mtime_ns, 'none')||' '||
				COALESCE(ctime_ns, 'none')||' '||first_seen_ns||' '||COALESCE(verified_ns, 'none')||COALESCE(' gone '||gone_ns, '')), '') FROM copies WHERE disk_id = 't2'`).Scan(&got); err != nil {
				t.Fatal(err)
			}
			var jobs int
			if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM jobs").Scan(&jobs); err != nil {
				t.Fatal(err)
			}
			if got != c.want || jobs != c.jobs {
				t.Errorf("the row is %q with %d jobs, want %q with %d", got, jobs, c.want, c.jobs)
			}
		})
	}
	t.Run("a catalog that fails", func(t *testing.T) {
		db, _ := newPool(t)
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if err := RecordSaved(t.Context(), db, "t2", []SavedCopy{{FileID: 1}}); err == nil {
			t.Error("a closed catalog records a copy")
		}
		if err := RecordSaved(t.Context(), db, "t2", nil); err != nil {
			t.Error(fmt.Errorf("nothing to record: %w", err))
		}
	})
}

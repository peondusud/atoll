package catalog

import (
	"testing"
)

func TestAModificationForgetsACopyNothingIsLeftOf(t *testing.T) {
	for kind, want := range map[string]string{
		ModModified: "u1 ok | trash u4 running,trash u9 queued",
		ModMetadata: "u1 ok | trash u4 running,trash u9 queued",
		ModConflict: "u1 ok | trash u4 running,trash u9 queued",
	} {
		t.Run(kind, func(t *testing.T) {
			b := owedDB(t)
			b.exec("DELETE FROM jobs")
			b.exec("DELETE FROM copies WHERE disk_id = 'u2'")
			b.exec("INSERT INTO files(id, lpath, lpath_key, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (9, x'7a', 'z', 1, 1, 1, 'immediate', 'ok', 1, 1)")
			b.exec("INSERT INTO copies(file_id, disk_id, created_by, first_seen_ns, state) VALUES (1, 'u3', 'atoll', 1, 'stale'), (1, 'u4', 'atoll', 1, 'stale'), (9, 'u3', 'atoll', 1, 'stale')")
			b.exec(`INSERT INTO jobs(kind, file_id, src_disk, dst_disk, priority, state, reason) VALUES
				('trash', 1, 'u1', 'u3', 0, 'queued', 'overwritten'), ('trash', 1, 'u1', 'u4', 0, 'running', 'overwritten'), ('trash', 9, 'u1', 'u3', 0, 'queued', 'overwritten')`)
			m := &Modification{FileID: 1, Path: "a", Kind: kind, Src: "u1", Gone: []string{"u3", "u4"}, Unread: kind == ModMetadata,
				Changed: []ChangedCopy{{Disk: "u1", FileKey: "8", Nlink: 1, Size: 1, MtimeNS: 2, CtimeNS: 2}}}
			if err := ApplyModification(t.Context(), b.sql(), 30, m); err != nil {
				t.Fatal(err)
			}
			var got string
			if err := b.sql().QueryRowContext(t.Context(), `SELECT
				(SELECT group_concat(disk_id || ' ' || state, ',') FROM (SELECT * FROM copies WHERE file_id = 1 ORDER BY disk_id)) || ' | ' ||
				(SELECT group_concat(kind || ' ' || CASE file_id WHEN 9 THEN 'u9' ELSE dst_disk END || ' ' || state, ',') FROM (SELECT * FROM jobs ORDER BY file_id, dst_disk))`).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

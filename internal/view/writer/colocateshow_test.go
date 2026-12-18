package writer

import (
	"path/filepath"
	"testing"
)

// With colocate = "show", a new episode of another season goes where its show's files are, t2, though ordered would
// take t1 first (specs.md §12.4): its group is the show's folder, every season below it.
func TestANewEpisodeGoesWithItsShowWithColocateShow(t *testing.T) {
	b := newBenchWith(t, "ext4", "new_files = \"ordered\"\ncolocate = \"show\"\n", 200, 300)
	mustWrite(t, filepath.Join(b.mount["t2"], "media", "Series", "S01", "e01.mkv"), "e01")
	b.exec("INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (2, CAST('Series/S01/e01.mkv' AS BLOB), 3, 9, 1, 'deferred', 'ok', 0, 0)")
	b.exec("INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, state, mode, uid, gid, nlink) VALUES (2, 't2', 3, 9, 'user', 0, 'ok', 420, 0, 0, 1)")
	b.exec("INSERT INTO entries(lpath, disk_id, kind, mode, mtime_ns, created_by) VALUES (CAST('Series' AS BLOB), 't2', 'dir', 493, 5, 'user'), (CAST('Series/S01' AS BLOB), 't2', 'dir', 493, 5, 'user')")
	if _, err := b.w.Mkdir(t.Context(), "Series/S02", 0o755, root); err != nil {
		t.Fatal(err)
	}
	b.create("Series/S02/e01.mkv", "s02e01")
	if b.on("t2", "Series/S02/e01.mkv") != "s02e01" {
		t.Errorf("a new episode of another season is not with its show on t2: t1 %q, t2 %q", b.on("t1", "Series/S02/e01.mkv"), b.on("t2", "Series/S02/e01.mkv"))
	}
}

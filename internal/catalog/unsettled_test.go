package catalog

import (
	"path/filepath"
	"slices"
	"testing"
)

// Unsettled gives the disks holding a copy, at its name and not pending, of a file in no conflict and not corrupt,
// another copy of which is moved, gone or uncertain, its clock not run out (branch-settled, specs.md §18, §21.1). Each
// file below has its own other disk, so that a condition lost shows as the disk it lets in: a pending copy (d2), a file
// in conflict (d3) or corrupt (d4), a copy gone through Atoll's own operation (d5), a clock run out at the debounce
// itself (d6), and a copy whose own clock runs (d10); a copy there counts beside one gone (d1), beside one moved, stale
// as it is (d7), and beside one uncertain, its file degraded (d8).
func TestUnsettledDisks(t *testing.T) {
	file := filepath.Join(t.TempDir(), "catalog.db")
	if _, err := Create(t.Context(), file, "p"); err != nil {
		t.Fatal(err)
	}
	db, err := OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var list []Disk
	for i, id := range []string{"g", "d1", "d2", "d3", "d4", "d5", "d6", "d7", "d8", "d10"} {
		list = append(list, Disk{ID: id, UUID: "u-" + id, FS: "ext4", Mount: "/mnt/" + id, Root: "media", Workdir: "Atoll", Role: "data", Position: i, State: "online"})
	}
	if err := SyncDisks(t.Context(), db, list); err != nil {
		t.Fatal(err)
	}
	exec := func(query string) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO files(id, lpath, size, mtime_ns, blake3, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES
		(1, x'61', 2, 2, zeroblob(32), 1, 'deferred', 'ok', 0, 0), (2, x'62', 2, 2, zeroblob(32), 1, 'deferred', 'conflict', 0, 0),
		(3, x'63', 2, 2, zeroblob(32), 1, 'deferred', 'corrupt', 0, 0), (4, x'64', 2, 2, zeroblob(32), 1, 'deferred', 'ok', 0, 0),
		(5, x'65', 2, 2, zeroblob(32), 1, 'deferred', 'ok', 0, 0), (6, x'66', 2, 2, zeroblob(32), 1, 'deferred', 'ok', 0, 0),
		(7, x'67', 2, 2, zeroblob(32), 1, 'deferred', 'degraded', 0, 0)`)
	exec(`INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, state, gone_ns, gone_kind) VALUES
		(1, 'g', 2, 2, 'user', 0, 'ok', 80, 'gone'), (1, 'd1', 2, 2, 'user', 0, 'ok', NULL, NULL), (1, 'd2', NULL, NULL, 'atoll', 0, 'pending', NULL, NULL),
		(2, 'g', 2, 2, 'user', 0, 'ok', 80, 'gone'), (2, 'd3', 2, 2, 'user', 0, 'ok', NULL, NULL),
		(3, 'g', 2, 2, 'user', 0, 'ok', 80, 'gone'), (3, 'd4', 2, 2, 'user', 0, 'ok', NULL, NULL),
		(4, 'g', 2, 2, 'user', 0, 'ok', 80, 'own'), (4, 'd5', 2, 2, 'user', 0, 'ok', NULL, NULL),
		(5, 'g', 2, 2, 'user', 0, 'ok', 70, 'gone'), (5, 'd6', 2, 2, 'user', 0, 'ok', NULL, NULL),
		(6, 'g', 2, 2, 'user', 0, 'ok', 80, 'moved'), (6, 'd7', 2, 2, 'user', 0, 'stale', NULL, NULL),
		(7, 'g', 2, 2, 'user', 0, 'ok', 80, 'uncertain'), (7, 'd8', 2, 2, 'user', 0, 'ok', NULL, NULL),
		(7, 'd10', 2, 2, 'user', 0, 'ok', 90, 'gone')`)
	got, err := Unsettled(t.Context(), db, 30, 100)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"d1", "d7", "d8"}; !slices.Equal(got, want) {
		t.Errorf("the disks unsettled are %q, not %q", got, want)
	}
	// With every clock run out, none.
	if got, err := Unsettled(t.Context(), db, 30, 120); err != nil || len(got) != 0 {
		t.Errorf("every clock run out: %q, %v", got, err)
	}
}

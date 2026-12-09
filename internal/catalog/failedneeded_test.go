package catalog

import (
	"fmt"
	"path/filepath"
	"testing"
)

// FailedNeeded says whether a failed disk holds a copy, at its name and not pending, of a file with no other copy to
// read on the disks given, none moved, gone or uncertain, and no deletion decided (failed-branch-alone, specs.md §15.13,
// §18, §21.1). Each failed disk below holds its own files, beside copies on r, whose branch the list holds, and on away,
// whose branch it does not.
func TestFailedNeeded(t *testing.T) {
	file := filepath.Join(t.TempDir(), "catalog.db")
	if _, err := Create(t.Context(), file, "p"); err != nil {
		t.Fatal(err)
	}
	db, err := OpenPool(t.Context(), file, "p")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	cases := []struct {
		disk string
		want bool
		why  string
	}{
		{"fa", false, "its file has a copy ok on r"},
		{"fb", true, "its file has no other copy"},
		{"fc", true, "its file's other copy is on a disk whose branch is out"},
		{"fd", false, "its file has a copy surplus on r"},
		{"fe", true, "its file's other copy is stale"},
		{"ff", false, "its file's other copy is gone, its clock running"},
		{"fg", false, "its file's other copy is moved, on a disk away"},
		{"fh", true, "its file's other copy went through Atoll's own operation"},
		{"fi", false, "its file's deletion is decided, its trash job queued"},
		{"fj", true, "its file's trash job is done"},
		{"fk", true, "its file's trash job is for an overwrite"},
		{"fl", false, "its copy is pending"},
		{"fm", false, "its copy was found gone"},
		{"fn", true, "its file's trash job is on another disk"},
		{"fo", true, "one of its two files has no other copy"},
		{"fp", false, "its file's deletion is decided, its trash job running"},
		{"fq", true, "its file's job queued for that deletion is no trash job"},
	}
	var list []Disk
	for i, id := range []string{"r", "away"} {
		list = append(list, Disk{ID: id, UUID: "u-" + id, FS: "ext4", Mount: "/mnt/" + id, Root: "media", Workdir: "Atoll", Role: "data", Position: i, State: "online"})
	}
	for i, c := range cases {
		list = append(list, Disk{ID: c.disk, UUID: "u-" + c.disk, FS: "ext4", Mount: "/mnt/" + c.disk, Root: "media", Workdir: "Atoll", Role: "data", Position: 2 + i, State: "failed"})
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
	for id := 1; id <= 18; id++ {
		exec(fmt.Sprintf(`INSERT INTO files(id, lpath, size, mtime_ns, blake3, replicas_target, mode, state, first_seen_ns, updated_ns)
			VALUES (%d, x'%02x', 2, 2, zeroblob(32), 1, 'deferred', 'ok', 0, 0)`, id, 0x60+id))
	}
	exec(`INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, state, gone_ns, gone_kind) VALUES
		(1, 'fa', 2, 2, 'user', 0, 'ok', NULL, NULL), (1, 'r', 2, 2, 'user', 0, 'ok', NULL, NULL),
		(2, 'fb', 2, 2, 'user', 0, 'ok', NULL, NULL),
		(3, 'fc', 2, 2, 'user', 0, 'ok', NULL, NULL), (3, 'away', 2, 2, 'user', 0, 'ok', NULL, NULL),
		(4, 'fd', 2, 2, 'user', 0, 'ok', NULL, NULL), (4, 'r', 2, 2, 'atoll', 0, 'surplus', NULL, NULL),
		(5, 'fe', 2, 2, 'user', 0, 'ok', NULL, NULL), (5, 'r', 2, 2, 'atoll', 0, 'stale', NULL, NULL),
		(6, 'ff', 2, 2, 'user', 0, 'ok', NULL, NULL), (6, 'r', 2, 2, 'user', 0, 'ok', 80, 'gone'),
		(7, 'fg', 2, 2, 'user', 0, 'ok', NULL, NULL), (7, 'away', 2, 2, 'user', 0, 'ok', 80, 'moved'),
		(8, 'fh', 2, 2, 'user', 0, 'ok', NULL, NULL), (8, 'r', 2, 2, 'user', 0, 'ok', 80, 'own'),
		(9, 'fi', 2, 2, 'user', 0, 'ok', NULL, NULL),
		(10, 'fj', 2, 2, 'user', 0, 'ok', NULL, NULL),
		(11, 'fk', 2, 2, 'user', 0, 'stale', NULL, NULL),
		(12, 'fl', NULL, NULL, 'atoll', 0, 'pending', NULL, NULL),
		(13, 'fm', 2, 2, 'user', 0, 'ok', 80, 'gone'),
		(14, 'fn', 2, 2, 'user', 0, 'ok', NULL, NULL),
		(15, 'fo', 2, 2, 'user', 0, 'ok', NULL, NULL), (15, 'r', 2, 2, 'user', 0, 'ok', NULL, NULL),
		(16, 'fo', 2, 2, 'user', 0, 'ok', NULL, NULL),
		(17, 'fp', 2, 2, 'user', 0, 'ok', NULL, NULL),
		(18, 'fq', 2, 2, 'user', 0, 'ok', NULL, NULL)`)
	exec(`INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state, reason) VALUES
		('trash', 9, 'r', 'fi', 'queued', 'deleted'), ('trash', 10, 'r', 'fj', 'done', 'deleted'),
		('trash', 11, 'r', 'fk', 'queued', 'overwritten'), ('trash', 14, 'r', 'r', 'queued', 'deleted'),
		('trash', 17, 'r', 'fp', 'running', 'deleted'), ('replicate', 18, 'r', 'fq', 'queued', 'deleted')`)
	for _, c := range cases {
		got, err := FailedNeeded(t.Context(), db, c.disk, []string{"r"})
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s, %s: needed %v", c.disk, c.why, got)
		}
	}
	// With no disk to read, the copy on r counts for none.
	if got, err := FailedNeeded(t.Context(), db, "fa", nil); err != nil || !got {
		t.Errorf("fa with no disk to read: needed %v, %v", got, err)
	}
	// The failed disk's own copy is no other copy, were the disk given as one to read.
	if got, err := FailedNeeded(t.Context(), db, "fb", []string{"fb", "r"}); err != nil || !got {
		t.Errorf("fb given as a disk to read: needed %v, %v", got, err)
	}
}

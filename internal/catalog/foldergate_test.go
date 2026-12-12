package catalog

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The gate's relation of two paths: at, below or above, by whole components (specs.md §21.2).
func TestRelatedToGoesByWholeComponents(t *testing.T) {
	for _, c := range []struct {
		path string
		want bool
	}{
		{"Films", true},
		{"Films/a.mkv", true},
		{"Films/Sub/b.mkv", true},
		{"Movies", true},
		{"Movies/x", true},
		{"Filmsx", false},
		{"Films0", false},
		{"Film", false},
		{"Other/Films", false},
		{"", false},
	} {
		if got := relatedTo(c.path, []string{"Films", "Movies"}); got != c.want {
			t.Errorf("%q: %v", c.path, got)
		}
	}
	if !relatedTo("Shows", []string{"Shows/D"}) || !relatedTo("Shows/D/e1", []string{"Shows/D"}) || relatedTo("Shows/E", []string{"Shows/D"}) {
		t.Error("a folder above, a file below, a sibling")
	}
}

// What the gate reads below a name is a seek in an index, never every copy or every job (specs.md §26).
func TestTheGateReadsOnlyWhatIsBelowAName(t *testing.T) {
	b := openForOps(t)
	lo, hi := folderRange("a")
	for _, q := range []struct {
		name, sql string
		args      []any
	}{
		{"folderWaits", folderWaitsSQL, []any{[]byte("a"), lo, hi}},
		{"folderJobsOpen", folderJobsOpenSQL, nil},
		{"viewOpsOpenNames", viewOpsOpenNamesSQL, nil},
	} {
		plan := queryPlan(t, b, q.sql, q.args...)
		for _, line := range plan {
			scans := strings.HasPrefix(line, "SCAN") && !strings.HasPrefix(line, "SCAN disks") && line != "SCAN CONSTANT ROW" &&
				line != "SCAN jobs USING INDEX jobs_folders" && line != "SCAN view_ops USING INDEX view_ops_open"
			if scans || strings.Contains(line, "copies_by_disk (disk_id=?)") {
				t.Errorf("%s: %q in %q", q.name, line, plan)
			}
		}
	}
}

// gateBench is a catalog of two disks that each hold Films/a.mkv, opened twice: by the view, and by another process.
func gateBench(t *testing.T) (view, other *testDB) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "catalog.db")
	if _, err := Create(t.Context(), file, "p"); err != nil {
		t.Fatal(err)
	}
	opened := func() *testDB {
		db, err := OpenPool(t.Context(), file, "p")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return &testDB{t: t, db: db}
	}
	view, other = opened(), opened()
	for i, id := range []string{"u1", "u2"} {
		view.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state)
			VALUES (?, ?, 'ext4', ?, 'media', 'Atoll', 'data', ?, '[]', 'online')`, id, id, "/"+id, i)
	}
	view.exec("INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (1, ?, 1, 1, 1, 'deferred', 'ok', 1, 1)",
		[]byte("Films/a.mkv"))
	for _, id := range []string{"u1", "u2"} {
		view.exec(`INSERT INTO copies(file_id, disk_id, file_key, nlink, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state)
			VALUES (1, ?, '7', 1, 1, 1, 1, 'user', 1, 'ok')`, id)
	}
	return view, other
}

func folderRename() *ViewOp {
	return &ViewOp{Kind: ViewRename, Disk: "u1", Path: "Films", Path2: "Movies", Folder: true, Holders: []string{"u1", "u2"}, AtNS: 9}
}

// A folder's rename through the view is journaled only through its gate (specs.md §21.2): the gate is told whether
// anything waits at or below either name and, when nothing does, the disks that hold something below the folder; what
// it refuses is returned as it is, and nothing is journaled.
func TestAFoldersRenameIsJournaledOnlyThroughItsGate(t *testing.T) {
	b, _ := gateBench(t)
	refusal := errors.New("refused")
	var told []string
	gate := func(answer error) func(bool, []string) error {
		return func(waits bool, below []string) error {
			told = append(told, fmt.Sprint(waits, below))
			return answer
		}
	}
	for _, change := range []string{"", "UPDATE copies SET state = 'stale' WHERE disk_id = 'u2'"} {
		if change != "" {
			b.exec(change)
		}
		if err := BeginFolderRename(t.Context(), b.sql(), folderRename(), gate(refusal)); !errors.Is(err, refusal) || err.Error() != "refused" {
			t.Fatalf("a rename its gate refuses answers %v", err)
		}
	}
	if n := b.count("SELECT count(*) FROM view_ops"); n != 0 {
		t.Fatalf("%d rows journaled of renames their gate refused", n)
	}
	b.exec("UPDATE copies SET state = 'ok'")
	v := folderRename()
	if err := BeginFolderRename(t.Context(), b.sql(), v, gate(nil)); err != nil {
		t.Fatal(err)
	}
	if want := []string{"false [u1 u2]", "true []", "false [u1 u2]"}; !slices.Equal(told, want) {
		t.Errorf("the gate was told %q, want %q", told, want)
	}
	if n := b.count(`SELECT count(*) FROM view_ops WHERE id = ? AND kind = 'rename' AND folder = 1 AND state = 'planned'
		AND lpath = CAST('Films' AS BLOB) AND lpath2 = CAST('Movies' AS BLOB)`, v.ID); n != 1 {
		t.Errorf("%d rows of the rename its gate let through, planned", n)
	}
}

// What another process writes of a folder's names while the view renames it is written before the gate's look or
// after the rename's row: the catalog is held from the one to the other, one transaction (specs.md §21.2; the review
// of 2026-12-09). The other process tries, again and again without waiting, from the gate's look on, to mark a copy
// below the folder stale unless the journal holds a row: it gets through only once the rename's is there. Two
// transactions, the look's then the row's, would let it through between them, a time in so many: hence the rounds.
func TestAnotherProcessWritesNothingBetweenAFoldersGateAndItsJournal(t *testing.T) {
	b, other := gateBench(t)
	conn, err := other.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(t.Context(), "PRAGMA busy_timeout = 0"); err != nil {
		t.Fatal(err)
	}
	for round := range 20 {
		held := make(chan struct{})
		wrote := make(chan error, 1)
		err := BeginFolderRename(t.Context(), b.sql(), folderRename(), func(bool, []string) error {
			go func() {
				for tries := 0; ; tries++ {
					_, err := conn.ExecContext(t.Context(), "UPDATE copies SET state = 'stale' WHERE disk_id = 'u2' AND NOT EXISTS(SELECT 1 FROM view_ops)")
					if err == nil || !strings.Contains(err.Error(), "SQLITE_BUSY") {
						wrote <- err
						return
					}
					if tries == 0 {
						close(held)
					}
				}
			}()
			select {
			case <-held:
				return nil
			case err := <-wrote:
				return errors.Join(errors.New("another process wrote as the gate looked"), err)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := <-wrote; err != nil {
			t.Fatal(err)
		}
		if n := b.count("SELECT count(*) FROM copies WHERE state = 'stale'"); n != 0 {
			t.Fatalf("round %d: the other process wrote between the gate's look and the rename's row", round)
		}
		if n := b.count("SELECT count(*) FROM view_ops"); n != 1 {
			t.Fatalf("round %d: %d rows of the journal", round, n)
		}
		b.exec("DELETE FROM view_holders")
		b.exec("DELETE FROM view_ops")
	}
}

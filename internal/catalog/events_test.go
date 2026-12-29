package catalog

import (
	"bytes"
	"database/sql"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The reads the guards make of the events log, at every pass for each disk, search it through an index: over the
// events of their kinds, and a count over its window only, never over the whole log, which only grows (specs.md §9,
// §15.6). Without one, a pass with nothing to do took 0.8 s over a million events, against 64 ms.
func TestGuardReadsUseAnIndex(t *testing.T) {
	b := openForOps(t)
	for name, query := range map[string]string{
		"guard answer": guardAnswerQuery, "guard end": guardEndQuery, "guard since": guardSinceQuery, "copies gone": copiesGoneQuery,
		"modify answer": modifyAnswerQuery, "modify guard since": modifyGuardSinceQuery, "modified count": modifiedCountQuery,
		"modify day answer": modifyDayAnswerQuery, "modify reject": modifyRejectQuery,
	} {
		plan := planOf(t, b.sql(), name, query)
		searched := false
		for _, step := range plan {
			if strings.HasPrefix(step, "SCAN events") {
				t.Errorf("%s reads the whole log: %q", name, plan)
			}
			searched = searched || strings.HasPrefix(step, "SEARCH events USING INDEX events_by_kind")
		}
		if !searched {
			t.Errorf("%s: %q", name, plan)
		}
	}
}

// What a purge by slices and a restore read of the trash, they read through its indexes, never the whole of it: the
// entries whose time has come by their expiry, those of a path and below it by path, and one entry by its row
// (specs.md §17). A purge listed every entry of the trash, with its paths, to find the few that were due.
func TestTheTrashIsReadThroughItsIndexes(t *testing.T) {
	b := openForOps(t)
	for name, want := range map[string]struct{ query, step string }{
		"expired":      {trashExpiredSQL, "SEARCH t USING INDEX trash_by_expiry"},
		"due":          {trashDueSQL, "SEARCH t USING INDEX trash_by_expiry"},
		"below a path": {trashRangeSQL, "SEARCH t USING INDEX trash_by_path"},
		"by row":       {trashByRowSQL, "SEARCH t USING INTEGER PRIMARY KEY (rowid=?)"},
	} {
		plan := planOf(t, b.sql(), name, want.query)
		found := false
		for _, step := range plan {
			if strings.HasPrefix(step, "SCAN t") || strings.Contains(step, "TEMP B-TREE") {
				t.Errorf("%s reads or sorts the whole trash: %q", name, plan)
			}
			found = found || strings.HasPrefix(step, want.step)
		}
		if !found {
			t.Errorf("%s: %q", name, plan)
		}
	}
}

// The files that hold the version of an entry of the trash, where its file is no longer at its path, are read once for
// a whole list of hashes, and the copies of each through their primary key, with no sort: a purge asks it of a page of
// entries together (specs.md §17). No index holds the files by their hash.
func TestTheFilesHoldingAVersionAreReadOnce(t *testing.T) {
	b := openForOps(t)
	plan := planOf(t, b.sql(), "files holding", filesHoldingSQL(3))
	var files, copies int
	for _, step := range plan {
		switch {
		case strings.HasPrefix(step, "SCAN files"):
			files++
		case strings.HasPrefix(step, "SEARCH c USING PRIMARY KEY (file_id=?)") || strings.HasPrefix(step, "SEARCH c USING INDEX sqlite_autoindex_copies_1 (file_id=?)"):
			copies++
		case strings.HasPrefix(step, "SCAN") || strings.Contains(step, "TEMP B-TREE"):
			t.Errorf("a table is read whole, or the rows sorted: %q", plan)
		}
	}
	if files != 1 || copies != 1 {
		t.Errorf("%q", plan)
	}
}

// FilesHolding gives each file that holds one of the hashes asked, once, with its copies, by id, and none for a hash no
// file holds, past 500 hashes too (specs.md §17).
func TestFilesHoldingGivesEachFileOnce(t *testing.T) {
	b := openForOps(t)
	db := b.sql()
	hash := func(n int) []byte { return bytes.Repeat([]byte{byte(n)}, 32) }
	for i, id := range []string{"t1", "t2"} {
		b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES (?, ?, 'ext4', ?, 'media', 'Atoll', 'data', ?, '[]', 'online')`,
			id, id, "/"+id, i)
	}
	for i, f := range []struct {
		path string
		hash []byte
	}{{"a", hash(1)}, {"b", hash(2)}, {"c", hash(1)}, {"d", nil}} {
		b.exec("INSERT INTO files(id, lpath, size, mtime_ns, blake3, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (?, ?, 1, 1, ?, 1, 'deferred', 'ok', 1, 1)",
			100+i, []byte(f.path), f.hash)
	}
	for i, c := range []struct {
		file int
		disk string
	}{{100, "t2"}, {100, "t1"}, {102, "t1"}} {
		b.exec("INSERT INTO copies(file_id, disk_id, file_key, nlink, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state) VALUES (?, ?, ?, 1, 1, 1, 1, 'user', 1, 'ok')",
			c.file, c.disk, strconv.Itoa(i+1))
	}
	asked := [][]byte{hash(9), hash(1)}
	for i := range 600 {
		asked = append(asked, append(hash(200), byte(i>>8), byte(i)))
	}
	asked = append(asked, hash(2), hash(1))
	got, err := FilesHolding(t.Context(), db, asked)
	if err != nil {
		t.Fatal(err)
	}
	var told []string
	for i := range got {
		line := got[i].Path
		for j := range got[i].Copies {
			line += " " + got[i].Copies[j].Disk
		}
		told = append(told, line)
	}
	if want := []string{"a t1 t2", "b", "c t1"}; !slices.Equal(told, want) {
		t.Errorf("%q, want %q", told, want)
	}
	if got, err := FilesHolding(t.Context(), db, nil); err != nil || len(got) != 0 {
		t.Errorf("of no hash: %v, %v", got, err)
	}
}

// Where the journal put the file of an inode is read through the index of the operations by disk and inode, never
// over the whole journal, which holds an operation for each copy ever made (specs.md §9).
func TestTheJournalIsAskedByInode(t *testing.T) {
	b := openForOps(t)
	// What Atoll's own view sent to the trash is left out through view_ops's index of its operations (specs.md §21.2).
	plan := planOf(t, b.sql(), "places", placesOfSQL)
	if len(plan) == 0 || !strings.HasPrefix(plan[0], "SEARCH ops USING INDEX ops_by_key (disk_id=? AND file_key=?)") {
		t.Errorf("%q", plan)
	}
	for _, step := range plan[1:] {
		// The one row of an operation, by the unique index, whose kind says whether a move made it; or the row whose
		// rename ran under it, by that column's own (migration 0035): one search of each, never a scan.
		if !strings.HasPrefix(step, "CORRELATED SCALAR SUBQUERY") && step != "MULTI-INDEX OR" && step != "INDEX 1" && step != "INDEX 2" &&
			!strings.HasPrefix(step, "SEARCH v USING INDEX view_ops_by_op (op_id=?)") &&
			!strings.HasPrefix(step, "SEARCH v USING INDEX view_ops_by_rename_op (rename_op_id=?)") {
			t.Errorf("the view's operations are not asked through their index: %q", plan)
		}
	}
	if plan := planOf(t, b.sql(), "on disk", opOnDiskSQL); !slices.ContainsFunc(plan, func(step string) bool {
		return strings.HasPrefix(step, "SEARCH ops USING INTEGER PRIMARY KEY (rowid=?)")
	}) {
		t.Errorf("%q", plan)
	}
}

// Looking for the operations that name a part of tmp/ goes from its id on, never over the whole journal (specs.md
// §14.2): read at each pass, that took 0.35 s over a million copies.
func TestPartStatesReadFromTheirID(t *testing.T) {
	plan := planOf(t, openForOps(t).sql(), "part states", partStatesQuery)
	if len(plan) != 1 || !strings.HasPrefix(plan[0], "SEARCH ops USING INTEGER PRIMARY KEY (rowid>?)") {
		t.Errorf("%q", plan)
	}
}

// The state of a repair, which names the chunks it left in tmp/, is read by its id (specs.md §14.2, §16.1).
func TestRepairStatesReadFromTheirID(t *testing.T) {
	plan := planOf(t, openForOps(t).sql(), "repair states", repairStateQuery)
	if len(plan) != 1 || !strings.HasPrefix(plan[0], "SEARCH ops USING INTEGER PRIMARY KEY (rowid=?)") {
		t.Errorf("%q", plan)
	}
}

// What earlier runs left is read by the range of the journal's ids, never over all of it.
func TestLeftSinceReadsItsRange(t *testing.T) {
	plan := planOf(t, openForOps(t).sql(), "left since", leftSinceQuery)
	if len(plan) == 0 || !strings.HasPrefix(plan[0], "SEARCH ops USING INTEGER PRIMARY KEY (rowid>? AND rowid<?)") {
		t.Errorf("%q", plan)
	}
	// The rename a rename of the view ran under is left out through its index (migration 0035).
	for _, step := range plan[min(1, len(plan)):] {
		if !strings.HasPrefix(step, "CORRELATED SCALAR SUBQUERY") && !strings.HasPrefix(step, "SEARCH v USING COVERING INDEX view_ops_by_rename_op (rename_op_id=?)") {
			t.Errorf("the view's renames are not asked through their index: %q", plan)
		}
	}
}

// The first move still planned is looked for among the planned operations, which their index holds, never over the
// whole journal: every run that writes asks at each of its looks at the folders (specs.md §17.5).
func TestFirstPlannedMoveReadsThePlannedOnes(t *testing.T) {
	plan := planOf(t, openForOps(t).sql(), "first planned move", firstPlannedMoveQuery)
	if len(plan) == 0 || !strings.Contains(plan[0], "USING INDEX ops_planned") {
		t.Errorf("%q", plan)
	}
	// The rename a rename of the view runs under is left out through its index (migration 0035).
	for _, step := range plan[min(1, len(plan)):] {
		if !strings.HasPrefix(step, "CORRELATED SCALAR SUBQUERY") && !strings.HasPrefix(step, "SEARCH v USING COVERING INDEX view_ops_by_rename_op (rename_op_id=?)") {
			t.Errorf("the view's renames are not asked through their index: %q", plan)
		}
	}
}

// The first move still planned is a move to the trash or a rename, the kinds whose place the journal names as left
// once they are done (specs.md §17.5): no other kind, no other state, and 0 when there is none.
func TestFirstPlannedMove(t *testing.T) {
	b := openForOps(t)
	first := func() int64 {
		t.Helper()
		id, err := FirstPlannedMove(t.Context(), b.sql())
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	if got := first(); got != 0 {
		t.Errorf("an empty journal: %d", got)
	}
	row := "INSERT INTO ops(id, disk_id, kind, path, path2, started_ns, state) VALUES (?, 't1', ?, CAST('d/a' AS BLOB), CAST('b' AS BLOB), 1, ?)"
	// Neither another kind left planned, nor a move resolved, is one.
	for i, kind := range []string{OpCreate, "rmdir", OpMkdir, OpRestore, OpUnlink, OpLink} {
		b.exec(row, 1+i, kind, "planned")
	}
	b.exec(row, 7, OpTrash, "done")
	b.exec(row, 8, OpRename, "undone")
	if got := first(); got != 0 {
		t.Errorf("no move planned: %d", got)
	}
	b.exec(row, 12, OpRename, "planned")
	if got := first(); got != 12 {
		t.Errorf("a rename planned: %d, want 12", got)
	}
	b.exec(row, 10, OpTrash, "planned")
	b.exec(row, 11, OpTrash, "planned")
	if got := first(); got != 10 {
		t.Errorf("a move to the trash planned before it: %d, want 10", got)
	}
}

// The files a plan reads as leaving are looked for over its page of paths, and their jobs by file, never over the
// whole catalog or every job: a plan reads every file at each pass (specs.md §13.4).
func TestLeavingReadsItsPage(t *testing.T) {
	plan := planOf(t, openForOps(t).sql(), "leaving", leavingQuery)
	var files, jobs bool
	for _, step := range plan {
		files = files || strings.HasPrefix(step, "SEARCH f USING") && strings.HasSuffix(step, "INDEX sqlite_autoindex_files_1 (lpath>? AND lpath<?)")
		jobs = jobs || strings.HasPrefix(step, "SEARCH j ") && strings.HasSuffix(step, "USING INDEX jobs_by_file (file_id=?)")
	}
	if len(plan) != 2 || !files || !jobs {
		t.Errorf("%q", plan)
	}
}

// placeholders gives a value for each parameter of a query: ?1 to ?N, or one for each ?.
func placeholders(query string) []any {
	n := 0
	for _, m := range regexp.MustCompile(`\?(\d*)`).FindAllStringSubmatch(query, -1) {
		if m[1] == "" {
			n++
		} else if i, _ := strconv.Atoi(m[1]); i > n {
			n = i
		}
	}
	args := make([]any, n)
	for i := range args {
		args[i] = int64(0)
	}
	return args
}

// planOf gives what SQLite says it does for a query, one step a line.
func planOf(t *testing.T, db *sql.DB, name, query string) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query, placeholders(query)...)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	defer func() { _ = rows.Close() }()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return plan
}

// The disks a light pass must walk for their gone copies are read through the partial index of those copies, which
// holds them alone, at each pass (specs.md §15.13): never over every copy of the pool.
func TestTheDisksWithGoneCopiesAreReadThroughTheirIndex(t *testing.T) {
	b := openForOps(t)
	plan := planOf(t, b.sql(), "gone", disksWithGoneSQL)
	if len(plan) == 0 || !slices.ContainsFunc(plan, func(step string) bool { return strings.Contains(step, "INDEX copies_gone") }) {
		t.Errorf("%q", plan)
	}
	for _, step := range plan {
		if strings.Contains(step, "TEMP B-TREE") || step == "SCAN copies" {
			t.Errorf("the copies are read or sorted whole: %q", plan)
		}
	}
}

func TestTheCopyAtANameIsFoundThroughItsIndexes(t *testing.T) {
	b := openForOps(t)
	for name, query := range map[string]string{"copies placed at": copiesPlacedAtSQL, "copy placed on": copyPlacedOnSQL,
		"a copy that went": dropCopySQL[0], "a copy behind that went": dropCopySQL[1]} {
		for _, step := range planOf(t, b.sql(), name, query) {
			if strings.HasPrefix(step, "SCAN") && step != "SCAN CONSTANT ROW" || strings.HasSuffix(step, "INDEX copies_by_disk (disk_id=?)") {
				t.Errorf("%s: %q", name, step)
			}
		}
	}
}

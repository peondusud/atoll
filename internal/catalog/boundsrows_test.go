package catalog

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

func (b *testDB) file(id int, path string) {
	b.t.Helper()
	b.exec("INSERT INTO files(id, lpath, lpath_key, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (?, ?, ?, 1, 1, 1, 'deferred', 'ok', 1, 1)", id, []byte(path), keyOf(path))
}

func (b *testDB) copyAt(id int, disk, behind string) {
	b.t.Helper()
	b.exec("INSERT INTO copies(file_id, disk_id, file_key, nlink, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state) VALUES (?, ?, ?, 1, 1, 1, 1, 'user', 1, 'ok')", id, disk, fmt.Sprint(id))
	if behind != "" {
		b.exec("UPDATE copies SET old_lpath = ?, old_lpath_key = ? WHERE file_id = ? AND disk_id = ?", []byte(behind), keyOf(behind), id, disk)
	}
}

func (b *testDB) folder(disk, path string) {
	b.t.Helper()
	b.exec("INSERT INTO entries(lpath, lpath_key, disk_id, kind, mode, mtime_ns, created_by, size, uid, gid) VALUES (?, ?, ?, 'dir', 0, 0, 'user', 0, 0, 0)", []byte(path), keyOf(path), disk)
}

func (b *testDB) in(fn func(ctx context.Context, tx *sql.Tx) error) {
	b.t.Helper()
	if err := inTransaction(b.t.Context(), b.db, func(tx *sql.Tx) error { return fn(b.t.Context(), tx) }); err != nil {
		b.t.Fatal(err)
	}
}

func (b *testDB) op(id int, kind, from, to string) *Op {
	b.t.Helper()
	b.exec("INSERT INTO ops(id, disk_id, kind, path, path2, started_ns, state) VALUES (?, 'u1', ?, ?, ?, 1, 'planned')", id, kind, []byte(from), []byte(to))
	return &Op{ID: int64(id), Disk: "u1", Kind: kind, Path: from, Path2: to}
}

func (b *testDB) list(query string, args ...any) string {
	b.t.Helper()
	return strings.Join(readNames(b.t, b.db, query, args...), " ")
}

func (b *testDB) folderJobs(disk string) string {
	b.t.Helper()
	jobs, err := FolderJobs(b.t.Context(), b.db, disk)
	if err != nil {
		b.t.Fatal(err)
	}
	var out []string
	for _, j := range jobs {
		out = append(out, j.From+">"+j.To)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func (b *testDB) queueFolders(disk string, pairs ...string) {
	b.t.Helper()
	b.in(func(ctx context.Context, tx *sql.Tx) error {
		for _, p := range pairs {
			from, to, _ := strings.Cut(p, ">")
			if err := queueFolderJob(ctx, tx, "u2", disk, from, to); err != nil {
				return err
			}
		}
		return nil
	})
}

func TestAFoldersRenameMovesWhatIsBelowItAlone(t *testing.T) {
	for _, withJob := range []bool{true, false} {
		b := newPropagationDB(t)
		for i, name := range []string{"D/x", "E/z", "D/w", "D/r"} {
			b.file(i+2, name)
		}
		b.copyAt(2, "u1", "C/x")
		b.copyAt(3, "u1", "C/z")
		b.copyAt(4, "u1", "C/w")
		b.exec("UPDATE copies SET gone_ns = 5, gone_kind = 'moved' WHERE file_id = 4")
		for _, name := range []string{"B", "C", "C-x", "C/sub", "C/sub/t", "C0"} {
			b.folder("u1", name)
		}
		b.folder("u2", "C")
		if got, err := EntriesBelow(t.Context(), b.sql(), "u1", "C"); err != nil || !slices.Equal(got, []string{"C/sub", "C/sub/t"}) {
			t.Fatalf("below C: %q, %v", got, err)
		}
		b.queueFolders("u1", "C>D", "Z>Y")
		op := b.op(50, OpRename, "C", "D")
		job := int64(0)
		if withJob {
			job = int64(b.count("SELECT min(id) FROM jobs"))
		}
		if err := FinishFolderRename(t.Context(), b.sql(), op, job); err != nil {
			t.Fatal(err)
		}
		if got := b.list("SELECT lpath FROM entries WHERE disk_id = 'u1' ORDER BY lpath"); got != "B C-x C0 D D/sub D/sub/t" {
			t.Errorf("job %v: the folders of u1: %q", withJob, got)
		}
		if got := b.list("SELECT lpath FROM entries WHERE disk_id = 'u2'"); got != "C" {
			t.Errorf("job %v: the folders of u2: %q", withJob, got)
		}
		want := "file 2 at its name, file 3 at D/z, file 4 at its name"
		if withJob {
			want = "file 2 at its name, file 3 at D/z, file 4 at C/w"
		}
		if got := b.text("SELECT group_concat('file ' || file_id || ' at ' || coalesce(CAST(old_lpath AS TEXT), 'its name'), ', ') FROM (SELECT * FROM copies ORDER BY file_id)"); got != want {
			t.Errorf("job %v: %s, want %s", withJob, got, want)
		}
		if got := b.folderJobs("u1"); got != "Z>Y" {
			t.Errorf("job %v: the jobs left: %s", withJob, got)
		}
	}
}

func TestAFoldersRenameTakesTheFilesDeletedBelowItWithIt(t *testing.T) {
	for _, withJob := range []bool{true, false} {
		b := newPropagationDB(t)
		for i, name := range []string{"C/deleted", "C/new", "C/renamed", "C/gone", "C/moved", "C0", "B/low", "C/elsewhere"} {
			b.file(i+2, name)
			b.copyAt(i+2, "u1", "")
		}
		b.file(10, "C/two")
		b.copyAt(10, "u1", "C/one")
		b.copyAt(9, "u2", "")
		b.exec("UPDATE copies SET gone_ns = 5, gone_kind = 'gone' WHERE file_id = 5")
		b.exec("UPDATE copies SET gone_ns = 5, gone_kind = 'moved' WHERE file_id = 6")
		for _, job := range []struct {
			file         int
			disk, reason string
		}{{2, "u1", "deleted"}, {4, "u1", "renamed"}, {5, "u1", "deleted"}, {6, "u1", "deleted"}, {7, "u1", "deleted"}, {8, "u1", "deleted"}, {9, "u2", "deleted"}, {10, "u1", "deleted"}} {
			b.exec("INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state, reason) VALUES ('trash', ?, 'u2', ?, 'queued', ?)", job.file, job.disk, job.reason)
		}
		b.queueFolders("u1", "C>D")
		op := b.op(50, OpRename, "C", "D")
		job := int64(0)
		if withJob {
			job = int64(b.count("SELECT id FROM jobs WHERE kind = 'rename'"))
		}
		if err := FinishFolderRename(t.Context(), b.sql(), op, job); err != nil {
			t.Fatal(err)
		}
		want := "2:D/deleted 10:D/one"
		if !withJob {
			want = "2:D/deleted 6:D/moved 9:D/elsewhere 10:D/one"
		}
		if got := b.text("SELECT group_concat(file_id || ':' || CAST(old_lpath AS TEXT), ' ') FROM (SELECT * FROM copies WHERE disk_id = 'u1' AND old_lpath IS NOT NULL ORDER BY file_id)"); got != want {
			t.Errorf("job %v: %s, want %s", withJob, got, want)
		}
	}
}

func TestTheFilesBelowAFolderComeAPageAtATime(t *testing.T) {
	b := newPropagationDB(t)
	for i, name := range []string{"C", "C-/x", "C/a", "C/b/c", "C0"} {
		b.file(i+2, name)
	}
	r := NewFileReader(b.sql())
	var got []string
	for range 3 {
		list, err := FilesBelow(t.Context(), r, "C")
		if err != nil {
			t.Fatal(err)
		}
		for i := range list {
			got = append(got, list[i].Path)
		}
	}
	if !slices.Equal(got, []string{"C/a", "C/b/c"}) {
		t.Errorf("%q", got)
	}
}

func TestTheFolderJobsFollowAFurtherRename(t *testing.T) {
	b := newPropagationDB(t)
	b.queueFolders("u1", "Z>Q", "D/s>C/s", "A>C/s/t", "Y>C", "X>C0")
	b.in(func(ctx context.Context, tx *sql.Tx) error { return moveFolderJobs(ctx, tx, "C", "D") })
	if got := b.folderJobs("u1"); got != "A>D/s/t X>C0 Y>D Z>Q" {
		t.Errorf("%s", got)
	}
	b.in(func(ctx context.Context, tx *sql.Tx) error { return dropJobsAbove(ctx, tx, "u1", "Y/e/f") })
	if got := b.folderJobs("u1"); got != "A>D/s/t X>C0 Z>Q" {
		t.Errorf("a copy back below Y: %s", got)
	}
	b.in(func(ctx context.Context, tx *sql.Tx) error { return dropJobsAbove(ctx, tx, "u1", "Zz/f") })
	if got := b.folderJobs("u1"); got != "A>D/s/t X>C0 Z>Q" {
		t.Errorf("a copy back beside Z: %s", got)
	}
}

func TestTheClocksThatRunAreCountedFromTheDebounce(t *testing.T) {
	b := newPropagationDB(t)
	if err := StartClocks(t.Context(), b.sql(), "u1", 9, nil); err != nil {
		t.Fatal(err)
	}
	for i, at := range []int64{100, 200} {
		b.file(i+2, fmt.Sprint(i))
		b.copyAt(i+2, "u1", "")
		if err := StartClocks(t.Context(), b.sql(), "u1", at, []CopyClock{{FileID: int64(i + 2), Kind: "gone"}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ now, count, next int64 }{{140, 2, 150}, {150, 1, 250}, {250, 0, 0}} {
		count, next, err := Waiting(t.Context(), b.sql(), 50, c.now)
		if err != nil || count != c.count || next.Valid != (c.count > 0) || next.Int64 != c.next {
			t.Errorf("at %d: %d, %v, %v; want %d, %d", c.now, count, next, err, c.count, c.next)
		}
	}
	if err := StartClocks(t.Context(), b.sql(), "u1", 300, []CopyClock{{FileID: 2}}); err != nil || b.count("SELECT count(*) FROM copies WHERE gone_ns IS NULL AND gone_kind IS NULL") != 1 {
		t.Errorf("a copy found again: %v", err)
	}
}

func TestADecisionRenamesOnlyTheFilesItNames(t *testing.T) {
	b := newPropagationDB(t)
	b.file(2, "p")
	b.file(3, "q")
	if err := ApplyDecisions(t.Context(), b.sql(), 9, []FileChange{{ID: 1, Path: "a"}, {ID: 2, Path: "p", NewPath: "q"}, {ID: 3, Path: "q", NewPath: "p"}}); err != nil {
		t.Fatal(err)
	}
	if got := b.list("SELECT lpath FROM files ORDER BY id"); got != "a q p" {
		t.Errorf("%q", got)
	}
}

func TestACopyRenamedToItsFilesNameIsBehindNoMore(t *testing.T) {
	b := newPropagationDB(t)
	b.file(2, "n")
	b.file(3, "n2")
	b.copyAt(2, "u1", "o")
	b.copyAt(3, "u1", "o2")
	for i, r := range [][2]string{{"o", "n"}, {"o2", "m2"}} {
		op := b.op(50+i, OpRename, r[0], r[1])
		op.FileKey = fmt.Sprint(i + 2)
		if err := FinishRename(t.Context(), b.sql(), op, &RenameDone{Nlink: 1}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := b.text("SELECT group_concat(coalesce(CAST(old_lpath AS TEXT), 'none') || typeof(old_lpath_key), ' ') FROM (SELECT * FROM copies ORDER BY file_id)"); got != "nonenull m2text" {
		t.Errorf("%s", got)
	}
}

func TestACopyRenamedFromANameNoRowSaysIsPlacedByItsInodeAlone(t *testing.T) {
	b := newPropagationDB(t)
	b.file(2, "A/n")
	b.file(3, "A/l")
	b.file(4, "A/m")
	for id, key := range map[int]string{2: "2", 3: "7", 4: "7"} {
		b.copyAt(id, "u1", "")
		b.exec("UPDATE copies SET file_key = ? WHERE file_id = ?", key, id)
	}
	b.copyAt(2, "u2", "")
	b.exec("UPDATE copies SET file_key = '2' WHERE file_id = 2")
	for i, key := range []string{"2", "7", "9"} {
		op := b.op(60+i, OpRename, "B/n", "B/x")
		op.FileKey = key
		if err := FinishRename(t.Context(), b.sql(), op, &RenameDone{Nlink: 1}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := b.text("SELECT group_concat(file_id || disk_id || coalesce(CAST(old_lpath AS TEXT), '-'), ' ') FROM (SELECT * FROM copies WHERE file_id > 1 ORDER BY file_id, disk_id)"); got != "2u1B/x 2u2- 3u1- 4u1-" {
		t.Errorf("%s", got)
	}
}

func TestTheGuardCountsTheCopiesGoneWithinItsWindow(t *testing.T) {
	b := newPropagationDB(t)
	for i, ts := range []int64{899, 900, 901, 950, 1050} {
		b.exec("INSERT INTO events(ts_ns, level, kind, data) VALUES (?, 'info', 'copy-gone', ?)", ts, fmt.Sprintf(`{"disk":"u1","gone_ns":%d,"nothing_left":%v}`, ts, i == 2))
	}
	g, err := ReadGuard(t.Context(), b.sql(), "u1", 1000, 100)
	if err != nil || g.Events != 3 || g.EventsLeft != 2 {
		t.Errorf("%+v, %v", g, err)
	}
	if upTo, err := ConfirmGuard(t.Context(), b.sql(), "u1", 1000, []RefusedCopy{{FileID: 1}}); err != nil || upTo.Valid || b.count("SELECT count(*) FROM events WHERE kind = ?", EventGuardConfirm)+b.count("SELECT count(*) FROM jobs") != 0 {
		t.Errorf("nothing to confirm: %v, %v", upTo, err)
	}
}

func TestTheIDsARebuildTakesFromTheDisks(t *testing.T) {
	b := newPropagationDB(t)
	entry := func(id int64, name string) FoundTrash {
		return FoundTrash{OpID: id, Path: name, TrashPath: fmt.Sprintf("%d/%s", id, name), Size: 1, FileKey: "7", DeletedNS: 1, ExpiresNS: 2}
	}
	for id, want := range map[int64]bool{0: false, -1: false, 1: true, MaxNamedID: true, MaxNamedID + 1: false} {
		if left, err := ListTrashAgain(t.Context(), b.sql(), "u1", []FoundTrash{entry(id, fmt.Sprint(id))}); (err == nil) != want || len(left) != 0 {
			t.Errorf("operation %d: %v, %d left", id, err, len(left))
		}
	}
	b.exec("UPDATE sqlite_sequence SET seq = ? WHERE name = 'ops'", int64(MaxID-1))
	if got, err := ListTrashRenumbered(t.Context(), b.sql(), []RenumberedTrash{{Disk: "u1", FoundTrash: entry(5, "last")}}); err != nil || len(got) != 1 || got[0].Given != MaxID {
		t.Errorf("the last id: %+v, %v", got, err)
	}
	if _, err := ListTrashRenumbered(t.Context(), b.sql(), []RenumberedTrash{{Disk: "u1", FoundTrash: entry(5, "past")}}); err == nil || !strings.Contains(err.Error(), "past the ids it gives") {
		t.Errorf("past the last id: %v", err)
	}
	for from, want := range map[int64]int64{0: PastUnread, MaxNamedID - PastUnread: MaxNamedID, MaxNamedID: MaxNamedID} {
		if got := past(from); got != want {
			t.Errorf("past %d: %d, want %d", from, got, want)
		}
	}
	for _, id := range []int64{40, 30, 50} {
		if err := StartFilesAfter(t.Context(), b.sql(), id); err != nil {
			t.Fatal(err)
		}
	}
	if got := b.count("SELECT seq FROM sqlite_sequence WHERE name = 'files'"); got != 50 {
		t.Errorf("the files' counter: %d", got)
	}
	if err := StartFilesAfter(t.Context(), b.sql(), 45); err != nil || b.count("SELECT seq FROM sqlite_sequence WHERE name = 'files'") != 50 {
		t.Errorf("the files' counter moved back: %v", err)
	}
	bare := &OldNotSetAside{File: "c", At: "c.rebuild", Want: "c.old", Err: errors.New("no")}
	if got := bare.Error(); strings.Contains(got, ", its log") {
		t.Errorf("no log: %s", got)
	}
}

func TestAChangedCopyIsSettled(t *testing.T) {
	for _, c := range []struct {
		state string
		holds bool
		want  string
	}{
		{"corrupt", true, "ok 20 ok"},
		{"corrupt", false, "ok none conflict"},
		{"ok", false, "ok none ok"},
		{"ok", true, "ok none ok"},
	} {
		b := newPropagationDB(t)
		b.copyAt(1, "u1", "")
		b.exec("UPDATE copies SET state = ?", c.state)
		if err := SettleChanged(t.Context(), b.sql(), 1, &ChangedCopy{Disk: "u1", FileKey: "9", Nlink: 1, Size: 2, MtimeNS: 2, CtimeNS: 2}, c.holds, 20, 15); err != nil {
			t.Fatal(err)
		}
		if got := b.text("SELECT c.state || ' ' || coalesce(c.verified_ns, 'none') || ' ' || f.state FROM copies c JOIN files f ON f.id = c.file_id"); got != c.want {
			t.Errorf("%s, holding %v: %s, want %s", c.state, c.holds, got, c.want)
		}
	}
}

func TestWhatAReplicateJobRemembers(t *testing.T) {
	var none *ReplicateJob
	placed := &ReplicateJob{Placed: &Placed{Op: 3, CtimeNS: 8}}
	if none.PlacedBy(3) != nil || (&ReplicateJob{}).PlacedBy(3) != nil || placed.PlacedBy(4) != nil {
		t.Error("a change time no job recorded for that operation")
	}
	if got := placed.PlacedBy(3); got == nil || *got != 8 {
		t.Errorf("%v", got)
	}
	for text, want := range map[string]bool{"": true, "{}": true, `{"blake3":"zz"}`: false, `{"blake3":"00"}`: false, `{"blake3":"` + strings.Repeat("00", 32) + `"}`: true, "{": false} {
		if err := (&ReplicateJob{}).readPayload(sql.NullString{String: text, Valid: true}); (err == nil) != want {
			t.Errorf("%q: %v", text, err)
		}
	}
	b := newPropagationDB(t)
	b.copyAt(1, "u1", "")
	if err := QueueReplicate(t.Context(), b.sql(), 10, []Queue{{FileID: 1, Src: "u1", Dst: "u2", Replaces: "u1"}}); err != nil {
		t.Fatal(err)
	}
	jobs, err := ReplicateJobs(t.Context(), b.sql(), "a")
	if err != nil || len(jobs) != 1 || jobs[0].Replaces != "u1" {
		t.Fatalf("%+v, %v", jobs, err)
	}
	job := &jobs[0]
	b.exec("CREATE TRIGGER no_seven BEFORE INSERT ON job_chunks WHEN NEW.idx = 7 BEGIN SELECT RAISE(ABORT, 'no'); END")
	if err := RecordChunks(t.Context(), b.sql(), job.ID, 6, make([]byte, 64)); err == nil || !strings.Contains(err.Error(), "chunk 7") {
		t.Errorf("%v", err)
	}
	b.exec("DROP TRIGGER no_seven")
	for _, first := range []int{0, 1, 3, 4} {
		if err := RecordChunks(t.Context(), b.sql(), job.ID, first, bytes.Repeat([]byte{byte(first + 1)}, 32)); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := JobChunks(t.Context(), b.sql(), job.ID); err != nil || len(got) != 64 || got[32] != 2 {
		t.Errorf("up to the hole: %d bytes, %v", len(got), err)
	}
	for replaces, want := range map[string]string{"u1": "atoll user", "": "atoll atoll"} {
		b.exec("UPDATE copies SET created_by = CASE disk_id WHEN 'u1' THEN 'user' ELSE 'atoll' END")
		if replaces == "" {
			want = "user atoll"
		}
		job.Replaces = replaces
		op := b.op(60+len(replaces), OpCreate, "a", "6.part")
		op.Disk = "u2"
		if err := FinishCreate(t.Context(), b.sql(), op, job, &NewCopy{Path: "a", Size: 1, MtimeNS: 1, CtimeNS: 1, FileKey: "9", Nlink: 1}, 30, false); err != nil {
			t.Fatal(err)
		}
		if got := b.text("SELECT group_concat(created_by, ' ') FROM (SELECT * FROM copies ORDER BY disk_id)"); got != want {
			t.Errorf("in place of %q: %s, want %s", replaces, got, want)
		}
	}
}

func TestTheEntriesAWalkDidNotSeeGo(t *testing.T) {
	row := func(path string) EntryRow { return EntryRow{Path: path, Kind: "dir"} }
	for _, c := range []struct {
		what  string
		kept  map[string]bool
		names []string
		want  string
	}{
		{"a whole walk", nil, nil, "new seen"},
		{"a whole walk that could not read one", map[string]bool{"d/x": true}, nil, "d/x new seen"},
		{"a walk below d", nil, []string{"d"}, "e new seen"},
		{"a walk of no name", nil, []string{}, "d d/x e new seen"},
	} {
		b := newPropagationDB(t)
		for _, name := range []string{"d", "d/x", "e", "seen"} {
			b.folder("u1", name)
		}
		b.in(func(ctx context.Context, tx *sql.Tx) error {
			return writeEntries(ctx, tx, "u1", []EntryRow{row("seen"), row("new")}, c.kept, c.names)
		})
		if got := b.list("SELECT lpath FROM entries ORDER BY lpath"); got != c.want {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
	}
}

func TestAFileIsReadWithWhatItsRowsHold(t *testing.T) {
	b := newPropagationDB(t)
	b.file(2, "b")
	b.file(3, "c")
	b.exec("UPDATE files SET rule = 'films', original_disk = 'u2' WHERE id = 2")
	b.copyAt(2, "u1", "old")
	b.copyAt(2, "u2", "")
	list, err := NewFileReader(b.sql()).Next(t.Context())
	if err != nil || len(list) != 3 {
		t.Fatalf("%+v, %v", list, err)
	}
	if list[0].Rule.Valid || list[0].Original.Valid || list[0].Copies != nil || list[2].Copies != nil {
		t.Errorf("no rule, no original, no copy: %+v, %+v", list[0], list[2])
	}
	two := list[1]
	if two.Rule.String != "films" || !two.Rule.Valid || two.Original.String != "u2" || len(two.Copies) != 2 {
		t.Fatalf("%+v", two)
	}
	if two.Copies[0].OldPath == nil || *two.Copies[0].OldPath != "old" || two.Copies[1].OldPath != nil {
		t.Errorf("%v, %v", two.Copies[0].OldPath, two.Copies[1].OldPath)
	}
}

func TestAPlanThatOnlyMarksCopiesIsWritten(t *testing.T) {
	b := newPropagationDB(t)
	b.copyAt(1, "u1", "")
	if err := QueueReplicate(t.Context(), b.sql(), 10, []Queue{{FileID: 1, Src: "u1", Dst: "u2"}}); err != nil {
		t.Fatal(err)
	}
	if err := ApplyPlan(t.Context(), b.sql(), 20, nil, nil, []CopyMark{{FileID: 1, Disk: "u2", State: MarkCanceled}, {FileID: 1, Disk: "u1", State: "stale"}}); err != nil {
		t.Fatal(err)
	}
	if got := b.text("SELECT group_concat(disk_id || ' ' || state) FROM copies"); got != "u1 stale" {
		t.Errorf("%s", got)
	}
}

func TestAHashIsWrittenWithTheChunksItHas(t *testing.T) {
	b := newPropagationDB(t)
	hash, chunks := make([]byte, 32), make([]byte, 64)
	for _, c := range []struct {
		w              HashWrite
		hashes, chunks int
	}{
		{HashWrite{FileID: 1, Chunks: chunks}, 0, 0},
		{HashWrite{FileID: 1, Hash: hash}, 1, 0},
		{HashWrite{FileID: 1, Hash: hash, Chunks: chunks}, 1, 1},
	} {
		if err := WriteHashes(t.Context(), b.sql(), 9, &c.w); err != nil {
			t.Fatal(err)
		}
		if h, n := b.count("SELECT count(*) FROM files WHERE blake3 IS NOT NULL"), b.count("SELECT count(*) FROM file_chunks"); h != c.hashes || n != c.chunks {
			t.Errorf("%d hashes, %d rows of chunks, want %d and %d", h, n, c.hashes, c.chunks)
		}
	}
}

func TestDisksOnOnePhysicalDiskAreLedByTheFirst(t *testing.T) {
	disk := func(id string, position int, device string) Disk {
		return Disk{ID: id, Position: position, Device: device}
	}
	got := SharedDevices([]Disk{disk("e", 5, "sdd"), disk("d", 4, "sda"), disk("c", 1, "sdb,sda"), disk("b", 1, "sdb"), disk("a", 3, "sdc")})
	if len(got) != 3 || got["b"] != "b" || got["c"] != "b" || got["d"] != "b" {
		t.Errorf("%v", got)
	}
}

func TestTheLastOperationTidiedIsAnID(t *testing.T) {
	b := newPropagationDB(t)
	if got, err := FoldersTidiedThrough(t.Context(), b.sql()); err != nil || got != 0 {
		t.Errorf("%d, %v", got, err)
	}
	for text, want := range map[string]bool{"0": true, "7": true, "-1": false, "x": false} {
		b.exec("INSERT OR REPLACE INTO meta(key, value) VALUES (?, ?)", tidiedKey, text)
		if got, err := FoldersTidiedThrough(t.Context(), b.sql()); (err == nil) != want || want && fmt.Sprint(got) != text {
			t.Errorf("%q: %d, %v", text, got, err)
		}
	}
}

func TestWhatTheTrashHoldsOfAnOperation(t *testing.T) {
	b := newPropagationDB(t)
	add := func(id int, disk string, size any) {
		t.Helper()
		b.exec("INSERT INTO ops(id, disk_id, kind, path, path2, started_ns, state) VALUES (?, ?, 'trash', ?, ?, 1, 'done')", id, disk, []byte("a"), []byte(fmt.Sprint(id)))
		b.exec("INSERT INTO trash(id, op_id, disk_id, lpath, trash_path, deleted_ns, expires_ns, size, reason) VALUES (?, ?, ?, ?, ?, 5, 6, ?, 'deleted')", id, id, disk, []byte("a"), []byte(fmt.Sprint(id)), size)
	}
	add(11, "u1", 5)
	add(12, "u1", 7)
	add(13, "u1", nil)
	add(14, "u2", int64(math.MaxInt64-3))
	add(15, "u2", 3)
	if used, err := TrashUsed(t.Context(), b.sql()); err != nil || used["u1"] != 12 || used["u2"] != math.MaxInt64 {
		t.Errorf("%v, %v", used, err)
	}
	add(16, "u2", 10)
	if used, err := TrashUsed(t.Context(), b.sql()); err != nil || used["u2"] != math.MaxInt64 {
		t.Errorf("%v, %v", used, err)
	}
	for id, want := range map[int64]bool{11: true, 99: false} {
		e, there, err := TrashEntryByRow(t.Context(), b.sql(), id)
		if err != nil || there != want || want && e.TrashPath != "11" {
			t.Errorf("row %d: %+v, %v, %v", id, e, there, err)
		}
		e, there, err = TrashEntryOfOp(t.Context(), b.sql(), "a", id)
		if err != nil || there != want || want && e.TrashPath != "11" {
			t.Errorf("operation %d: %+v, %v, %v", id, e, there, err)
		}
	}
	e, _, err := TrashEntryByRow(t.Context(), b.sql(), 11)
	if err != nil {
		t.Fatal(err)
	}
	for kind, event := range map[string]string{OpRestore: "restore", OpUnlink: "purge"} {
		b.exec("DELETE FROM events")
		if _, err := BeginFromTrash(t.Context(), b.sql(), kind, &e, 9); err != nil || b.text("SELECT group_concat(kind) FROM events") != event {
			t.Errorf("%s: %v, event %s", kind, err, b.text("SELECT group_concat(kind) FROM events"))
		}
	}
}

func TestAFolderMadeSaysWhatItStandsForWhenItStandsForOne(t *testing.T) {
	b := newPropagationDB(t)
	for i, like := range []*MkdirLike{nil, {Mode: 0o755}} {
		b.exec("DELETE FROM events")
		op, err := BeginMkdir(t.Context(), b.sql(), "u1", fmt.Sprint(i), like, 9)
		if err != nil || b.count("SELECT count(*) FROM events") != i {
			t.Fatalf("%+v: %v, %d events", like, err, b.count("SELECT count(*) FROM events"))
		}
		got, err := MkdirLikeOf(t.Context(), b.sql(), op.ID)
		if err != nil || (got == nil) != (like == nil) || got != nil && got.Mode != like.Mode {
			t.Errorf("%+v read back as %+v, %v", like, got, err)
		}
	}
}

func TestADiskTakenOutCancelsOnlyTheCopiesItsOperationsMade(t *testing.T) {
	for _, c := range []struct {
		kind, part string
		pending    int
	}{{OpCreate, "5.part", 0}, {OpCreate, "6.part", 1}, {OpTrash, "5.part", 1}} {
		b := newPropagationDB(t)
		b.copyAt(1, "u1", "")
		if err := QueueReplicate(t.Context(), b.sql(), 10, []Queue{{FileID: 1, Src: "u1", Dst: "u2"}}); err != nil {
			t.Fatal(err)
		}
		b.exec(`UPDATE jobs SET payload = '{"part":"5.part"}'`)
		b.exec("INSERT INTO ops(id, disk_id, kind, path, path2, started_ns, state) VALUES (70, 'u2', ?, ?, ?, 1, 'planned')", c.kind, []byte("a"), []byte(c.part))
		if n, err := DropPlannedOn(t.Context(), b.sql(), "u2", 20); err != nil || n != 1 || b.opState(70) != OpUndone {
			t.Fatalf("%d undone, %v", n, err)
		}
		if got := b.count("SELECT count(*) FROM copies WHERE state = 'pending'"); got != c.pending {
			t.Errorf("a %s of %s: %d pending copies, want %d", c.kind, c.part, got, c.pending)
		}
	}
}

func TestANameAnotherBytesHoldIsTakenButByWhatLeaves(t *testing.T) {
	b := newPropagationDB(t)
	b.folder("u1", "q/films")
	for _, c := range []struct {
		except  string
		leaving []string
		want    bool
	}{
		{"none", nil, true},
		{"q/films", nil, false},
		{"q", nil, false},
		{"q/f", nil, true},
		{"none", []string{"other", "q/films"}, false},
		{"none", []string{"q"}, false},
		{"none", []string{"q/f"}, true},
	} {
		if got, err := KeyStaysTaken(t.Context(), b.sql(), "u1", "q/Films", c.except, c.leaving); err != nil || got != c.want {
			t.Errorf("but %q, %q leaving: %v, %v", c.except, c.leaving, got, err)
		}
	}
}

func TestACopyIsLookedForByItsPlace(t *testing.T) {
	b := newPropagationDB(t)
	b.file(2, "b")
	b.copyAt(2, "u1", "old")
	if got, err := CopyOf(t.Context(), b.sql(), "u1", "old", "2"); err != nil || got.FileID != 2 || got.FilePath != "b" || got.Path != "old" {
		t.Errorf("%+v, %v", got, err)
	}
	if got, err := CopyOf(t.Context(), b.sql(), "u1", "none", "2"); err != nil || got.FileID != 0 || got.FilePath != "none" {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestADiskThatHoldsCopiesKeepsBothItsFolders(t *testing.T) {
	b := newPropagationDB(t)
	b.copyAt(1, "u1", "")
	disks, err := Disks(t.Context(), b.sql())
	if err != nil {
		t.Fatal(err)
	}
	same := slices.Clone(disks)
	for _, c := range []struct {
		root, workdir string
		want          bool
	}{{"media", "Atoll", true}, {"other", "Atoll", false}, {"media", "Work", false}} {
		same[0].Root, same[0].Workdir = c.root, c.workdir
		if err := SyncDisks(t.Context(), b.sql(), same); (err == nil) != c.want {
			t.Errorf("%s and %s: %v", c.root, c.workdir, err)
		}
	}
}

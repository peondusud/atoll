package catalog

import (
	"bytes"
	"database/sql"
	"maps"
	"testing"
)

// newReplicateDB is a file a with a user copy on u1, and a copy to make on u2.
func newReplicateDB(t *testing.T) (*testDB, *ReplicateJob) {
	t.Helper()
	b := newPropagationDB(t)
	b.exec("INSERT INTO copies(file_id, disk_id, file_key, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state) VALUES (1, 'u1', '7', 1, 1, 1, 'user', 1, 'ok')")
	if err := QueueReplicate(t.Context(), b.sql(), 10, []Queue{{FileID: 1, Src: "u1", Dst: "u2", Priority: 3}}); err != nil {
		t.Fatal(err)
	}
	jobs, err := ReplicateJobs(t.Context(), b.sql(), "a")
	if err != nil || len(jobs) != 1 {
		t.Fatalf("%+v, %v", jobs, err)
	}
	return b, &jobs[0]
}

// A queued copy is a job and a pending copy, which holds the place of the copy to come: a second one on
// that disk is refused (specs.md §14.1).
func TestQueueReplicate(t *testing.T) {
	b, job := newReplicateDB(t)
	if job.Path != "a" || job.Size != 1 || job.Src != "u1" || job.Dst != "u2" || job.State != JobQueued || job.Priority != 3 || job.Part != "" || job.Hash != nil {
		t.Errorf("%+v", job)
	}
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 'u2' AND state = 'pending' AND created_by = 'atoll' AND first_seen_ns = 10 AND file_key IS NULL AND size IS NULL"); got != 1 {
		t.Errorf("%d pending copies", got)
	}
	if err := QueueReplicate(t.Context(), b.sql(), 11, []Queue{{FileID: 1, Src: "u1", Dst: "u2"}}); err == nil {
		t.Error("queued twice on one disk")
	}
	if got := b.count("SELECT count(*) FROM jobs"); got != 1 {
		t.Errorf("%d jobs, after a refused queue", got)
	}
	// What is below a path, and nothing beside it.
	for path, want := range map[string]int{"": 1, "a": 1, "b": 0, "a/b": 0} {
		jobs, err := ReplicateJobs(t.Context(), b.sql(), path)
		if err != nil || len(jobs) != want {
			t.Errorf("%q: %+v, %v", path, jobs, err)
		}
	}
	b.exec("UPDATE files SET lpath = ? WHERE id = 1", []byte("d/a"))
	for path, want := range map[string]int{"d": 1, "d/a": 1, "d/": 0, "da": 0} {
		if jobs, err := ReplicateJobs(t.Context(), b.sql(), path); err != nil || len(jobs) != want {
			t.Errorf("%q: %+v, %v", path, jobs, err)
		}
	}
}

// The operation of a job names a part of its own, or the one it resumes, and the job owns it while it runs
// (specs.md §14.2).
func TestBeginCreate(t *testing.T) {
	b, job := newReplicateDB(t)
	op, err := BeginCreate(t.Context(), b.sql(), job, 20)
	if err != nil {
		t.Fatal(err)
	}
	if op.Kind != OpCreate || op.Disk != "u2" || op.Path != "a" || op.Path2 != "1.part" || job.Part != "1.part" || job.State != JobRunning {
		t.Errorf("%+v, %+v", op, job)
	}
	if got := b.count("SELECT count(*) FROM events WHERE kind = 'replicate' AND json_extract(data, '$.source') = 'u1' AND json_extract(data, '$.op') = ?", op.ID); got != 1 {
		t.Errorf("%d events", got)
	}
	if err := SetCreateKey(t.Context(), b.sql(), op, "42"); err != nil {
		t.Fatal(err)
	}
	if err := RecordChunks(t.Context(), b.sql(), job.ID, 0, bytes.Repeat([]byte{1}, 64)); err != nil {
		t.Fatal(err)
	}
	if owner, err := JobOfPart(t.Context(), b.sql(), "u2", "1.part"); err != nil || owner == nil || owner.ID != job.ID {
		t.Errorf("owner %+v, %v", owner, err)
	}
	if parts, err := PartsInUse(t.Context(), b.sql(), "u2"); err != nil || !parts["1.part"] || len(parts) != 1 {
		t.Errorf("%v, %v", parts, err)
	}
	// The operation goes undone, the job keeps its part, and the next operation resumes it.
	if err := Undo(t.Context(), b.sql(), op, false, 30); err != nil {
		t.Fatal(err)
	}
	if err := RetryJob(t.Context(), b.sql(), job, sql.NullInt64{}, true); err != nil {
		t.Fatal(err)
	}
	again, err := BeginCreate(t.Context(), b.sql(), job, 40)
	if err != nil {
		t.Fatal(err)
	}
	if again.Path2 != "1.part" || again.ID == op.ID {
		t.Errorf("%+v", again)
	}
	if chunks, err := JobChunks(t.Context(), b.sql(), job.ID); err != nil || len(chunks) != 64 {
		t.Errorf("a resume lost the hashes: %d, %v", len(chunks), err)
	}
	if states, err := PartStates(t.Context(), b.sql(), "u2", []string{"1.part", "2.part", "01.part", "x.part", "1"}); err != nil || !maps.Equal(states, map[string]string{"1.part": "planned"}) {
		t.Errorf("%v, %v", states, err)
	}
	// Dropped, the part goes with its hashes, and the next operation names one of its own.
	if err := RetryJob(t.Context(), b.sql(), job, sql.NullInt64{Int64: 99, Valid: true}, false); err != nil {
		t.Fatal(err)
	}
	if job.Part != "" || job.Attempts != 2 || b.count("SELECT count(*) FROM job_chunks") != 0 || b.count("SELECT count(*) FROM jobs WHERE not_before_ns = 99 AND state = 'queued'") != 1 {
		t.Errorf("%+v", job)
	}
	third, err := BeginCreate(t.Context(), b.sql(), job, 50)
	if err != nil {
		t.Fatal(err)
	}
	if third.Path2 != "3.part" {
		t.Errorf("%+v", third)
	}
}

// A job the reprise put back, its failed operation resolved, counts one attempt more and is due at the time given, or
// at any time when none is (specs.md §14.1): the row and the job read before the reprise say the same.
func TestRetryJobAsLeftGivesTheJobItsTime(t *testing.T) {
	b, job := newReplicateDB(t)
	for i, at := range []sql.NullInt64{{Int64: 123, Valid: true}, {}} {
		op, err := BeginCreate(t.Context(), b.sql(), job, 20)
		if err != nil {
			t.Fatal(err)
		}
		if err := Undo(t.Context(), b.sql(), op, false, 30); err != nil {
			t.Fatal(err)
		}
		if err := Requeue(t.Context(), b.sql(), job, true); err != nil {
			t.Fatal(err)
		}
		if err := RetryJobAsLeft(t.Context(), b.sql(), job, at); err != nil {
			t.Fatal(err)
		}
		if job.State != JobQueued || job.Attempts != int64(i)+1 || job.NotBefore != at {
			t.Errorf("try %d: the job read before is %+v", i, job)
		}
		if got := b.text("SELECT state || ' ' || attempts || ' ' || COALESCE(not_before_ns, 'none') FROM jobs"); got != []string{"queued 1 123", "queued 2 none"}[i] {
			t.Errorf("try %d: the row is %q", i, got)
		}
	}
}

// JobChunks stops at the first index missing: what follows a gap was never verified in order.
func TestJobChunksStopAtAGap(t *testing.T) {
	b, job := newReplicateDB(t)
	if err := RecordChunks(t.Context(), b.sql(), job.ID, 0, bytes.Repeat([]byte{1}, 64)); err != nil {
		t.Fatal(err)
	}
	if err := RecordChunks(t.Context(), b.sql(), job.ID, 3, bytes.Repeat([]byte{2}, 32)); err != nil {
		t.Fatal(err)
	}
	if chunks, err := JobChunks(t.Context(), b.sql(), job.ID); err != nil || len(chunks) != 64 {
		t.Errorf("%d, %v", len(chunks), err)
	}
	if err := DropChunksFrom(t.Context(), b.sql(), job.ID, 1); err != nil {
		t.Fatal(err)
	}
	if got := b.count("SELECT count(*) FROM job_chunks"); got != 1 {
		t.Errorf("%d chunks", got)
	}
}

// A copy made: its pending copy becomes ok with what its part was when verified, the file takes the hash it had
// not, the source is verified, and the job goes with its chunks (specs.md §14.2). What the part was is recorded with
// the hash, for a reprise to read back.
func TestFinishCreate(t *testing.T) {
	for _, tc := range []struct {
		name     string
		known    []byte
		verified int
		gone     bool
		// unverified is a copy a reprise found whose change time may be a write's: it alone is not verified.
		unverified bool
	}{
		{"a file with no hash", nil, 1, false, false},
		{"a file with that hash", bytes.Repeat([]byte{9}, 32), 1, false, false},
		{"a file with another hash", bytes.Repeat([]byte{8}, 32), 0, false, false},
		{"a pending copy gone meanwhile", nil, 1, true, false},
		{"a copy recorded unverified, of a file with no hash", nil, 1, false, true},
		{"a copy recorded unverified, of a file with that hash", bytes.Repeat([]byte{9}, 32), 1, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, job := newReplicateDB(t)
			b.exec("UPDATE files SET blake3 = ? WHERE id = 1", tc.known)
			op, err := BeginCreate(t.Context(), b.sql(), job, 20)
			if err != nil {
				t.Fatal(err)
			}
			if err := RecordChunks(t.Context(), b.sql(), job.ID, 0, bytes.Repeat([]byte{5}, 32)); err != nil {
				t.Fatal(err)
			}
			birth := int64(3)
			look := &PartLook{Size: 1, MtimeNS: 1, CtimeNS: 77, BtimeNS: &birth, Mode: 0o640, UID: 5, GID: 6, Nlink: 1}
			if err := RecordVerified(t.Context(), b.sql(), job, bytes.Repeat([]byte{9}, 32), look); err != nil {
				t.Fatal(err)
			}
			// What a reprise reads back: the hash, and what the part was then.
			if back, err := JobOfPart(t.Context(), b.sql(), "u2", job.Part); err != nil || back == nil || back.Look == nil || *back.Look.BtimeNS != 3 ||
				back.Look.CtimeNS != 77 || back.Look.UID != 5 || !bytes.Equal(back.Hash, job.Hash) || back.Placed != nil {
				t.Fatalf("%+v, %v", back, err)
			}
			// The change time right after the rename, in a commit of its own: a reprise reads it back for its operation
			// alone.
			if err := RecordPlaced(t.Context(), b.sql(), job, op, 99); err != nil {
				t.Fatal(err)
			}
			if back, err := JobOfPart(t.Context(), b.sql(), "u2", job.Part); err != nil || back == nil || back.PlacedBy(op.ID) == nil ||
				*back.PlacedBy(op.ID) != 99 || back.PlacedBy(op.ID+1) != nil || back.Look == nil || !bytes.Equal(back.Hash, job.Hash) {
				t.Fatalf("%+v, %v", back, err)
			}
			if tc.gone {
				b.exec("DELETE FROM copies WHERE disk_id = 'u2'")
			}
			made := &NewCopy{Path: "a", Size: 1, MtimeNS: 1, CtimeNS: 77, FileKey: "88", Nlink: 1, Mode: 0o640}
			if err := FinishCreate(t.Context(), b.sql(), op, job, made, 60, tc.unverified); err != nil {
				t.Fatal(err)
			}
			if got := b.count("SELECT count(*) FROM ops WHERE state = 'done'"); got != 1 {
				t.Errorf("%d done", got)
			}
			if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 'u2' AND state = 'ok' AND created_by = 'atoll' AND file_key = '88' AND ctime_ns = 77 AND first_seen_ns = 60 AND mode = 416"); got != 1 {
				t.Errorf("%d copies made", got)
			}
			want := 2 * tc.verified
			if tc.unverified {
				want = tc.verified
				if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 'u2' AND verified_ns IS NULL"); got != 1 {
					t.Error("the copy is verified")
				}
			}
			if got := b.count("SELECT count(*) FROM copies WHERE verified_ns = 60"); got != want {
				t.Errorf("%d verified", got)
			}
			if got := b.count("SELECT count(*) FROM jobs") + b.count("SELECT count(*) FROM job_chunks"); got != 0 {
				t.Errorf("%d jobs and chunks left", got)
			}
			hashed := b.count("SELECT count(*) FROM files WHERE blake3 = ?", bytes.Repeat([]byte{9}, 32))
			chunked := b.count("SELECT count(*) FROM file_chunks WHERE chunks = ?", bytes.Repeat([]byte{5}, 32))
			switch {
			case tc.known == nil && (hashed != 1 || chunked != 1):
				t.Errorf("hash %d, chunks %d", hashed, chunked)
			case tc.known != nil && chunked != 0:
				t.Errorf("chunks %d, for a file that had a hash", chunked)
			}
		})
	}
}

// A pending copy whose job is running, its operation left planned, is never canceled by a plan, nor taken with its file
// when the file's last copy goes, nor by a modification; one whose job is queued is (specs.md §13.4, §14.1). The plan's
// cancel and the file's going took the job running with them, and its reprise then finished a copy no row knew.
func TestARunningJobKeepsItsPendingCopy(t *testing.T) {
	running := func(t *testing.T) (*testDB, *ReplicateJob) {
		t.Helper()
		b, job := newReplicateDB(t)
		b.exec("INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES ('u3', 'u3', 'ext4', '/u3', 'media', 'Atoll', 'data', 2, '[]', 'online')")
		if err := QueueReplicate(t.Context(), b.sql(), 10, []Queue{{FileID: 1, Src: "u1", Dst: "u3"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := BeginCreate(t.Context(), b.sql(), job, 20); err != nil {
			t.Fatal(err)
		}
		return b, job
	}
	left := func(b *testDB) string {
		t.Helper()
		var copies, jobs string
		if err := b.sql().QueryRowContext(t.Context(), `SELECT
			(SELECT COALESCE(group_concat(disk_id || ' ' || state, ','), '') FROM (SELECT * FROM copies ORDER BY disk_id)),
			(SELECT COALESCE(group_concat(dst_disk || ' ' || state, ','), '') FROM (SELECT * FROM jobs ORDER BY dst_disk))`).Scan(&copies, &jobs); err != nil {
			t.Fatal(err)
		}
		return copies + " | " + jobs
	}
	t.Run("found running", func(t *testing.T) {
		b, _ := running(t)
		copies, err := RunningCopies(t.Context(), b.sql())
		if err != nil || len(copies) != 1 || len(copies[1]) != 1 || copies[1][0] != "u2" {
			t.Errorf("%v, %v", copies, err)
		}
		files, err := RunningFiles(t.Context(), b.sql())
		if err != nil || len(files) != 1 || !files[1] {
			t.Errorf("%v, %v", files, err)
		}
	})
	t.Run("a plan's cancel", func(t *testing.T) {
		b, _ := running(t)
		err := inTransaction(t.Context(), b.sql(), func(tx *sql.Tx) error {
			if err := cancelPlanned(t.Context(), tx, 1, "u2"); err != nil {
				return err
			}
			return cancelPlanned(t.Context(), tx, 1, "u3")
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := left(b); got != "u1 ok,u2 pending | u2 running" {
			t.Errorf("%s", got)
		}
	})
	t.Run("the last copy gone", func(t *testing.T) {
		b, _ := running(t)
		b.exec("DELETE FROM copies WHERE disk_id = 'u1'")
		if err := inTransaction(t.Context(), b.sql(), func(tx *sql.Tx) error { return dropFileIfEmpty(t.Context(), tx, 1) }); err != nil {
			t.Fatal(err)
		}
		if got := left(b); got != "u2 pending | u2 running" {
			t.Errorf("%s", got)
		}
		if got := b.count("SELECT count(*) FROM files"); got != 1 {
			t.Error("the file went with its job running")
		}
	})
	t.Run("a modification", func(t *testing.T) {
		b, _ := running(t)
		m := &Modification{FileID: 1, Path: "a", Kind: ModModified, Src: "u1", Changed: []ChangedCopy{{Disk: "u1", FileKey: "7", Nlink: 1, Size: 2, MtimeNS: 2, CtimeNS: 2}}}
		if err := ApplyModification(t.Context(), b.sql(), 30, m); err != nil {
			t.Fatal(err)
		}
		// The queued copy is owed to its disk: it stays, from the copy that changed (owed-kept, flaw 64).
		if got := left(b); got != "u1 ok,u2 pending,u3 pending | u2 running,u3 queued" {
			t.Errorf("%s", got)
		}
	})
	// What a walk, a restore or its reprise finds at the path, the copy the job left there among them, is recorded for
	// no file whose job to that disk runs, and takes nothing away: atoll scan took Atoll's copy for a user's, its job and
	// pending copy with it, and the decisions the job held then went on (specs.md §14.1, the maintainer's remedy,
	// 2026-12-02). Of another size, it makes no conflict either. On a disk whose job of the file is only queued, what is
	// found takes the pending copy's place, its job with it, as before.
	t.Run("a copy found at its path", func(t *testing.T) {
		for _, size := range []int64{1, 2} {
			b, _ := running(t)
			err := inTransaction(t.Context(), b.sql(), func(tx *sql.Tx) error {
				return writeCopies(t.Context(), tx, "u2", 70, sql.NullInt64{}, []NewCopy{{Path: "a", Size: size, MtimeNS: 1, CtimeNS: 1, FileKey: "5", Nlink: 1}}, nil)
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := left(b); got != "u1 ok,u2 pending,u3 pending | u2 running,u3 queued" {
				t.Errorf("of size %d: %s", size, got)
			}
			if got := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); got != 0 {
				t.Errorf("of size %d: a conflict", size)
			}
		}
		b, _ := running(t)
		err := inTransaction(t.Context(), b.sql(), func(tx *sql.Tx) error {
			return writeCopies(t.Context(), tx, "u3", 70, sql.NullInt64{}, []NewCopy{{Path: "a", Size: 1, MtimeNS: 1, CtimeNS: 1, FileKey: "5", Nlink: 1}}, nil)
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := left(b); got != "u1 ok,u2 pending,u3 ok | u2 running" {
			t.Errorf("on a disk whose job is queued: %s", got)
		}
	})
}

// A job that ends goes with its pending copy, and a copy found where one was pending takes its place, with
// no job left to meet it (specs.md §14.1).
func TestAJobEnds(t *testing.T) {
	b, job := newReplicateDB(t)
	if err := EndJob(t.Context(), b.sql(), job); err != nil {
		t.Fatal(err)
	}
	if got := b.count("SELECT count(*) FROM jobs") + b.count("SELECT count(*) FROM copies WHERE state = 'pending'"); got != 0 {
		t.Errorf("%d left", got)
	}
	if got := b.count("SELECT count(*) FROM files"); got != 1 {
		t.Errorf("%d files, with their source", got)
	}
	// A file whose pending copy was all there was of it, as a stale copy once in the trash can be, goes with it
	// (specs.md §15.4).
	b, job = newReplicateDB(t)
	b.exec("DELETE FROM copies WHERE state <> 'pending'")
	if err := EndJob(t.Context(), b.sql(), job); err != nil {
		t.Fatal(err)
	}
	if got := b.count("SELECT count(*) FROM files"); got != 0 {
		t.Errorf("%d files with no copy", got)
	}
	b, _ = newReplicateDB(t)
	err := inTransaction(t.Context(), b.sql(), func(tx *sql.Tx) error {
		return writeCopies(t.Context(), tx, "u2", 70, sql.NullInt64{}, []NewCopy{{Path: "a", Size: 1, MtimeNS: 1, CtimeNS: 1, FileKey: "5", Nlink: 1}}, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 'u2' AND state = 'ok' AND created_by = 'user'"); got != 1 {
		t.Errorf("%d copies found", got)
	}
	if got := b.count("SELECT count(*) FROM jobs"); got != 0 {
		t.Errorf("%d jobs", got)
	}
}

// A pending copy is nothing on its disk: a walk is not told of it, and it does not count among the disk's
// copies, which the guard reads (specs.md §14.1, §15.6).
func TestAPendingCopyIsNotOnItsDisk(t *testing.T) {
	b, _ := newReplicateDB(t)
	seen := 0
	if err := EachKnownCopy(t.Context(), b.sql(), "u2", func(*KnownCopy) { seen++ }); err != nil {
		t.Fatal(err)
	}
	if seen != 0 {
		t.Errorf("%d known on u2", seen)
	}
	if n, err := CopyCount(t.Context(), b.sql(), "u2"); err != nil || n != 0 {
		t.Errorf("%d, %v", n, err)
	}
	if n, err := CopiesBefore(t.Context(), b.sql(), "u2", 100); err != nil || n != 0 {
		t.Errorf("%d, %v", n, err)
	}
	// With its last real copy gone, a file goes with its pending copies and their jobs.
	err := inTransaction(t.Context(), b.sql(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(t.Context(), "DELETE FROM copies WHERE disk_id = 'u1'"); err != nil {
			return err
		}
		return dropFileIfEmpty(t.Context(), tx, 1)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := b.count("SELECT count(*) FROM files") + b.count("SELECT count(*) FROM jobs") + b.count("SELECT count(*) FROM copies"); got != 0 {
		t.Errorf("%d rows left", got)
	}
}

// The chunks a repair saves go through tmp/ under names of its own, <op-id>.<index>.part, which no column holds: a
// name written so is that repair's, on its disk, and no other operation's (specs.md §14.2, §16.1). PartStates knew
// only <op-id>.part, so that what a repair left in tmp/ was named by nothing, and stayed for good.
func TestPartStatesOfARepair(t *testing.T) {
	b, _ := newReplicateDB(t)
	for _, op := range []struct {
		id          int64
		disk, kind  string
		path2       any
		state       string
		description string
	}{
		{5, "u2", "repair", "2026-01-01/5.chunks/a", "undone", "a repair that saved nothing"},
		{6, "u2", "repair", "2026-01-01/6.chunks/a", "done", "one that saved a chunk"},
		{7, "u2", "repair", "2026-01-01/7.chunks/a", "planned", "one a crash left"},
		{8, "u1", "repair", "2026-01-01/8.chunks/a", "done", "one of another disk"},
		{9, "u2", "create", "9.part", "done", "a copy"},
		{10, "u2", "trash", "2026-01-01/10/a", "done", "a move to the trash"},
	} {
		b.exec("INSERT INTO ops(id, disk_id, kind, path, path2, started_ns, state) VALUES (?, ?, ?, CAST('a' AS BLOB), CAST(? AS BLOB), 1, ?)",
			op.id, op.disk, op.kind, op.path2, op.state)
	}
	names := []string{
		"5.0.part", "5.12.part", "6.3.part", "7.1.part", "9.part",
		// Of another disk, of an operation that is no repair, of none.
		"8.1.part", "9.1.part", "10.1.part", "11.1.part",
		// A repair names no copy's part, and nothing written otherwise than it writes.
		"5.part", "5.01.part", "05.1.part", "5.-1.part", "5.+1.part", "5..part", "5.1.2.part", "5.1.PART", "5.1.part.old", "5.1", "0.1.part",
	}
	want := map[string]string{"5.0.part": "undone", "5.12.part": "undone", "6.3.part": "done", "7.1.part": "planned", "9.part": "done"}
	if states, err := PartStates(t.Context(), b.sql(), "u2", names); err != nil || !maps.Equal(states, want) {
		t.Errorf("%v, %v, want %v", states, err, want)
	}
}

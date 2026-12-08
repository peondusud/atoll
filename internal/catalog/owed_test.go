package catalog

import (
	"reflect"
	"strings"
	"testing"
)

// owedDB gives the catalog of newReplicateDB, a ok on u1 and pending on u2, its job from u1 queued, with two disks more,
// u3 and u4.
func owedDB(t *testing.T) *testDB {
	t.Helper()
	b, _ := newReplicateDB(t)
	b.exec(`INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES
		('u3', 'u3', 'ext4', '/u3', 'media', 'Atoll', 'data', 2, '[]', 'online'),
		('u4', 'u4', 'ext4', '/u4', 'media', 'Atoll', 'data', 3, '[]', 'online')`)
	return b
}

// owed-kept, the maintainer's remedy of 2026-12-08 for flaw 64 of conformance/models/README.md: a modification keeps a
// pending copy's queued replicate job, its source the copy that changed, and drops the file's other queued jobs, a
// deletion's trash job among them, and a pending copy with no job (specs.md §12.3, §14.3, §15.4).
func TestAModificationKeepsWhatIsOwedToADisk(t *testing.T) {
	b := owedDB(t)
	b.exec("INSERT INTO copies(file_id, disk_id, file_key, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state) VALUES (1, 'u3', '8', 1, 1, 1, 'atoll', 1, 'ok')")
	b.exec("INSERT INTO copies(file_id, disk_id, created_by, first_seen_ns, state) VALUES (1, 'u4', 'atoll', 1, 'pending')")
	b.exec("INSERT INTO jobs(kind, file_id, src_disk, dst_disk, priority, state, reason) VALUES ('trash', 1, 'u1', 'u3', 0, 'queued', 'deleted')")
	m := &Modification{FileID: 1, Path: "a", Kind: ModModified, Src: "u3", Stale: []string{"u1"},
		Changed: []ChangedCopy{{Disk: "u3", FileKey: "8", Nlink: 1, Size: 2, MtimeNS: 2, CtimeNS: 2}}}
	if err := ApplyModification(t.Context(), b.sql(), 30, m); err != nil {
		t.Fatal(err)
	}
	var got string
	err := b.sql().QueryRowContext(t.Context(), `SELECT
		(SELECT group_concat(disk_id || ' ' || state, ',') FROM (SELECT * FROM copies ORDER BY disk_id)) || ' | ' ||
		(SELECT group_concat(kind || ' ' || src_disk || '>' || dst_disk || ' ' || state || ' ' || COALESCE(reason, '-'), ',')
			FROM (SELECT * FROM jobs ORDER BY dst_disk, kind))`).Scan(&got)
	if err != nil {
		t.Fatal(err)
	}
	if want := "u1 stale,u2 pending,u3 ok | trash u3>u1 queued overwritten,replicate u3>u2 queued -"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// RefreshCopies names, by file, the pending copies whose replicate job, queued or running, is a stale copy's refresh
// (owed-kept): not a copy of another kind, and no job of the file that is not a replicate one.
func TestRefreshCopies(t *testing.T) {
	b := owedDB(t)
	b.exec("INSERT INTO copies(file_id, disk_id, created_by, first_seen_ns, state) VALUES (1, 'u3', 'atoll', 1, 'pending'), (1, 'u4', 'atoll', 1, 'pending')")
	b.exec(`INSERT INTO jobs(kind, file_id, src_disk, dst_disk, priority, state, payload) VALUES
		('replicate', 1, 'u1', 'u3', 0, 'queued', '{"refresh":true}'),
		('replicate', 1, 'u1', 'u4', 0, 'running', '{"refresh":true}'),
		('trash', 1, 'u2', 'u1', 0, 'queued', '{"refresh":true}')`)
	got, err := RefreshCopies(t.Context(), b.sql())
	if want := map[int64][]string{1: {"u3", "u4"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%v, %v; want %v", got, err, want)
	}
}

// A job a modification keeps forgets its part, the chunk hashes recorded of it and what its verification and its rename
// recorded, as ReplicateJob.dropPart does, and keeps the rest of its payload, a refresh's mark: they are of the version
// before, and a resume trusts them (owed-kept; specs.md §14, §15.4). A job of another file keeps them all.
func TestAModificationKeepsAJobWithoutItsPart(t *testing.T) {
	b := owedDB(t)
	b.exec("INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (2, ?, 1, 1, 1, 'deferred', 'ok', 1, 1)", []byte("b"))
	b.exec("INSERT INTO copies(file_id, disk_id, file_key, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state) VALUES (2, 'u1', '9', 1, 1, 1, 'user', 1, 'ok')")
	b.exec("INSERT INTO copies(file_id, disk_id, created_by, first_seen_ns, state) VALUES (2, 'u2', 'atoll', 1, 'pending')")
	full := `{"part":"7.part","blake3":"` + strings.Repeat("ab", 32) + `","part_look":{"size":1,"mtime_ns":1,"ctime_ns":1,"mode":420,"uid":0,"gid":0,"nlink":1},"placed":{"op":7,"ctime_ns":1},"refresh":true}`
	b.exec("UPDATE jobs SET payload = ? WHERE file_id = 1", full)
	b.exec("INSERT INTO jobs(kind, file_id, src_disk, dst_disk, priority, state, payload) VALUES ('replicate', 2, 'u1', 'u2', 0, 'queued', ?)", full)
	b.exec("INSERT INTO job_chunks(job_id, idx, hash) SELECT id, 0, zeroblob(32) FROM jobs")
	m := &Modification{FileID: 1, Path: "a", Kind: ModModified, Src: "u1",
		Changed: []ChangedCopy{{Disk: "u1", FileKey: "7", Nlink: 1, Size: 2, MtimeNS: 2, CtimeNS: 2}}}
	if err := ApplyModification(t.Context(), b.sql(), 30, m); err != nil {
		t.Fatal(err)
	}
	var got string
	err := b.sql().QueryRowContext(t.Context(), `SELECT group_concat(file_id || ' ' || src_disk || '>' || dst_disk || ' ' || payload || ' ' ||
		(SELECT count(*) FROM job_chunks c WHERE c.job_id = j.id), ' | ') FROM (SELECT * FROM jobs ORDER BY file_id) j`).Scan(&got)
	if err != nil {
		t.Fatal(err)
	}
	if want := `1 u1>u2 {"refresh":true} 0 | 2 u1>u2 ` + full + ` 1`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	jobs, err := ReplicateJobs(t.Context(), b.sql(), "a")
	if err != nil || len(jobs) != 1 || jobs[0].Part != "" || jobs[0].Hash != nil || !jobs[0].Refresh {
		t.Errorf("the job kept reads as %+v, %v", jobs, err)
	}
}

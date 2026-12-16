package catalog

import (
	"bytes"
	"slices"
	"testing"
)

// hash32 is a hash of 32 bytes, each the first of h.
func hash32(h string) []byte { return bytes.Repeat([]byte(h[:1]), 32) }

// The copies of a rival join the file that holds the name (joinRival; specs.md §15.12, Rivals; flaws 98 and 99): each
// moves to that file's row; with one hash, the file stays as it is and each copy keeps its verification; with two, or a
// hash missing, the file is in conflict, a corrupt one keeping its state and holding the conflict, and each copy that
// joined read again. Its rows that follow follow there. A copy pending there with its job queued goes with that job,
// the copy that joins being there.
func TestARivalsCopiesJoinTheFileThatHoldsTheName(t *testing.T) {
	for _, tc := range []struct {
		name               string
		holder, rival      string // the hash of each, "" for none
		state              string
		pending            bool
		wantState          string
		wantHeld, verified bool
	}{
		{"one hash", "11", "11", "ok", false, "ok", false, true},
		{"two hashes", "11", "22", "ok", false, "conflict", false, false},
		{"the holder's hash missing", "", "22", "ok", false, "conflict", false, false},
		{"the rival's hash missing", "11", "", "ok", false, "conflict", false, false},
		{"a corrupt holder", "11", "22", "corrupt", false, "corrupt", true, false},
		{"a copy pending there, its job queued", "11", "11", "ok", true, "ok", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newPropagationDB(t)
			hash := func(h string) any {
				if h == "" {
					return nil
				}
				return hash32(h)
			}
			b.exec("UPDATE files SET blake3 = ?, state = ? WHERE id = 1", hash(tc.holder), tc.state)
			b.exec("INSERT INTO files(id, lpath, size, mtime_ns, blake3, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (2, ?, 1, 1, ?, 1, 'deferred', 'ok', 1, 1)", []byte("b"), hash(tc.rival))
			b.exec("INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, verified_ns, state) VALUES (1, 'u1', 1, 1, 'user', 1, 7, 'ok'), (2, 'u2', 1, 1, 'user', 1, 8, 'ok')")
			if tc.pending {
				b.exec("INSERT INTO copies(file_id, disk_id, created_by, first_seen_ns, state) VALUES (1, 'u2', 'atoll', 2, 'pending')")
				b.exec("INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state) VALUES ('replicate', 1, 'u1', 'u2', ?)", JobQueued)
			}
			change := FileChange{ID: 2, Path: "b", Own: []OwnFile{{Path: "a", Disks: []string{"u2"}, Rival: true, Follow: []RowChange{{Disk: "u2", Follow: true, FollowNlink: 3}}}}}
			if err := ApplyDecisions(t.Context(), b.sql(), 5, []FileChange{change}); err != nil {
				t.Fatal(err)
			}
			if got := b.text("SELECT group_concat(disk_id || ':' || state, ' ') FROM (SELECT * FROM copies WHERE file_id = 1 ORDER BY disk_id)"); got != "u1:ok u2:ok" {
				t.Errorf("the file at the name holds %q", got)
			}
			if got := b.count("SELECT count(*) FROM copies WHERE file_id = 2"); got != 0 {
				t.Errorf("the rival keeps %d copies", got)
			}
			if got := b.count("SELECT count(*) FROM jobs"); got != 0 {
				t.Errorf("%d jobs left", got)
			}
			if got := b.text("SELECT state FROM files WHERE id = 1"); got != tc.wantState {
				t.Errorf("the file is %s, want %s", got, tc.wantState)
			}
			if got := b.count("SELECT conflict_held FROM files WHERE id = 1"); (got == 1) != tc.wantHeld {
				t.Errorf("conflict held: %d", got)
			}
			if got := b.count("SELECT verified_ns IS NOT NULL FROM copies WHERE file_id = 1 AND disk_id = 'u2'"); (got == 1) != tc.verified {
				t.Errorf("the copy that joined verified: %d, want %v", got, tc.verified)
			}
			if got := b.count("SELECT nlink FROM copies WHERE file_id = 1 AND disk_id = 'u2'"); got != 3 {
				t.Errorf("the copy that joined did not follow: nlink %d", got)
			}
			if got := b.count("SELECT verified_ns FROM copies WHERE file_id = 1 AND disk_id = 'u1'"); got != 7 {
				t.Errorf("the holder's own copy verified at %d", got)
			}
		})
	}
}

// Two rivals of one step: the first makes the file at the name, the second's copies join it, in conflict as they hold
// two hashes; the rows that follow a rival follow it there.
func TestTwoRivalsMakeOneFileAtTheirName(t *testing.T) {
	b := newPropagationDB(t)
	b.exec("UPDATE files SET blake3 = ? WHERE id = 1", hash32("1"))
	b.exec("INSERT INTO files(id, lpath, size, mtime_ns, blake3, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (2, ?, 1, 1, ?, 1, 'deferred', 'ok', 1, 1)", []byte("b"), hash32("2"))
	b.exec("INSERT INTO copies(file_id, disk_id, size, mtime_ns, created_by, first_seen_ns, verified_ns, state) VALUES (1, 'u1', 1, 1, 'user', 1, 7, 'ok'), (2, 'u2', 1, 1, 'user', 1, 8, 'ok')")
	list := []FileChange{
		{ID: 1, Path: "a", Own: []OwnFile{{Path: "q", Disks: []string{"u1"}, WithHash: true, Size: 1, MtimeNS: 1, First: 1, Rival: true}}},
		{ID: 2, Path: "b", Own: []OwnFile{{Path: "q", Disks: []string{"u2"}, WithHash: true, Size: 1, MtimeNS: 1, First: 1, Rival: true}}},
	}
	if err := ApplyDecisions(t.Context(), b.sql(), 5, list); err != nil {
		t.Fatal(err)
	}
	if got := b.text("SELECT group_concat(disk_id, ' ') FROM (SELECT disk_id FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = ? ORDER BY disk_id)", []byte("q")); got != "u1 u2" {
		t.Errorf("the file at q holds copies on %q", got)
	}
	if got := b.text("SELECT state FROM files WHERE lpath = ?", []byte("q")); got != "conflict" {
		t.Errorf("the file at q is %s", got)
	}
}

// A trash job takes the disk its row names as its source, else its file change's.
func TestATrashJobTakesTheSourceItsRowNames(t *testing.T) {
	b := newPropagationDB(t)
	b.exec("INSERT INTO disks(id, fs_uuid, fs_type, mount_path, root, workdir, role, position, tags, state) VALUES ('u3', 'u3', 'ext4', '/u3', 'media', 'Atoll', 'data', 2, '[]', 'online')")
	change := FileChange{ID: 1, Path: "a", Src: "u1", Reason: "deleted", Rows: []RowChange{{Disk: "u2", Trash: true, Src: "u3"}, {Disk: "u3", Trash: true}}}
	if err := ApplyDecisions(t.Context(), b.sql(), 5, []FileChange{change}); err != nil {
		t.Fatal(err)
	}
	if got := b.text("SELECT group_concat(src_disk || '>' || dst_disk, ' ') FROM (SELECT * FROM jobs ORDER BY dst_disk)"); got != "u3>u2 u1>u3" {
		t.Errorf("trash jobs %q", got)
	}
}

// FilePathsBelow gives the files at a name and below it, sorted, and none beside it.
func TestFilePathsBelowAName(t *testing.T) {
	b := newPropagationDB(t)
	for i, p := range []string{"d/y", "d", "d/x/z", "dd/x", "d.x", "e"} {
		b.exec("INSERT INTO files(id, lpath, size, mtime_ns, replicas_target, mode, state, first_seen_ns, updated_ns) VALUES (?, ?, 1, 1, 1, 'deferred', 'ok', 1, 1)", i+10, []byte(p))
	}
	got, err := FilePathsBelow(t.Context(), b.sql(), "d")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"d", "d/x/z", "d/y"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

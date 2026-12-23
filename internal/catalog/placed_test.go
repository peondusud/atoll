package catalog

import (
	"fmt"
	"slices"
	"testing"
)

// The copies of a disk at a path, where its rows place them: at the path of their file, or at the old name they are
// still at. One whose file went on to that path is not there, nor is one another disk holds, nor one to be made there.
func TestCopiesPlacedAtGivesWhatTheDiskHoldsAtAPath(t *testing.T) {
	b := newPropagationDB(t)
	const at = "Films/a.mkv"
	for _, r := range []struct {
		id                      int64
		path, disk, key, behind string
		state                   string
	}{
		{101, at, "u1", "11", "", "ok"},
		{101, at, "u2", "12", "", "ok"},
		{102, "Films/b.mkv", "u1", "13", at, "ok"},
		{103, "Films/c.mkv", "u1", "14", "", "ok"},
		{104, "Films/A.mkv", "u1", "15", "", "ok"},
	} {
		if b.count("SELECT count(*) FROM files WHERE id = ?", r.id) == 0 {
			b.exec("INSERT INTO files(id, lpath, lpath_key, size, mtime_ns, first_seen_ns, updated_ns, replicas_target, mode, state) VALUES (?, ?, ?, 1, 1, 1, 1, 0, 'immediate', 'ok')",
				r.id, []byte(r.path), r.path)
		}
		b.exec("INSERT INTO copies(file_id, disk_id, file_key, nlink, size, mtime_ns, ctime_ns, created_by, first_seen_ns, state) VALUES (?, ?, ?, 1, 1, 1, 7, 'user', 1, ?)",
			r.id, r.disk, r.key, r.state)
		if r.behind != "" {
			b.exec("UPDATE copies SET old_lpath = ?, old_lpath_key = ? WHERE file_id = ? AND disk_id = ?", []byte(r.behind), r.behind, r.id, r.disk)
		}
	}
	held := func(disk, path string) []string {
		list, err := CopiesPlacedAt(t.Context(), b.db, disk, path)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, k := range list {
			out = append(out, fmt.Sprintf("%d %s %s at %s, changed %d", k.FileID, k.FileKey.String, k.FilePath, k.Path, k.CtimeNS.Int64))
		}
		return out
	}
	for _, c := range []struct {
		disk, path string
		want       []string
	}{
		{"u1", at, []string{"101 11 Films/a.mkv at Films/a.mkv, changed 7", "102 13 Films/b.mkv at Films/a.mkv, changed 7"}},
		{"u2", at, []string{"101 12 Films/a.mkv at Films/a.mkv, changed 7"}},
		{"u1", "Films/b.mkv", nil},
		{"u1", "Films/c.mkv", []string{"103 14 Films/c.mkv at Films/c.mkv, changed 7"}},
	} {
		if got := held(c.disk, c.path); !slices.Equal(got, c.want) {
			t.Errorf("at %s on %s: %v, want %v", c.path, c.disk, got, c.want)
		}
	}
	b.exec("UPDATE copies SET state = 'pending', file_key = NULL WHERE file_id = 103")
	if got := held("u1", "Films/c.mkv"); got != nil {
		t.Errorf("a copy to be made is given as held: %v", got)
	}
}

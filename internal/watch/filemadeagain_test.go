package watch

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/solver"
)

// The file made again (made-again-replaces, the maintainer's remedy of 2026-12-08 for flaw 68 of
// conformance/models/README.md; specs.md §15.10): a copy a look finds where its disk has no row, at the path of a file
// whose deletion waits for a trash job, is that file made again. A look that writes records its row, with no key and no
// change time, and reports it seen, a copy replaced by a regular file, at the change time and with the links the walk
// found, for the pass to decide once due, never a conflict; a look that writes nothing reports none. The file a, in
// sync on t1 and t2; the user deleted it on t1, the pass decided it, t2's copy waiting for its trash job; then the user
// made it again on t1, another size.
func TestALookReportsAFileMadeAgainAsReplaced(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "the film")
	b.write("t2", "a", "the film")
	b.scan(Options{})
	var id int64
	if err := b.db.QueryRowContext(t.Context(), "SELECT id FROM files WHERE lpath = ?", []byte("a")).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.ExecContext(t.Context(), "DELETE FROM copies WHERE file_id = ? AND disk_id = 't1'", id); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.ExecContext(t.Context(),
		"INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state, reason) VALUES ('trash', ?, 't2', 't2', 'queued', 'deleted')", id); err != nil {
		t.Fatal(err)
	}
	full := filepath.Join(b.dirs["t1"], "media", "a")
	if err := os.Remove(full); err != nil {
		t.Fatal(err)
	}
	b.write("t1", "a", "a film made again, longer")
	var st syscall.Stat_t
	if err := syscall.Lstat(full, &st); err != nil {
		t.Fatal(err)
	}
	b.now += 10_000_000_000

	r, err := LookAtDisk(t.Context(), b.db, b.config, b, &b.config.Disks[0], disks.Verdict{State: disks.Online}, b.now, &Look{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range r.Seen {
		if s.FileID == id {
			t.Errorf("a look that writes nothing reports %+v", s)
		}
	}

	r, err = LookAtDisk(t.Context(), b.db, b.config, b, &b.config.Disks[0], disks.Verdict{State: disks.Online}, b.now, &Look{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	want := CopySeen{FileID: id, Verdict: solver.VerdictReplaced, CtimeNS: st.Ctim.Nano(), Nlink: 1, Regular: true}
	var got []CopySeen
	for _, s := range r.Seen {
		if s.FileID == id {
			got = append(got, s)
		}
	}
	if len(got) != 1 || got[0] != want {
		t.Errorf("seen: %+v, not %+v", got, want)
	}
	if n := b.count(`SELECT COUNT(*) FROM copies WHERE file_id = ? AND disk_id = 't1' AND file_key IS NULL AND ctime_ns IS NULL
		AND state = 'ok' AND created_by = 'user' AND size = ? AND first_seen_ns = ?`, id, len("a film made again, longer"), b.now); n != 1 {
		t.Errorf("t1's row of the file made again: %d, not one with no key and no change time", n)
	}
	if n := b.count("SELECT COUNT(*) FROM files WHERE id = ? AND state = 'conflict'", id); n != 0 {
		t.Error("the file made again is a conflict")
	}
	if n := b.count("SELECT COUNT(*) FROM jobs WHERE file_id = ? AND kind = 'trash' AND reason = 'deleted' AND state = 'queued'", id); n != 1 {
		t.Errorf("the deletion's trash job: %d, not 1 until the pass decides the change", n)
	}
}

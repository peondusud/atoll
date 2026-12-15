package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/trash"
)

// Which corrupt copies left in the root a scrub that writes takes again (leftInRoot; specs.md §16, §17.2): not t2's,
// behind its file's rename, at a.mkv, while an operation is left planned there, which only a reprise resolves, though
// none is at b.mkv, where the healthy copy on t1 is; and the next one all the same, z.mkv's, with none at its name.
func TestACorruptCopyBehindItsFileWaitsForAnOperationPlannedAtItsPlace(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a.mkv", healthyFilm)
		b.write(id, "z.mkv", healthyFilm)
	}
	b.scan(true)
	b.now += int64(month)
	b.rot("t2", "a.mkv", rottenFilm)
	b.scrub(ScrubOptions{Apply: true})
	if got := b.text("SELECT c.state FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = 't2' AND f.lpath = CAST('a.mkv' AS BLOB)"); got != "corrupt" {
		t.Fatalf("t2's copy of a.mkv %s", got)
	}
	z := b.fileID("z.mkv")
	b.exec("UPDATE copies SET state = 'corrupt' WHERE disk_id = 't2' AND file_id = ?", z)
	b.exec("UPDATE files SET lpath = CAST('b.mkv' AS BLOB) WHERE lpath = CAST('a.mkv' AS BLOB)")
	b.exec("UPDATE copies SET old_lpath = CAST('a.mkv' AS BLOB) WHERE disk_id = 't2' AND file_id <> ?", z)
	session, err := trash.Open(t.Context(), b.db, b.config, b, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	b.exec("INSERT INTO ops(disk_id, kind, path, file_key, started_ns, state) VALUES ('t2', 'mkdir', CAST('a.mkv' AS BLOB), '', 1, 'planned')")
	s := &scrubber{db: b.db, machine: b, session: session, opts: ScrubOptions{Apply: true, Quarantine: true}}
	left, err := s.leftInRoot(t.Context(), "t2")
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].FileID != z || left[0].Disk != "t2" {
		t.Errorf("taken again: %+v, want z.mkv's copy on t2 alone", left)
	}
}

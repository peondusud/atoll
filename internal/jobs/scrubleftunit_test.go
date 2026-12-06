package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/trash"
)

// Which corrupt copies left in the root a scrub that writes takes again (leftInRoot; specs.md §16, §17.2): not t2's,
// behind its file's rename, at a.mkv, while an operation is left planned there, which only a reprise resolves, though
// none is at b.mkv, where the healthy copy on t1 is.
func TestACorruptCopyBehindItsFileWaitsForAnOperationPlannedAtItsPlace(t *testing.T) {
	b := rottenOnT2(t, "")
	b.scrub(ScrubOptions{Apply: true})
	if got := b.text("SELECT state FROM copies WHERE disk_id = 't2'"); got != "corrupt" {
		t.Fatalf("t2's copy %s", got)
	}
	b.exec("UPDATE files SET lpath = CAST('b.mkv' AS BLOB)")
	b.exec("UPDATE copies SET old_lpath = CAST('a.mkv' AS BLOB) WHERE disk_id = 't2'")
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
	if len(left) != 0 {
		t.Errorf("taken again: %+v", left)
	}
}

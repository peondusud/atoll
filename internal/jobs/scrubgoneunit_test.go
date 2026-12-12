package jobs

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/trash"
)

// A copy a scrub finds corrupt whose file the catalog holds no more, as a pass may remove it under a dry run, which
// takes no lock (corrupt; specs.md §16, §25): the copy is passed over, as one removed under a scrub is, changed in the
// report and not corrupt, and nothing of a file that is not there is read. Before, the scrub ended there with an
// error (the maintainer, 2026-12-10).
func TestACorruptCopyWhoseFileIsGoneIsPassedOver(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a.mkv", "a film")
	b.scan(false)
	session, err := trash.Open(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	s := &scrubber{db: b.db, machine: b, session: session}
	sd := &ScrubDisk{}
	err = s.corrupt(t.Context(), &b.config.Disks[0], &catalog.ScrubCopy{FileID: b.fileID("a.mkv") + 1000, Path: "a.mkv"}, sd)
	if err != nil {
		t.Fatalf("the scrub ends with %v, want it to go on", err)
	}
	if !slices.Equal(sd.Changed, []string{"a.mkv"}) || len(sd.Corrupt) != 0 || len(sd.Kept) != 0 || s.changed {
		t.Errorf("the copy is reported as %+v, changed %v, want it changed alone", sd, s.changed)
	}
}

// A dry run of a scrub, which takes no lock, under which a pass removes a file whose copy the scrub is reading and
// finds corrupt: that copy is passed over, and the scrub goes on to the next, which it reads and reports (specs.md
// §25; the maintainer, 2026-12-10). Before, the dry run ended at the first with an error, and said nothing of the rest
// of the disk.
func TestADryRunOfAScrubGoesOnPastAFileRemovedUnderIt(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, name := range []string{"a.mkv", "b.mkv"} {
		b.write("t1", name, healthyFilm)
		b.write("t2", name, healthyFilm)
	}
	b.scan(true)
	b.now += int64(month)
	b.rot("t2", "a.mkv", rottenFilm)
	b.rot("t2", "b.mkv", rottenFilm)
	id := b.fileID("a.mkv")
	gone := false
	b.fail[b.dirs["t2"]] = func(call, name string) error {
		if call == "read" && name == "a.mkv" && !gone {
			// A pass of the daemon, between the scrub's look at the copy's row and what it makes of the copy.
			gone = true
			b.exec("DELETE FROM copies WHERE file_id = ?", id)
			b.exec("DELETE FROM files WHERE id = ?", id)
		}
		return nil
	}
	out := b.scrub(ScrubOptions{Disk: "t2"})
	d := diskOf(out, "t2")
	if !gone || d == nil {
		t.Fatalf("the file was removed under the scrub: %v; the report holds %+v", gone, out)
	}
	if !slices.Equal(d.Changed, []string{"a.mkv"}) || !slices.Equal(d.Corrupt, []string{"b.mkv"}) {
		t.Errorf("the scrub reports changed %v and corrupt %v, want a.mkv passed over and b.mkv corrupt", d.Changed, d.Corrupt)
	}
	if got := b.count("SELECT COUNT(*) FROM copies WHERE state = 'corrupt'"); got != 0 {
		t.Errorf("a dry run recorded %d corrupt copies", got)
	}
}

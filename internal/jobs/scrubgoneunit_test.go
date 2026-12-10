package jobs

import (
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/trash"
)

// A copy a scrub finds corrupt whose file the catalog holds no more, as a pass may remove it under a dry run, which
// takes no lock (corrupt; specs.md §16): the scrub ends there, with an error that says so, and reads nothing of a file
// that is not there.
func TestACorruptCopyWhoseFileIsGoneEndsTheScrubSayingSo(t *testing.T) {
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
	if err == nil || !strings.Contains(err.Error(), "a.mkv") || strings.Contains(err.Error(), "%!") {
		t.Errorf("the scrub ends with %v, want an error that names the copy", err)
	}
}

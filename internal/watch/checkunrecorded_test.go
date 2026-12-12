package watch

import (
	"reflect"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/disks"
)

// CheckUnrecorded finds what CheckDisks finds, the verdicts and every disk's row after them, a disk that cannot say
// how full it is counted missing in both, and writes nothing of it: the rows stay as they were, down to when each disk
// was last seen. atoll scrub --dry-run, which takes no lock, reads its disks from it (specs.md §25).
func TestACheckUnrecordedGivesTheRowsAndWritesNone(t *testing.T) {
	b := newBench(t, "d1", "d2")
	b.write("d1", "a", "x")
	b.write("d2", "a", "x")
	b.scan(Options{})
	ctx := t.Context()
	rows := func() string {
		return b.text("SELECT group_concat(id || ' ' || state || ' ' || last_seen_ns, ', ') FROM (SELECT * FROM disks ORDER BY id)")
	}
	before := rows()
	b.now += 1_000_000_000
	b.noSpace = map[string]error{b.dirs["d2"]: syscall.EIO}

	verdicts, list, err := CheckUnrecorded(ctx, b.db, b.config, b, b.now)
	if err != nil {
		t.Fatal(err)
	}
	if len(verdicts) != 2 || verdicts[0].State != disks.Online || verdicts[1].State != disks.Missing || verdicts[1].Reason != disks.IOError {
		t.Errorf("the verdicts: %+v", verdicts)
	}
	if len(list) != 2 || list[0].ID != "d1" || list[0].State != "online" || list[0].LastSeenNS != b.now ||
		list[1].ID != "d2" || list[1].State != "missing" || list[1].LastSeenNS != b.now-1_000_000_000 {
		t.Errorf("the rows: %+v", list)
	}
	if after := rows(); after != before {
		t.Errorf("a check that records nothing wrote the disks' rows: %s, then %s", before, after)
	}

	// The check that records finds the same, and leaves those rows.
	recorded, err := CheckDisks(ctx, b.db, b.config, b, b.now)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(recorded, verdicts) {
		t.Errorf("the check that records: %+v, the one that does not: %+v", recorded, verdicts)
	}
	synced, err := catalog.Disks(ctx, b.db)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(synced, list) {
		t.Errorf("the rows recorded: %+v, those given: %+v", synced, list)
	}
	if rows() == before {
		t.Error("the check that records left the rows as they were: the test tells nothing")
	}
}

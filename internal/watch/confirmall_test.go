package watch

import (
	"context"
	"testing"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/disks"
	"github.com/peondusud/atoll/internal/names"
)

// readCounter is the bench as a machine that counts the reads past the cache, by mount.
type readCounter struct {
	*bench
	reads map[string]int
}

func (r *readCounter) ReadPastCache(fs names.Filesystem, e *disks.MountEntry) disks.DeviceSeen {
	r.reads[e.MountPoint]++
	return r.bench.ReadPastCache(fs, e)
}

// remove-confirms, the maintainer's remedy of flaw 70 (2026-12-09; conformance/models/README.md): the check a removal
// counts from confirms every disk at once, whatever the catalog holds of it, so that a disk whose device fails every
// read behind a mount that answers is missing though no pass found it so. Each disk is read once, a failed one never
// (specs.md §18); the check that records nothing writes no row; the one that records leaves a disk it found missing
// the time it was last seen, and brings it back once its reads answer.
func TestTheConfirmationOfEveryDisk(t *testing.T) {
	b := newBench(t, "d1", "d2", "d3")
	b.write("d1", "a", "x")
	b.write("d2", "a", "x")
	b.scan(Options{})
	ctx := t.Context()
	lastSeen := func(id string) int { return b.count("SELECT last_seen_ns FROM disks WHERE id = ?", id) }
	state := func(id string) string {
		var s string
		if err := b.db.QueryRowContext(ctx, "SELECT state FROM disks WHERE id = ?", id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	seen := lastSeen("d2")
	b.config.Disks[2].State = config.DiskFailed
	b.unread = map[string]bool{b.dirs["d2"]: true, b.dirs["d3"]: true}
	b.now += 1_000_000_000
	m := &readCounter{bench: b, reads: map[string]int{}}

	// The mount check alone, which a disk the catalog holds online gets from every other command, finds d2 there.
	checked, err := CheckOnly(ctx, b.db, b.config, m)
	if err != nil {
		t.Fatal(err)
	}
	if checked[1].State != disks.Online || len(m.reads) != 0 {
		t.Fatalf("the mount check: %+v, reads %v", checked, m.reads)
	}

	only, err := ConfirmOnly(ctx, b.db, b.config, m)
	if err != nil {
		t.Fatal(err)
	}
	if only[0].State != disks.Online || only[1].State != disks.Missing || only[1].Reason != disks.DeviceUnread {
		t.Errorf("the confirmation that records nothing: %+v", only)
	}
	if m.reads[b.dirs["d1"]] != 1 || m.reads[b.dirs["d2"]] != 1 || m.reads[b.dirs["d3"]] != 0 {
		t.Errorf("read past the cache: %v, want d1 and d2 once and d3, failed, never", m.reads)
	}
	if state("d2") != "online" || lastSeen("d2") != seen || lastSeen("d1") != seen {
		t.Error("the confirmation that records nothing wrote a disk's row")
	}

	verdicts, err := ConfirmDisks(ctx, b.db, b.config, m, b.now)
	if err != nil {
		t.Fatal(err)
	}
	if verdicts[0].State != disks.Online || verdicts[1].State != disks.Missing || verdicts[1].Reason != disks.DeviceUnread {
		t.Errorf("the confirmation that records: %+v", verdicts)
	}
	if got := lastSeen("d2"); state("d2") != "missing" || got != seen {
		t.Errorf("d2 is %s, last seen at %d, want missing and %d as before", state("d2"), got, seen)
	}
	if got := lastSeen("d1"); state("d1") != "online" || got != int(b.now) {
		t.Errorf("d1 is %s, last seen at %d, want online and %d", state("d1"), got, b.now)
	}
	if state("d3") != "failed" || m.reads[b.dirs["d3"]] != 0 {
		t.Errorf("d3, failed, is %s and was read %d times", state("d3"), m.reads[b.dirs["d3"]])
	}

	b.unread = nil
	b.now += 1_000_000_000
	if verdicts, err = ConfirmDisks(ctx, b.db, b.config, m, b.now); err != nil {
		t.Fatal(err)
	}
	if verdicts[1].State != disks.Online || state("d2") != "online" || lastSeen("d2") != int(b.now) {
		t.Errorf("its reads answering, d2 is %s by its confirmation and %s in the catalog, last seen at %d, want %d", verdicts[1].State,
			state("d2"), lastSeen("d2"), b.now)
	}
}

// The confirmation of every disk stops with the context, as the check does.
func TestTheConfirmationOfEveryDiskStops(t *testing.T) {
	b := newBench(t, "d1")
	b.scan(Options{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ConfirmOnly(ctx, b.db, b.config, b); err == nil {
		t.Error("ConfirmOnly went on with a context canceled")
	}
	if _, err := ConfirmDisks(ctx, b.db, b.config, b, b.now); err == nil {
		t.Error("ConfirmDisks went on with a context canceled")
	}
}

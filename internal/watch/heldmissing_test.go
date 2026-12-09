package watch

import (
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/disks"
)

// A disk the catalog holds missing is found again only by a confirmation that passes, read at once by the check that
// knows the catalog: a mount answers the check from the cache while its device fails every read. Until then the disk
// stays missing, and its row keeps when it was last seen, so that its grace runs (specs.md §10, §18; the maintainer,
// 2026-12-09). A disk the catalog does not hold missing is read by no check.
func TestTheCheckHoldsADiskMissingUntilItConfirms(t *testing.T) {
	b := newBench(t, "d1", "d2")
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
	// As a session's confirmation leaves a disk whose reads fail.
	if err := catalog.SetDiskState(ctx, b.db, "d2", "missing"); err != nil {
		t.Fatal(err)
	}
	b.unread = map[string]bool{b.dirs["d1"]: true, b.dirs["d2"]: true}
	b.now += 1_000_000_000

	only, err := CheckOnly(ctx, b.db, b.config, b)
	if err != nil {
		t.Fatal(err)
	}
	if only[0].State != disks.Online || only[1].State != disks.Missing || only[1].Reason != disks.DeviceUnread {
		t.Errorf("a check that records nothing: %+v", only)
	}
	if lastSeen("d2") != seen || state("d2") != "missing" || lastSeen("d1") != seen {
		t.Error("a check that records nothing wrote a disk's row")
	}

	verdicts, err := CheckDisks(ctx, b.db, b.config, b, b.now)
	if err != nil {
		t.Fatal(err)
	}
	if verdicts[0].State != disks.Online || verdicts[1].State != disks.Missing || verdicts[1].Reason != disks.DeviceUnread {
		t.Errorf("the check of a session: %+v", verdicts)
	}
	if got := lastSeen("d2"); got != seen || state("d2") != "missing" {
		t.Errorf("d2 is %s, last seen at %d, want missing and %d as before", state("d2"), got, seen)
	}
	if got := lastSeen("d1"); got != int(b.now) || state("d1") != "online" {
		t.Errorf("d1, which the catalog does not hold missing, is %s, last seen at %d, want online and %d", state("d1"), got, b.now)
	}

	// atoll catalog verify checks as a session does: the disk is missing by its check, not walked and then lost.
	compared, err := Compare(ctx, b.db, b.config, b)
	if err != nil {
		t.Fatal(err)
	}
	if r := compared.Disks[1]; r.Verdict.State != disks.Missing || r.Verdict.Reason != disks.DeviceUnread || r.Walked {
		t.Errorf("compared: %+v", r)
	}

	// Its reads answer again: the confirmation passes, and the disk is back, seen now.
	b.unread = nil
	b.now += 1_000_000_000
	if verdicts, err = CheckDisks(ctx, b.db, b.config, b, b.now); err != nil {
		t.Fatal(err)
	}
	if verdicts[1].State != disks.Online || state("d2") != "online" || lastSeen("d2") != int(b.now) {
		t.Errorf("its reads answering, d2 is %s by its check and %s in the catalog, last seen at %d, want %d", verdicts[1].State, state("d2"),
			lastSeen("d2"), b.now)
	}
}

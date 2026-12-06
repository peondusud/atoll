package jobs

import (
	"strings"
	"testing"
)

// owedOf gives what the copy of Films/a.mkv on a disk is owed, the disk of the copy it is owed a set from, or "".
func (b *bench) owedOf(id string) string {
	b.t.Helper()
	var owed *string
	if err := b.db.QueryRowContext(b.t.Context(), "SELECT xattrs_from FROM copies WHERE disk_id = ?", id).Scan(&owed); err != nil {
		b.t.Fatal(err)
	}
	if owed == nil {
		return ""
	}
	return *owed
}

// An attribute set through Atoll's own view while the other copy's disk cannot be written, away or read-only, reaches
// that copy once its disk is back: the pass that gives it to the others records the copy owed the set of the copy
// changed (copies.xattrs_from, migration 0033) and takes the view's operation in, and a later pass that can write to
// its disk gives it the set that copy holds then, the second attribute set meanwhile included, and clears it (specs.md
// §21.2; the maintainer's choice of 2026-12-05, migration 0033 approved on 2026-12-06: before, the copy kept its own
// set for good).
func TestAnAttributeReachesACopyWhoseDiskWasAwayOnceItIsBack(t *testing.T) {
	for _, tc := range []struct {
		name string
		away func(b *bench, mount string, away bool)
	}{
		{"away", func(b *bench, mount string, away bool) { b.gone[mount] = away }},
		{"read-only", func(b *bench, mount string, away bool) { b.ro[mount] = away }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, w, disk, other := xattrPool(t, "")
			tc.away(b, b.dirs[other], true)
			setThroughView(b, w, "Films/a.mkv", "user.DOSATTRIB", "0x20")
			ops := b.settleAll(2)
			if got := strings.Join(xattrOutcomes(ops), " "); !strings.HasPrefix(got, other+":disk-unavailable") {
				t.Errorf("operations xattr %q, want %s disk-unavailable", got, other)
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("not taken in: %+v", open)
			}
			if got := b.owedOf(other); got != disk {
				t.Fatalf("the copy on %s is owed %q, want the set of %s", other, got, disk)
			}
			if got := b.owedOf(disk); got != "" {
				t.Errorf("the copy changed is owed %q", got)
			}
			// A second attribute, set while it is still away: the copy is owed the set as it stands.
			setThroughView(b, w, "Films/a.mkv", "user.org.netatalk.Metadata", "m")
			b.settleAll(2)
			tc.away(b, b.dirs[other], false)
			ops = b.settleAll(2)
			if got := strings.Join(xattrOutcomes(ops), " "); got != other+":applied" {
				t.Errorf("once back, operations xattr %q, want one applied on %s", got, other)
			}
			if got := b.xattrsOf(other, "media/Films/a.mkv"); len(got) != 2 || got["user.DOSATTRIB"] != "0x20" || got["user.org.netatalk.Metadata"] != "m" {
				t.Errorf("%s holds %v", other, got)
			}
			if got := b.count("SELECT count(*) FROM copies WHERE xattrs_from IS NOT NULL"); got != 0 {
				t.Errorf("%d copies still owed a set", got)
			}
			if got := b.holders("Films/a.mkv"); got != "t1:user:ok t2:user:ok" {
				t.Errorf("copies %s", got)
			}
			if got := b.count("SELECT count(*) FROM jobs"); got != 0 {
				t.Errorf("%d jobs: something is copied again", got)
			}
			if again := b.pass(); len(again.Operations) != 0 || len(again.Decisions) != 0 {
				t.Errorf("a pass after: %+v, %+v", again.Decisions, again.Operations)
			}
		})
	}
}

// A copy owed a set that the view then changes holds the user's last set: what it was owed is past, and its set goes
// to the others as it is, the copy away then owed it in turn (specs.md §21.2).
func TestACopyTheViewChangesIsOwedNothingAnyMore(t *testing.T) {
	b, w, disk, other := xattrPool(t, "")
	b.exec("UPDATE copies SET xattrs_from = '" + other + "' WHERE disk_id = '" + disk + "'")
	b.gone[b.dirs[other]] = true
	setThroughView(b, w, "Films/a.mkv", "user.DOSATTRIB", "0x20")
	b.settleAll(2)
	if got := b.owedOf(disk); got != "" {
		t.Errorf("the copy the view changed is still owed %q", got)
	}
	if got := b.owedOf(other); got != disk {
		t.Errorf("the copy away is owed %q, want the set of %s", got, disk)
	}
	delete(b.gone, b.dirs[other])
	b.settleAll(2)
	for _, id := range []string{disk, other} {
		if got := b.xattrsOf(id, "media/Films/a.mkv"); len(got) != 1 || got["user.DOSATTRIB"] != "0x20" {
			t.Errorf("%s holds %v, want the user's last set", id, got)
		}
	}
}

// A copy owed a set keeps what it is owed while its file is in conflict, as nothing says which version the other
// holds, and gets it once that ends; one owed from a copy its file no longer has keeps its own set, and is owed nothing
// any more, as nothing says which set it should hold (specs.md §21.2).
func TestACopyOwedASetWaitsForItsFileAndForgetsASourceGone(t *testing.T) {
	t.Run("in conflict", func(t *testing.T) {
		b, w, disk, other := xattrPool(t, "")
		b.gone[b.dirs[other]] = true
		setThroughView(b, w, "Films/a.mkv", "user.DOSATTRIB", "0x20")
		b.settleAll(2)
		delete(b.gone, b.dirs[other])
		b.exec("UPDATE files SET state = 'conflict'")
		b.passOn(other)
		if got := b.owedOf(other); got != disk {
			t.Errorf("in conflict, the copy is owed %q, want the set of %s still", got, disk)
		}
		if got := b.xattrsOf(other, "media/Films/a.mkv"); len(got) != 0 {
			t.Errorf("in conflict, %s took %v", other, got)
		}
		b.exec("UPDATE files SET state = 'ok'")
		b.passOn(other)
		if got := b.xattrsOf(other, "media/Films/a.mkv"); len(got) != 1 || got["user.DOSATTRIB"] != "0x20" {
			t.Errorf("once the conflict ended, %s holds %v", other, got)
		}
		if got := b.owedOf(other); got != "" {
			t.Errorf("given, the copy is owed %q still", got)
		}
	})
	// The copy it is owed from has its clock running, as a walk found it gone and nothing decided it yet, or its disk
	// was not looked at by this pass: what it holds is not known, and the copy waits for it.
	for _, unsettled := range []string{"clock", "not looked"} {
		t.Run("source "+unsettled, func(t *testing.T) {
			b, w, disk, other := xattrPool(t, "")
			b.gone[b.dirs[other]] = true
			setThroughView(b, w, "Films/a.mkv", "user.DOSATTRIB", "0x20")
			b.settleAll(2)
			delete(b.gone, b.dirs[other])
			if unsettled == "clock" {
				b.exec("UPDATE copies SET gone_ns = ?, gone_kind = 'gone' WHERE disk_id = ?", b.now, disk)
			}
			p := unitPass(t, b, nil)
			if unsettled == "not looked" {
				delete(p.walked, disk)
			}
			if err := p.giveOwedXattrs(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := b.owedOf(other); got != disk {
				t.Errorf("the copy is owed %q, want the set of %s still", got, disk)
			}
			if got := b.xattrsOf(other, "media/Films/a.mkv"); len(got) != 0 {
				t.Errorf("%s took %v", other, got)
			}
			b.exec("UPDATE copies SET gone_ns = NULL, gone_kind = NULL WHERE disk_id = ?", disk)
			if err := unitPass(t, b, nil).giveOwedXattrs(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := b.xattrsOf(other, "media/Films/a.mkv"); len(got) != 1 || got["user.DOSATTRIB"] != "0x20" {
				t.Errorf("its source settled, %s holds %v", other, got)
			}
		})
	}
	t.Run("source gone", func(t *testing.T) {
		b, w, disk, other := xattrPool(t, "")
		b.gone[b.dirs[other]] = true
		setThroughView(b, w, "Films/a.mkv", "user.DOSATTRIB", "0x20")
		b.settleAll(2)
		delete(b.gone, b.dirs[other])
		b.exec("DELETE FROM copies WHERE disk_id = '" + disk + "'")
		b.passOn(other)
		if got := b.owedOf(other); got != "" {
			t.Errorf("its source gone, the copy is owed %q still", got)
		}
		if got := b.xattrsOf(other, "media/Films/a.mkv"); len(got) != 0 {
			t.Errorf("its source gone, %s took %v", other, got)
		}
	})
}

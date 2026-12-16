package jobs

import (
	"database/sql"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/trash"
)

// clockSetBack makes the bench's clock one set back by a duration: the catalog saw a time that much later, the time of
// an event, and gives that time.
func (b *bench) clockSetBack(by time.Duration) int64 {
	b.t.Helper()
	newest := b.now + by.Nanoseconds()
	b.exec("INSERT INTO events(ts_ns, level, kind, data) VALUES (?, 'info', 'trash', '{}')", newest)
	return newest
}

// copyRows gives every copy's row as far as a decision writes it.
func (b *bench) copyRows() string {
	b.t.Helper()
	return b.text(`SELECT group_concat(disk_id || ' ' || state || ' ' || created_by || ' ' || coalesce(size, '-') || ' ' || coalesce(mtime_ns, '-') || ' ' ||
		coalesce(ctime_ns, '-'), ',') FROM (SELECT * FROM copies ORDER BY disk_id)`)
}

// While the wall clock is behind the newest time the catalog saw, the clock guard stands, and no changed copy is
// judged: nothing is read, nothing decided, no row written, in a dry run too. Each changed copy counts in waiting,
// next_due is that time, the pass says that a guard holds something, and no disk is marked unsettled, as the wait may
// last (specs.md §15.4, §15.6). A clock set back stamps a user's write with a change time earlier than its copy's row
// holds, which a pass judges as no user's change. Once the clock is at that time, the change is judged as ever.
func TestAChangedCopyIsNotJudgedWhileTheClockIsBehind(t *testing.T) {
	for _, tc := range []struct {
		name string
		// ahead is how far the row's change time is past the copy's own, or -1 for a row as the scan left it.
		ahead int64
		after string
	}{
		{"a write whose change time is later than its row's", -1, "modified"},
		// The limit of §15.6: what the clock stamped while it was behind stays stamped, and is a conflict afterwards,
		// both versions kept.
		{"a write the clock set back stamped earlier than its row", int64(time.Hour), "conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			b.write("t1", "a", "content")
			b.write("t2", "a", "content")
			b.scan(true)
			b.changeAgain("t1", "a", "x")
			ctime := b.ctimeOf("t1", "a")
			if tc.ahead >= 0 {
				b.exec("UPDATE copies SET ctime_ns = ? WHERE disk_id = 't1'", ctime+tc.ahead)
			}
			b.now = ctime + settleNS
			// With the clock right, a dry run counts the changed copy as due: nothing waits, for no time.
			if out := b.dryPass(); out.Waiting != 0 || out.NextDue.Valid || out.ClockBehindNS != 0 || out.Held {
				t.Fatalf("a dry run before the clock is set back: %+v", out)
			}
			newest := b.clockSetBack(time.Hour)
			rows, events := b.copyRows(), b.count("SELECT count(*) FROM events")
			reads := b.countReads()
			for i, out := range []*Outcome{b.dryPass(), b.pass(), b.pass()} {
				if len(out.Decisions)+len(out.Operations) != 0 || out.Waiting != 1 || out.NextDue != (sql.NullInt64{Int64: newest, Valid: true}) ||
					out.ClockBehindNS != newest || !out.Held || len(out.Unsettled) != 0 || len(out.Guards) != 0 || out.Partial {
					t.Fatalf("pass %d under the guard: %+v", i, out)
				}
			}
			if *reads != 0 {
				t.Errorf("%d reads of content under the guard", *reads)
			}
			if got := b.copyRows(); got != rows {
				t.Errorf("the rows changed: %s, were %s", got, rows)
			}
			if got := b.text("SELECT state FROM files"); got != "ok" {
				t.Errorf("the file is %s", got)
			}
			if got := b.count("SELECT count(*) FROM events"); got != events {
				t.Errorf("%d events, were %d", got, events)
			}
			if b.read("t2", "a") != "content" {
				t.Error("the other copy was touched")
			}
			// A nanosecond before that time, it still stands.
			b.now = newest - 1
			if out := b.pass(); len(out.Decisions) != 0 || out.Waiting != 1 || out.ClockBehindNS != newest {
				t.Fatalf("a nanosecond before: %+v", out)
			}
			b.now = newest
			out := b.pass()
			if !slices.Equal(out.Decisions, []Decision{{Path: "a", Kind: tc.after}}) || out.ClockBehindNS != 0 || out.Held {
				t.Fatalf("once the clock is there: %+v", out)
			}
		})
	}
}

// A file a pass of the daemon left to read is not judged by the slice that follows either, once the clock is behind
// (specs.md §15.6, §15.13): the slice reads nothing of it, counts its changed copy in waiting, and leaves it to the
// pass that follows the guard.
func TestAReadLeftByAPassWaitsWhileTheClockIsBehind(t *testing.T) {
	b := touched(t)
	out := b.passLater()
	if len(out.ToRead) != 1 || out.ClockBehindNS != 0 {
		t.Fatalf("%+v", out)
	}
	newest := b.clockSetBack(time.Hour)
	rows := b.copyRows()
	reads := b.countReads()
	said, left := b.readChanged(out.ToRead, farNS)
	if len(left) != 0 || len(said.Decisions)+len(said.Operations) != 0 || said.Waiting != 1 || said.NextDue != (sql.NullInt64{Int64: newest, Valid: true}) ||
		said.ClockBehindNS != newest || !said.Held || *reads != 0 {
		t.Fatalf("the slice under the guard: %+v, %d left, %d reads", said, len(left), *reads)
	}
	if got := b.copyRows(); got != rows {
		t.Errorf("the rows changed: %s, were %s", got, rows)
	}
	// The pass of the daemon holds it too, and leaves nothing to read.
	if out = b.passLater(); len(out.ToRead) != 0 || out.Waiting != 1 || out.ClockBehindNS != newest || !out.Held {
		t.Fatalf("the pass under the guard: %+v", out)
	}
	b.now = newest
	if out = b.passLater(); len(out.ToRead) != 1 || out.Waiting != 0 || out.ClockBehindNS != 0 || out.Held {
		t.Fatalf("the pass once the clock is there: %+v", out)
	}
}

// While the clock guard stands a scrub writes no corrupt copy's chunks back: their change time would be stamped by a
// clock behind, which the copy's row would keep. It moves the copy to the trash instead, as invariant 14 wants a
// corrupt copy gone as soon as a healthy one allows, and the copy that takes its place waits for the clock (flaw 93 of
// conformance/models/README.md, the maintainer's remedy "the copies wait", 2026-12-15; specs.md §15.6, §16.1).
func TestAScrubMovesACorruptCopyToTheTrashWhileTheClockIsBehind(t *testing.T) {
	b, data := repairBench(t, "")
	b.rotChunks("t2", "a.mkv", data, 1)
	b.clockSetBack(time.Hour)
	out := b.scrub(ScrubOptions{Apply: true, Quarantine: true})
	t2 := diskOf(out, "t2")
	if !slices.Equal(t2.Corrupt, []string{"a.mkv"}) || len(t2.Repaired) != 0 || !slices.Equal(t2.Quarantined, []string{"a.mkv"}) || out.Partial {
		t.Fatalf("%+v", out)
	}
	if got := b.text("SELECT group_concat(kind) FROM ops"); got != "trash" {
		t.Errorf("ops %s", got)
	}
	if got := b.text("SELECT reason FROM trash"); got != "quarantined" {
		t.Errorf("the trash holds %q", got)
	}
	if got := b.read("t1", "a.mkv"); got != string(data) {
		t.Error("the healthy copy changed")
	}
	// Without --yes it says so too.
	b2, data2 := repairBench(t, "")
	b2.rotChunks("t2", "a.mkv", data2, 1)
	b2.clockSetBack(time.Hour)
	said := diskOf(b2.scrub(ScrubOptions{Apply: true}), "t2")
	if len(said.Repaired) != 0 || !slices.Equal(said.Quarantined, []string{"a.mkv"}) {
		t.Fatalf("without --yes: %+v", said)
	}
}

// atoll repair --yes writes nothing while the clock guard stands: it says what it would repair, as without --yes, and
// that the guard held it. Once the clock is there, it repairs (flaw 93, specs.md §15.6, §16.1).
func TestARepairWaitsWhileTheClockIsBehind(t *testing.T) {
	b, data := repairBench(t, "")
	b.rotChunks("t2", "a.mkv", data, 0, 2)
	b.scrub(ScrubOptions{Apply: true})
	newest := b.clockSetBack(time.Hour)
	held := b.repair(RepairOptions{Apply: true})
	if len(held.Items) != 1 || held.Items[0] != (RepairItem{Disk: "t2", Path: "a.mkv", Mode: RepairChunk, Chunks: 2, Outcome: OutcomeToRepair}) || held.Applied || !held.ClockHeld {
		t.Fatalf("%+v", held)
	}
	if b.count("SELECT count(*) FROM ops") != 0 || b.read("t2", "a.mkv") == string(data) {
		t.Fatal("something was written")
	}
	b.now = newest
	done := b.repair(RepairOptions{Apply: true})
	if len(done.Items) != 1 || done.Items[0].Outcome != trash.OutcomeRepaired || done.ClockHeld {
		t.Fatalf("%+v", done)
	}
	if b.read("t2", "a.mkv") != string(data) {
		t.Error("not repaired")
	}
}

// While the clock guard stands a pass renames no copy behind its file's name: a rename changes the copy's change time,
// which its row would keep, stamped by a clock behind. The copy stays at its old name, counted as waiting, and is
// renamed once the clock is there (flaw 93 of conformance/models/README.md, the maintainer's remedy "the copies
// wait", 2026-12-15; specs.md §15.6).
func TestARenameWaitsWhileTheClockIsBehind(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.write("t1", "a", "content")
	b.write("t2", "a", "content")
	b.scan(true)
	b.rename("t1", "a", "c")
	b.pass()
	b.now += 30_000_000_000
	newest := b.clockSetBack(time.Hour)
	for i, out := range []*Outcome{b.dryPass(), b.pass()} {
		for _, op := range out.Operations {
			if op.Kind == KindRename {
				t.Fatalf("pass %d renamed under the guard: %+v", i, out)
			}
		}
		if out.Waiting == 0 || !out.Held || out.ClockBehindNS != newest {
			t.Fatalf("pass %d under the guard: %+v", i, out)
		}
	}
	if b.read("t2", "a") != "content" {
		t.Fatal("the copy on t2 left its name")
	}
	b.now = newest
	out := b.pass()
	if !slices.ContainsFunc(out.Operations, func(op Operation) bool { return op.Disk == "t2" && op.Kind == KindRename && op.To == "c" }) || out.Held {
		t.Fatalf("once the clock is there: %+v", out)
	}
	if b.read("t2", "c") != "content" {
		t.Fatal("the copy on t2 is not at its file's name")
	}
}

// While the clock guard stands a file does not leave the SSD cache: its transfer makes a copy on a data disk, whose
// change time would be stamped by a clock behind. It waits, and runs once the clock is there (flaw 93, specs.md §15.6,
// §19). Its window opens the hour the test runs and closes three hours later, so that it holds both the bench's time and
// the newest one, an hour later: windowOpen, from the hour the tests began, closed before that time once they had run
// past the next hour (the CI, 2026-12-16).
func TestATransferWaitsWhileTheClockIsBehind(t *testing.T) {
	hour := time.Now().UTC().Hour()
	b := cacheBench(t, "[cache]\nenabled = true\nmin_age = \"0s\"\n"+fmt.Sprintf("[replication]\nwindow = \"%02d:00-%02d:00\"\n", hour, (hour+3)%24))
	for _, id := range []string{"c", "t1", "t2"} {
		b.write(id, "a", "x")
	}
	b.scan(true)
	newest := b.clockSetBack(time.Hour)
	out := b.pass()
	if got := outcomeOf(out, KindTransfer, "a"); got != "" || !b.exists("c", "media/a") {
		t.Fatalf("a transfer under the guard: %q", got)
	}
	// The transfer alone waits, due when the clock is there.
	if out.Waiting != 1 || !out.Held || out.NextDue != (sql.NullInt64{Int64: newest, Valid: true}) {
		t.Errorf("under the guard: %+v", out)
	}
	b.now = newest
	out = b.pass()
	if got := outcomeOf(out, KindTransfer, "a"); got != OutcomeTransferred || b.exists("c", "media/a") {
		t.Fatalf("once the clock is there: %q", got)
	}
}

// While the clock guard stands an attribute set through Atoll's own view reaches no other copy: setting it changes that
// copy's change time, which its row would keep, stamped by a clock behind. The view's operation waits, not taken in, and
// the attribute goes to the others once the clock is there (flaw 93, specs.md §15.6, §21.2). Each operation waits, of
// two files, not the first alone: one waiting holds back only the later ones at its own path.
func TestAnAttributeWaitsWhileTheClockIsBehind(t *testing.T) {
	b, w, _, _ := xattrPool(t, "")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Films/b.mkv", "b film")
	}
	b.scan(true)
	// The disk of each file's copy the view does not present, which the attribute set through it reaches later.
	other := map[string]string{}
	for _, path := range []string{"Films/a.mkv", "Films/b.mkv"} {
		n, err := w.Tree().Lookup(t.Context(), path)
		if err != nil || n == nil {
			t.Fatalf("%s presents %+v, %v", path, n, err)
		}
		other[path] = map[string]string{"t1": "t2", "t2": "t1"}[n.Disk]
	}
	setThroughView(b, w, "Films/a.mkv", "user.DOSATTRIB", "0x20")
	setThroughView(b, w, "Films/b.mkv", "user.rating", "5")
	newest := b.clockSetBack(time.Hour)
	ops := b.settleAll(2)
	if got := xattrOutcomes(ops); len(got) != 0 {
		t.Fatalf("operations xattr under the guard: %v", got)
	}
	if open := b.openViewOps(); len(open) != 2 {
		t.Errorf("%d operations of the view open under the guard, want both", len(open))
	}
	for path, id := range other {
		if got := b.xattrsOf(id, "media/"+path); len(got) != 0 {
			t.Fatalf("%s on %s holds %v under the guard", path, id, got)
		}
	}
	b.now = newest
	ops = b.settleAll(2)
	if got := xattrOutcomes(ops); len(got) != 2 {
		t.Errorf("once the clock is there, operations xattr %q", got)
	}
	for _, id := range []string{"t1", "t2"} {
		if got := b.xattrsOf(id, "media/Films/a.mkv"); got["user.DOSATTRIB"] != "0x20" {
			t.Errorf("a.mkv on %s holds %v", id, got)
		}
		if got := b.xattrsOf(id, "media/Films/b.mkv"); got["user.rating"] != "5" {
			t.Errorf("b.mkv on %s holds %v", id, got)
		}
	}
}

// While the clock guard stands the link guard makes no link: a link changes its file's change time, which the copy's
// row would keep, stamped by a clock behind. The links are made once the clock is there (flaw 93, specs.md §15.6, §17).
func TestTheLinkGuardWaitsWhileTheClockIsBehind(t *testing.T) {
	b := newBenchWith(t, "[trash]\nlink_guard = true\n", "t1", "t2")
	b.write("t1", "a", "content")
	b.write("t2", "a", "content")
	b.scan(true)
	newest := b.clockSetBack(time.Hour)
	rows := b.copyRows()
	b.pass()
	if got := b.links("t1"); len(got) != 0 {
		t.Fatalf("links made under the guard: %v", got)
	}
	if got := b.count("SELECT count(*) FROM ops WHERE kind = 'link'"); got != 0 {
		t.Errorf("%d operations link under the guard", got)
	}
	if got := b.copyRows(); got != rows {
		t.Errorf("the rows changed: %s, were %s", got, rows)
	}
	b.now = newest
	b.pass()
	if got := b.links("t1"); len(got) != 1 {
		t.Fatalf("once the clock is there, links %v", got)
	}
}

package jobs

import (
	"fmt"
	"slices"
	"syscall"
	"testing"
)

// What a dry run lists of the renames an operation of Atoll's own view holds (viewHolds; specs.md §15.12; flaw 109 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-18, "view asked too").

// namesMoved gives the renames an outcome lists as made, a folder's and a copy's, in their order.
func namesMoved(out *Outcome) []string {
	list := []string{}
	for _, op := range out.Operations {
		if (op.Kind == KindFolder || op.Kind == KindRename) && slices.Contains([]string{OutcomeToRename, "renamed"}, op.Outcome) {
			list = append(list, fmt.Sprintf("%s %s %s>%s", op.Disk, op.Kind, op.Path, op.To))
		}
	}
	return list
}

// dryAsPass checks that a dry run lists the renames want, and that the pass right after it makes them.
func dryAsPass(t *testing.T, b *bench, when string, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	dry := b.dryPass()
	if got := namesMoved(dry); !slices.Equal(got, want) {
		t.Errorf("%s, the dry run lists %q, not %q (%+v)", when, got, want, dry.Operations)
	}
	out := b.pass()
	if got := namesMoved(out); !slices.Equal(got, want) {
		t.Errorf("%s, the pass renames %q, not %q (%+v)", when, got, want, out.Operations)
	}
	b.now += settleNS + 60_000_000_000
}

// viewRow journals an operation of the view as it stands there, planned or done.
func (b *bench) viewRow(kind, disk, path, path2, state string) {
	b.t.Helper()
	b.exec("INSERT INTO view_ops(kind, disk_id, lpath, lpath2, folder, file_key, state, at_ns) VALUES (?, ?, CAST(? AS BLOB), CAST(NULLIF(?, '') AS BLOB), 0, '', ?, ?)",
		kind, disk, path, path2, state, b.now)
}

// A copy's rename waits for an operation of the view left planned at its new name: b is on t1 and t2; the view renames
// a to c on t1, whose disk is lost during it; a user renames b to c on t2. Once the view's operation is settled, the
// dry run lists the rename, and the pass makes it.
func TestADryRunHoldsACopysRenameForTheView(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n", "t1", "t2")
	b.write("t1", "Films/a.mkv", "film a")
	b.write("t1", "Films/b.mkv", "film b")
	b.write("t2", "Films/b.mkv", "film b")
	b.scan(true)
	b.realClock()
	b.pass()
	b.fail[b.dirs["t1"]] = func(call, _ string) error {
		if call == "rename" {
			return syscall.EIO
		}
		return nil
	}
	if err := b.viewOf().Rename(t.Context(), "Films/a.mkv", "Films/c.mkv", false, viewer); err == nil {
		t.Fatal("the view's rename is made")
	}
	delete(b.fail, b.dirs["t1"])
	pastTick()
	b.rename("t2", "Films/b.mkv", "Films/c.mkv")
	b.realClock()
	b.now += settleNS + 60_000_000_000
	b.pass()
	b.now += settleNS + 60_000_000_000
	dryAsPass(t, b, "while the view's operation is planned")
	b.exec("UPDATE view_ops SET state = 'undone'")
	dryAsPass(t, b, "once it is undone", "t1 rename Films/b.mkv>Films/c.mkv")
}

// So does a swap of two names, at the first rename it would journal or at the second alone: the view's rename of a to
// b, done past the first operation left planned, holds b's to a, and is a's own.
func TestADryRunHoldsASwapForTheView(t *testing.T) {
	for _, c := range []struct {
		name string
		rows func(b *bench)
	}{
		{"an operation planned at one name", func(b *bench) { b.viewRow("create", "t2", "b", "", "planned") }},
		{"the second rename held alone", func(b *bench) {
			b.viewRow("create", "t2", "elsewhere", "", "planned")
			b.viewRow("rename", "t1", "a", "b", "done")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "a", "film a")
				b.write(id, "b", "the film b")
			}
			b.scan(true)
			b.rename("t1", "a", "c")
			b.rename("t1", "b", "a")
			b.rename("t1", "c", "b")
			b.pass()
			b.now += settleNS + 60_000_000_000
			c.rows(b)
			dryAsPass(t, b, "while the view holds it")
			if got := b.readMedia("t2", "a"); got != "film a" {
				t.Fatalf("t2's a holds %q: it was swapped", got)
			}
			b.exec("UPDATE view_ops SET state = 'undone'")
			dryAsPass(t, b, "once nothing holds it", "t2 rename a>b", "t2 rename b>a")
		})
	}
}

// A folder's job held by the view goes, its copies following one by one, which the operation does not touch.
func TestADryRunListsTheCopiesOfAFolderTheViewHolds(t *testing.T) {
	for _, held := range []bool{true, false} {
		t.Run(fmt.Sprintf("held %v", held), func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "D/x.mkv", "film x")
				b.write(id, "D/y.mkv", "the film y")
			}
			b.scan(true)
			b.rename("t1", "D", "E")
			b.pass()
			b.now += settleNS + 60_000_000_000
			want := []string{"t2 folder D>E"}
			if held {
				b.viewRow("create", "t2", "E/new.mkv", "", "planned")
				want = []string{"t2 rename D/x.mkv>E/x.mkv", "t2 rename D/y.mkv>E/y.mkv"}
			}
			dryAsPass(t, b, "the folder renamed", want...)
			if !b.exists("t2", "media/E/x.mkv") {
				t.Error("t2's copies did not follow")
			}
		})
	}
}

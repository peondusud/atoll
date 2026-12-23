package jobs

import (
	"fmt"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/trash"
)

// A program that keeps a backup saves so: the old version renamed, then the new one made at its name. The pass that
// takes the rename asks for the next at once, which gives the new file its row and makes its copies, and then for none
// (specs.md §15.12, The next pass, at once; conformance/models/README.md, observation 26, its second form). Before, the
// new file waited for the next event there, or for the rescan: one copy of it alone, in no row of the catalog.
func TestANewFileAtANameARenameFreedIsTakenInAtOnce(t *testing.T) {
	const name, backup = "A/g.mkv", "A/g.old.mkv"
	for _, form := range []struct {
		name string
		act  func(b *bench)
		left string // what every disk then holds at the name of the backup
	}{
		{"renamed directly", func(b *bench) {
			b.rename("t1", name, backup)
			b.write("t1", name, "the version saved")
		}, "film A/g"},
		{"renamed through the view", func(b *bench) {
			if err := b.gatedView().Rename(t.Context(), name, backup, false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			saveThroughView(t, b, "t1", name, "the version saved")
		}, "film A/g"},
		{"deleted through the view", func(b *bench) {
			if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			saveThroughView(t, b, "t1", name, "the version saved")
		}, "absent"},
	} {
		t.Run(form.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2")
			for _, id := range b.ids() {
				b.write(id, name, "film A/g")
			}
			b.scan(true)
			b.passes(1)
			pastTick()
			b.realClock()
			form.act(b)
			pastTick()
			restsAsTheDaemon(t, b)
			for _, id := range b.ids() {
				if got := b.readMedia(id, name); got != "the version saved" {
					t.Errorf("%s holds %q at %s", id, got, name)
				}
				if got := b.readMedia(id, backup); got != form.left {
					t.Errorf("%s holds %q at %s, want %q", id, got, backup, form.left)
				}
			}
		})
	}
}

// So does the pass that renames a file one of whose copies is behind, its trash job dropped with those of its file as the
// decision is recorded: the next sends that copy to the trash, and makes it again (specs.md §15.4). Before, it stayed in
// media/ with the version before until the next event or rescan, where mergerfs may present it (invariant 14).
func TestAStaleCopyARenameTookGoesToTheTrashAtOnce(t *testing.T) {
	const name, to = "A/g.mkv", "A/h.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2")
	for _, id := range b.ids() {
		b.write(id, name, "film A/g")
	}
	b.scan(true)
	b.passes(1)
	pastTick()
	b.write("t2", name, "the version edited")
	pastTick()
	b.realClock()
	b.ro = map[string]bool{b.dirs["t1"]: true}
	b.passes(2)
	b.ro = nil
	if n := b.count("SELECT count(*) FROM copies WHERE disk_id = 't1' AND state = 'stale'"); n != 1 {
		t.Fatalf("%d copies of t1 are stale: %s", n, b.filesLine())
	}
	b.rename("t1", name, to)
	pastTick()
	restsAsTheDaemon(t, b)
	for _, id := range b.ids() {
		if got := b.readMedia(id, to); got != "the version edited" {
			t.Errorf("%s holds %q at %s", id, got, to)
		}
	}
}

// So does the pass that decides a file deleted, one copy of it gone and another moved to the name of another file, when
// the last is on a disk failed or taken out: no trash job runs there, whose end would have asked for the next, which
// gives the copy that moved to the file of its new name (specs.md §15.12, Rivals). Before, the two films at that name
// were told as a conflict at the next event there or rescan alone.
func TestACopyOntoAnotherNameIsDecidedAtOnceWithItsFilesOtherCopiesLost(t *testing.T) {
	const name, to = "A/g.mkv", "A/h.mkv"
	for _, how := range []string{"failed", "retired"} {
		for _, direct := range []string{"propagate", "restore"} {
			t.Run(how+" "+direct, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
				for _, id := range b.ids() {
					b.write(id, name, "film A/g")
				}
				b.write("t3", to, "film A/h")
				b.scan(true)
				b.passes(1)
				pastTick()
				b.rename("t1", name, to)
				b.remove("t3", name)
				pastTick()
				b.neverReadAgain(how, "t2")
				restsAsTheDaemon(t, b)
				if state := b.text("SELECT state FROM files WHERE lpath = CAST('" + to + "' AS BLOB)"); state != "conflict" {
					t.Errorf("%s is %q: %s", to, state, b.filesLine())
				}
				if got1, got3 := b.readMedia("t1", to), b.readMedia("t3", to); got1 != "film A/g" || got3 != "film A/h" {
					t.Errorf("t1 holds %q and t3 %q at %s", got1, got3, to)
				}
			})
		}
	}
}

// So does the pass that leaves a file its look found in no row: two files' rows said they had gone to its name, and both
// were kept at their own, or a folder above it was renamed, and that pass alone decided the move. The next gives it a
// row and makes its replica (specs.md §15.12, The next pass, at once; conformance/models/README.md, observation 26, its
// fourth form). Before, it stayed in one copy, in no row of the catalog, until the next event there or the rescan.
func TestAFileFoundInNoRowIsTakenInAtOnce(t *testing.T) {
	const name, between, to = "A/g.mkv", "B/h.mkv", "C/h.mkv"
	for _, form := range []struct {
		name  string
		act   func(b *bench)
		found string // the file in no row
	}{
		{"two files' name", func(b *bench) {
			b.rename("t1", name, between)
			pastTick()
			if err := b.viewOf().Rename(b.t.Context(), between, to, false, viewer); err != nil {
				b.t.Fatal(err)
			}
		}, to},
		{"below a folder renamed", func(b *bench) {
			b.rename("t1", "A", "D")
			b.write("t1", "D/new.mkv", "a new film")
		}, "D/new.mkv"},
	} {
		t.Run(form.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				b.write(id, "rest.mkv", "the rest")
				b.write(id, between, "film B/h")
			}
			b.write("t1", name, "film A/g")
			b.write("t2", name, "film A/g")
			b.write("t1", to, "film C/h")
			b.write("t2", to, "film C/h")
			b.scan(true)
			settlesThroughView(t, b)
			pastTick()
			form.act(b)
			pastTick()
			restsAsTheDaemon(t, b)
			if n := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST('" + form.found + "' AS BLOB) AND c.state = 'ok'"); n != 2 {
				t.Errorf("%d copies at %s: %s", n, form.found, b.filesLine())
			}
		})
	}
}

// restsAsTheDaemon runs passes as the daemon does on a quiet pool, until none asks for another: a pass of every disk
// then has nothing left to do.
func restsAsTheDaemon(t *testing.T, b *bench, lost ...string) {
	t.Helper()
	b.realClock()
	b.now += settleNS + 60_000_000_000
	list := b.asTheDaemon(t)
	for i, out := range list {
		t.Logf("pass %d: %+v %+v, the next due %+v", i, out.Decisions, out.Operations, out.NextDue)
	}
	if last := list[len(list)-1]; last.NextDue.Valid {
		t.Error("the passes never end")
	}
	out := b.pass()
	// What is still to do on a disk lost for good answers at each pass, until that disk leaves the pool.
	out.Operations = slices.DeleteFunc(out.Operations, func(o Operation) bool {
		return slices.Contains(lost, o.Disk) && o.Outcome == trash.OutcomeDiskUnavailable
	})
	if len(out.Decisions)+len(out.Operations) > 0 {
		t.Errorf("a whole pass still decides %+v and does %+v", out.Decisions, out.Operations)
	}
}

// A file renamed through the view onto another, the disk that took the rename then taken out of the pool: the pass that
// follows the rename on the other disk, a pass limited to what may have changed, plans the file it renamed there, short
// of a copy since, and makes its replica (specs.md §15.13; conformance/models/README.md, observation
// 35, the maintainer's remedy of 2026-12-20, "plan at once"). Before, that pass planned no file at a name it had not
// read, and the replica waited for the next whole pass, the rescan.
func TestAPassPlansTheFileItRenamed(t *testing.T) {
	for _, how := range []string{"retired", "failed"} {
		t.Run(how, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
			}
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Films/g.mkv", "film g")
				b.write(id, "Films/h.mkv", "film h")
			}
			b.write("t3", "Films/g.mkv", "film g")
			b.scan(true)
			b.passesLater(2)
			b.remove("t3", "Films/g.mkv")
			pastTick()
			b.realClock()
			if err := b.gatedView().Rename(t.Context(), "Films/g.mkv", "Films/h.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			t.Logf("view ops %s", b.text("SELECT COALESCE(group_concat(kind || ' ' || disk_id || ' ' || CAST(lpath AS TEXT), ' | '), '') FROM view_ops"))
			b.neverReadAgain(how, "t1")
			restsAsTheDaemon(t, b, "t1")
			b.holdsEverywhere("Films/h.mkv", "film g", 2)
		})
	}
}

// An edit of a file the view replaced on a disk lost since waits for what becomes of the file the view put there: the
// pass that finds nothing left of that one, which takes the replacement with it, asks for the next at once, which decides
// the edit and makes its replica (specs.md §15.12, The next pass, at once; conformance/models/README.md, flaw
// 131; the random test of the passes, seed 209703). Before, the edit stayed in one copy until the next event there or
// the rescan, the other copy holding the version before.
func TestAnEditThatWaitedForWhatTheViewDidOnADiskLostIsDecidedAtOnce(t *testing.T) {
	const g, h = "Films/g.mkv", "Shows/h.mkv"
	const rules = "[defaults]\nsettle = \"0s\"\nreplicas = 1\n"
	for _, how := range []string{"failed", "retired"} {
		for _, form := range []string{"edited after a pass", "edited before any pass", "edited before the replacement"} {
			t.Run(how+", "+form, func(t *testing.T) {
				b := newBenchWith(t, rules, "t1", "t2", "t3")
				for _, id := range b.ids() {
					b.write(id, h, "film h")
				}
				b.write("t2", g, "film g")
				b.write("t3", g, "film g")
				b.scan(true)
				b.passesLater(2)
				if on := b.presented(g); on != "t2" {
					t.Fatalf("%s presented on %s", g, on)
				}
				pastTick()
				b.realClock()
				edit := func() {
					b.write("t1", h, "film h, edited")
					pastTick()
				}
				if form == "edited before the replacement" {
					edit()
				}
				if err := b.gatedView().Rename(t.Context(), g, h, false, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
				if form == "edited after a pass" {
					b.pass()
				}
				b.remove("t3", g)
				if form != "edited before the replacement" {
					edit()
				}
				b.base += rules
				b.neverReadAgain(how, "t2")
				restsAsTheDaemon(t, b, "t2")
				for _, id := range []string{"t1", "t3"} {
					if got := b.readMedia(id, h); got != "film h, edited" {
						t.Errorf("%s holds %q at %s: %s", id, got, h, b.filesLine())
					}
				}
			})
		}
	}
}

// An edit of a file one of whose copies just went from a disk still read waits for deletes.debounce, a time: the pass
// that takes something else further asks for no other at once for it (specs.md §15.12, The next pass, at once).
func TestAnEditThatWaitsForADelayAsksForNoPassAtOnce(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range b.ids() {
		b.write(id, "Films/h.mkv", "film h")
		b.write(id, "Films/k.mkv", "film k")
	}
	b.scan(true)
	b.write("t1", "Films/h.mkv", "film h, edited")
	b.write("t1", "Films/k.mkv", "film k, edited")
	b.remove("t2", "Films/h.mkv")
	b.now = b.ctimeOf("t1", "Films/k.mkv") + settleNS
	out := b.pass()
	if want := []Decision{{Path: "Films/k.mkv", Kind: "modified"}}; !slices.Equal(out.Decisions, want) {
		t.Fatalf("the pass decides %+v, want %+v", out.Decisions, want)
	}
	if !out.NextDue.Valid || out.NextDue.Int64 <= b.now {
		t.Errorf("the next pass is due at %+v, now %d", out.NextDue, b.now)
	}
}

func TestTheNextPassComesAtOnceWhenAPassTookTheViewsOperationsIn(t *testing.T) {
	const g, h = "Shows/B/g.mkv", "Shows/B/h.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, how := range []string{"failed", "retired"} {
			t.Run(direct+", "+how, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
				for _, id := range b.ids() {
					for i := range 8 {
						b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
					}
					b.write(id, g, "film g")
					b.write(id, h, "film h")
				}
				b.scan(true)
				b.passesLater(2)
				b.rename("t3", g, h)
				if err := b.gatedView().Rename(t.Context(), "Shows/B", "Shows/C", false, viewer); err != nil {
					t.Fatal(err)
				}
				b.passesLater(1)
				b.rename("t1", "Shows/C/g.mkv", h)
				b.passesLater(1)
				if len(b.openViewOps()) == 0 {
					t.Fatal("the view's rename is taken in already")
				}
				b.neverReadAgain(how, "t2")
				restsAsTheDaemon(t, b, "t2")
				if left := b.openViewOps(); len(left) > 0 {
					t.Errorf("operations of the view never taken in: %+v", left)
				}
				if got := b.text("SELECT state FROM files WHERE lpath = CAST('Shows/C/h.mkv' AS BLOB)"); got != "conflict" {
					t.Errorf("the file at the name both films hold is %s: %s", got, b.filesLine())
				}
				for id, want := range map[string]string{"t1": "film h", "t3": "film g"} {
					if got := b.readMedia(id, "Shows/C/h.mkv"); got != want {
						t.Errorf("%s holds %q at the name both films hold, want %q", id, got, want)
					}
				}
			})
		}
	}
}

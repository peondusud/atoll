package jobs

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/trash"
)

// A file the view replaced, whose replacement the view then renamed away, before a pass or while one runs, the disk of
// its trash lost meanwhile: the operation waits for what became of the file replaced, as the journal alone tells it was,
// and that file goes on every disk (specs.md §21.2; flaw 135 of conformance/models/README.md, the maintainer's remedy of
// 2026-12-20, "waits for its trash"). Before, the view and the catalog presenting the same at that name, nothing, the
// operation was taken in, and the file replaced came back: made again by deletes.direct = "restore", or from its other
// copies once that disk had failed or left the pool.
func TestAFileReplacedThroughTheViewStaysReplacedWhereItsReplacementLeaves(t *testing.T) {
	for _, c := range []struct {
		direct string
		others bool   // another disk holds both files
		second string // when the replacement is renamed back: before the pass, planned as it begins, while it runs, after it
		lost   string // when the disk of the trash goes
		how    string // what becomes of it: back, failed or retired
	}{
		{"propagate", true, "before", "before", "failed"},
		{"propagate", true, "during", "after", "retired"},
		{"propagate", false, "before", "during", "failed"},
		{"propagate", false, "planned", "after", "retired"},
		{"propagate", false, "during", "before", "failed"},
		{"propagate", false, "after", "before", "failed"},
		{"restore", true, "before", "before", ""},
		{"restore", true, "during", "never", ""},
		{"restore", true, "during", "during", "failed"},
		{"restore", false, "planned", "during", "failed"},
		{"restore", false, "after", "before", "retired"},
	} {
		t.Run(fmt.Sprintf("%s/others %v/second %s/lost %s/%s", c.direct, c.others, c.second, c.lost, c.how), func(t *testing.T) {
			b := replacedThenLeft(t, c.direct, c.others, c.second, c.lost)
			if c.how == "" {
				b.gone = map[string]bool{}
			} else {
				b.neverReadAgain(c.how, "t1")
			}
			settlesThroughView(t, b)
			for _, id := range []string{"t1", "t2", "t3"} {
				if got := b.readMedia(id, replacedName); got != "absent" && (id != "t1" || c.how == "") {
					t.Errorf("%s holds %q at the name of the file replaced", id, got)
				}
			}
			if got := b.presented(replacedName); got != "" {
				t.Errorf("the view presents the file replaced, from %q", got)
			}
			if got := b.presented(movedName); got != "t2" && got != "t3" {
				t.Errorf("the view presents the file that replaced it from %q", got)
			}
			if n := b.count("SELECT count(*) FROM files WHERE CAST(lpath AS TEXT) = ?", replacedName); n != 0 {
				t.Error("the catalog still holds the file replaced")
			}
		})
	}
}

const movedName, replacedName = "A/x.mkv", "A/y.mkv"

// replacedThenLeft gives a pool where the view renamed x, on t2, onto y, whose copy on t1 went to its trash, then y back
// to x, at the time second says, t1 lost at the time lost says, and where one pass ran.
func replacedThenLeft(t *testing.T, direct string, others bool, second, lost string) *bench {
	t.Helper()
	level := 0
	if others {
		level = 1
	}
	b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = %d\n[deletes]\ndirect = %q\n", level, direct), "t1", "t2", "t3")
	b.write("t2", movedName, "file x")
	b.write("t1", replacedName, "the file y")
	if others {
		b.write("t3", replacedName, "the file y")
		b.write("t3", movedName, "file x")
	}
	b.scan(true)
	pastTick()
	b.realClock()
	if err := b.viewWithout("t3").Rename(t.Context(), movedName, replacedName, false, viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
	lose := func(when string) {
		if lost == when {
			b.gone[b.dirs["t1"]] = true
		}
	}
	back := func() {
		w := b.gatedView()
		if b.gone[b.dirs["t1"]] {
			w = b.viewWithout("t1")
		}
		b.realClock()
		if err := w.Rename(t.Context(), replacedName, movedName, false, viewer); err != nil {
			t.Fatal(err)
		}
		pastTick()
	}
	// The same rename, journaled, made or not yet.
	made := func(from, to, state string) {
		at := func(name string) string { return filepath.Join(b.dirs["t2"], "media", filepath.FromSlash(name)) }
		if err := os.Rename(at(from), at(to)); err != nil {
			t.Fatal(err)
		}
		if _, err := b.db.ExecContext(t.Context(), "UPDATE view_ops SET state = ? WHERE kind = 'rename'", state); err != nil {
			t.Fatal(err)
		}
	}
	lose("before")
	switch second {
	case "before":
		back()
	case "planned":
		back()
		made(movedName, replacedName, "planned")
	}
	b.duringAPass("t2", func() {
		lose("during")
		switch second {
		case "during":
			back()
		case "planned":
			made(replacedName, movedName, "done")
		}
	})
	lose("after")
	if second == "after" {
		back()
	}
	return b
}

// duringAPass runs a pass, and act once while it does, at the first call it makes on a disk.
func (b *bench) duringAPass(disk string, act func()) {
	b.t.Helper()
	acted := false
	b.fail = map[string]func(call, name string) error{b.dirs[disk]: func(string, string) error {
		if !acted {
			acted = true
			fail := b.fail
			b.fail = nil
			act()
			b.fail = fail
		}
		return nil
	}}
	b.realClock()
	b.now += settleNS + 60_000_000_000
	b.pass()
	b.fail = nil
	if !acted {
		b.t.Fatalf("the pass made no call on %s", disk)
	}
}

// A file renamed twice through the view, the second time while a pass runs: the first rename is none a user undid
// (specs.md §21.2; flaw 135 of conformance/models/README.md). Before, that pass took it in, and the view presented the
// file at its first name, from a disk that had not followed, and at its last, until the next.
func TestAFileRenamedAgainThroughTheViewDuringAPassHasOneName(t *testing.T) {
	const a, between, last = "A/a.mkv", "A/b.mkv", "A/c.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
	b.write("t2", a, "file a")
	b.write("t3", a, "file a")
	b.scan(true)
	pastTick()
	b.realClock()
	if err := b.gatedView().Rename(t.Context(), a, between, false, viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
	b.duringAPass("t1", func() {
		b.realClock()
		if err := b.gatedView().Rename(t.Context(), between, last, false, viewer); err != nil {
			t.Fatal(err)
		}
	})
	if got := b.presented(a) + b.presented(between); got != "" || b.presented(last) == "" {
		t.Errorf("after the pass, the view presents %s from %q, %s from %q and %s from %q", a, b.presented(a), between, b.presented(between), last, b.presented(last))
	}
	settlesThroughView(t, b, a, between)
}

// The file that took the name stays, where its operation waited for the disk of its trash and the passes have taken it to
// that name on every disk meanwhile: a disk that fails then holds the file renamed, not the one replaced (specs.md §21.2).
// And while that disk is away, what another disk holds of the file replaced is no version of its own to keep beside it:
// the file renamed waits, its other copies where they are, and no conflict is found (specs.md §15.12, Rivals). Before,
// it joined the file it had replaced, in conflict, its other copies sent to the trash.
func TestAFileRenamedOntoAnotherThroughTheViewStaysWhereTheDiskOfTheTrashGoes(t *testing.T) {
	for _, c := range []struct {
		replaced, moved []string // the disks that hold each file
		at              string   // when t2, the disk of the trash, goes: at once, or as the pass that renames takes it in
		dies, how       string   // which disk is never read again in the end, t2 back otherwise
	}{
		{[]string{"t2", "t3"}, []string{"t1", "t3"}, "at once", "", ""},
		{[]string{"t2", "t3"}, []string{"t1", "t3"}, "at once", "t1", "failed"},
		{[]string{"t2", "t3"}, []string{"t1", "t3"}, "at once", "t2", "failed"},
		{[]string{"t2", "t3"}, []string{"t1", "t2"}, "at once", "t1", "retired"},
		{[]string{"t2", "t3"}, []string{"t1"}, "at once", "t2", "retired"},
		{[]string{"t2"}, []string{"t1", "t2"}, "at the take-in", "t1", "failed"},
		{[]string{"t2"}, []string{"t1", "t2"}, "at the take-in", "t2", "retired"},
		{[]string{"t1", "t2"}, []string{"t1", "t2"}, "at the take-in", "t1", "retired"},
		{[]string{"t1", "t2"}, []string{"t1", "t3"}, "at once", "t1", "failed"},
		{[]string{"t1", "t2"}, []string{"t1", "t2"}, "at once", "t1", "retired"},
	} {
		for _, direct := range []string{"propagate", "restore"} {
			t.Run(fmt.Sprintf("%s/replaced %v/moved %v/%s/%s %s", direct, c.replaced, c.moved, c.at, c.dies, c.how), func(t *testing.T) {
				b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = %q\n", direct), "t1", "t2", "t3")
				for _, id := range c.replaced {
					b.write(id, replacedName, "the file y")
				}
				for _, id := range c.moved {
					b.write(id, movedName, "file x")
				}
				b.scan(true)
				pastTick()
				b.realClock()
				if err := b.gatedView().Rename(t.Context(), movedName, replacedName, false, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
				if c.at == "at once" {
					b.gone[b.dirs["t2"]] = true
				} else {
					b.at["taking-in"] = func() {
						b.at["taking-in"] = func() { b.gone[b.dirs["t2"]] = true }
					}
				}
				b.passes(4)
				if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
					t.Error("a conflict, where the view's journal says which file replaced the other")
				}
				if c.dies != "t2" {
					b.gone = map[string]bool{}
				}
				if c.dies != "" {
					b.neverReadAgain(c.how, c.dies)
				}
				settlesThroughView(t, b)
				holds := 0
				for _, id := range []string{"t1", "t2", "t3"} {
					if id == c.dies {
						continue
					}
					switch got := b.readMedia(id, replacedName); got {
					case "absent":
					case "file x":
						holds++
					default:
						t.Errorf("%s holds %q at the name the file took", id, got)
					}
				}
				if holds < 2 {
					t.Errorf("%d disks hold the file renamed, want 2", holds)
				}
			})
		}
	}
}

// A file the view deleted or replaced, put back in its place by atoll trash restore before any pass: it stays, the view
// presents it, and the operation that sent it to the trash waits for nothing.
func TestAFileTheViewSentToTheTrashThenRestoredStays(t *testing.T) {
	for _, c := range []struct {
		name, direct string
		others       bool // t3 holds the files too
		act          func(t *testing.T, b *bench)
	}{
		{"deleted", "propagate", false, unlinkThroughView},
		{"deleted", "restore", true, unlinkThroughView},
		{"replaced, its replacement renamed away", "propagate", false, replaceThroughViewAndBack},
		{"replaced, its replacement renamed away", "restore", true, replaceThroughViewAndBack},
	} {
		t.Run(fmt.Sprintf("%s/%s/others %v", c.name, c.direct, c.others), func(t *testing.T) {
			b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = %q\n", c.direct), "t1", "t2", "t3")
			b.write("t2", movedName, "file x")
			b.write("t1", replacedName, "the file y")
			if c.others {
				b.write("t3", replacedName, "the file y")
			}
			b.scan(true)
			pastTick()
			b.realClock()
			c.act(t, b)
			b.putBack(replacedName)
			pastTick()
			settlesThroughView(t, b)
			if got := b.readMedia("t1", replacedName); got != "the file y" {
				t.Errorf("t1 holds %q at the name put back", got)
			}
			if b.presented(replacedName) == "" || b.presented(movedName) == "" {
				t.Errorf("the view presents %q from %q and %q from %q", replacedName, b.presented(replacedName), movedName, b.presented(movedName))
			}
		})
	}
}

func unlinkThroughView(t *testing.T, b *bench) {
	t.Helper()
	if err := b.gatedView().Unlink(t.Context(), replacedName, viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
}

func replaceThroughViewAndBack(t *testing.T, b *bench) {
	t.Helper()
	for _, r := range [][2]string{{movedName, replacedName}, {replacedName, movedName}} {
		if err := b.gatedView().Rename(t.Context(), r[0], r[1], false, viewer); err != nil {
			t.Fatal(err)
		}
		pastTick()
	}
}

// putBack puts a file back in its place by atoll trash restore.
func (b *bench) putBack(name string) {
	b.t.Helper()
	s, err := trash.Open(b.t.Context(), b.db, b.config, b, true)
	if err != nil {
		b.t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Restore(b.t.Context(), name, func(i *trash.EntryItem) error {
		if i.Outcome != trash.OutcomeRestored {
			b.t.Errorf("the restore on %s: %s", i.Disk, i.Outcome)
		}
		return nil
	}); err != nil {
		b.t.Fatal(err)
	}
	if err := s.Finish(b.t.Context()); err != nil {
		b.t.Fatal(err)
	}
}

// A file renamed through the view, then deleted through it while the pass after runs, at each of that pass's calls on the
// disk of its copy: a deletion made during the pass undoes nothing, and the file stays deleted on every disk (specs.md
// §21.2; flaw 135 of conformance/models/README.md, the maintainer's remedy of 2026-12-20, "waits for its trash": one
// made during the pass undoes nothing). Before, one made between the pass's read of the journal and its look at the new
// name read as a user's undoing of the rename, which was taken in: the file came back at its first name on every disk.
func TestAFileRenamedThroughTheViewThenDeletedDuringAPassStaysDeleted(t *testing.T) {
	const from, to = "Shows/B/g.mkv", "Films/g.mkv"
	for calls := range 14 {
		t.Run(fmt.Sprint(calls), func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, from, "film g")
				b.write(id, "Films/h.mkv", "film h")
			}
			b.scan(true)
			b.passesLater(2)
			pastTick()
			b.realClock()
			if err := b.gatedView().Rename(t.Context(), from, to, false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			n := calls
			b.fail = map[string]func(call, name string) error{b.dirs["t1"]: func(string, string) error {
				if n--; n == -1 {
					b.fail = map[string]func(call, name string) error{}
					b.realClock()
					if err := b.gatedView().Unlink(t.Context(), to, viewer); err != nil {
						t.Errorf("the deletion through the view: %v", err)
					}
				}
				return nil
			}}
			b.passesLater(1)
			b.fail = map[string]func(call, name string) error{}
			if n >= 0 {
				t.Skip("the pass made fewer calls on t1")
			}
			restsAsTheDaemon(t, b)
			for _, id := range b.ids() {
				for _, name := range []string{from, to} {
					if got := b.readMedia(id, name); got != "absent" {
						t.Errorf("%s holds %q at %s, which the user deleted through the view; files %s", id, got, name, b.filesLine())
					}
				}
			}
		})
	}
}

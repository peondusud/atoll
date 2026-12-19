package jobs

import (
	"database/sql"
	"fmt"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/watch"
)

// asTheDaemon runs a pass of a scope, then, as the daemon does while nothing else happens, the next for as long as one
// asks for it, each looking at what the one before left (specs.md §15.13). It gives their outcomes.
func (b *bench) asTheDaemon(scope Scope) []*Outcome {
	b.t.Helper()
	var outs []*Outcome
	for range 12 {
		p := newPass(b.db, b.config, b, true, nil, nil)
		p.scope = scope
		out, err := p.run(b.t.Context())
		if err != nil {
			b.t.Fatal(err)
		}
		if outs = append(outs, out); !out.NextDue.Valid {
			return outs
		}
		b.now = max(b.now, out.NextDue.Int64)
		scope = Scope{}
		for id, names := range out.Again {
			scope.Add(id, names)
		}
		for _, id := range slices.Concat(out.WaitDisks, out.Whole) {
			scope[id] = Whole
		}
	}
	b.t.Fatalf("the passes do not end: the last decides %+v", outs[len(outs)-1].Decisions)
	return nil
}

// A file edited and renamed on one disk before a pass, in either order: its rename goes first, and its edit reaches the
// other copy right after, with no event nor rescan to bring a pass (specs.md §15.13; conformance/models/README.md, flaw
// 120, the maintainer's remedy of 2026-12-19, "next pass at once"). Before, the other copy kept the version before the
// edit, said ok, until the next event there or the weekly rescan: the disk of the edit lost meanwhile, the edit was too.
func TestAnEditWithARenameReachesTheOtherCopyWithoutAnEvent(t *testing.T) {
	for _, edit := range []string{"before", "after", "on the other disk"} {
		for _, whole := range []bool{false, true} {
			t.Run(fmt.Sprintf("edited %s, the disk walked whole %v", edit, whole), func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2")
				b.write("t1", "a", "film")
				b.write("t2", "a", "film")
				b.scan(true)
				b.settle()
				b.realClock()
				pastTick()
				names := []watch.Named{{Path: "a"}, {Path: "b"}}
				scope := Scope{"t1": {Names: names}}
				switch edit {
				case "before":
					b.write("t1", "a", "edited film")
					b.rename("t1", "a", "b")
				case "after":
					b.rename("t1", "a", "b")
					b.write("t1", "b", "edited film")
				default:
					b.rename("t1", "a", "b")
					b.write("t2", "a", "edited film")
					scope.Add("t2", names)
				}
				if whole {
					scope = Scope{"t1": Whole, "t2": Whole}
				}
				b.realClock()
				b.now += settleNS + 60_000_000_000
				outs := b.asTheDaemon(scope)
				for _, disk := range []string{"t1", "t2"} {
					if b.exists(disk, "media/a") || !b.exists(disk, "media/b") || b.readMedia(disk, "b") != "edited film" {
						t.Errorf("%s does not hold the edit at its new name alone, after %d passes", disk, len(outs))
					}
				}
				// Nothing is left for a pass that walks every disk.
				if out := b.pass(); len(out.Decisions)+len(out.Operations) != 0 {
					t.Errorf("the rescan still decides %+v and runs %+v", out.Decisions, out.Operations)
				}
			})
		}
	}
}

// seenOn gives a pass that walked t1 and found there, of file 1, whose copy sits there, what is said.
func seenOn(seen watch.CopySeen) (*pass, *catalog.FileRow) {
	seen.FileID = 1
	p := &pass{walked: map[string]bool{"t1": true}, seen: map[string][]watch.CopySeen{"t1": {seen}}, decidedNow: map[int64]bool{}, decidedFiles: map[int64]bool{}}
	return p, &catalog.FileRow{ID: 1, Path: "a", Copies: []catalog.CopyRow{{Disk: "t1"}}}
}

// What takes a file further, and asks for the next pass while something waits: a decision that renames it, deletes it or
// lets its copies go, never one that only waits, nor a deletion that leaves a copy moved to another file's name, which
// each pass decides again until that name is free (specs.md §15.13).
func TestWhatTakesAFileFurther(t *testing.T) {
	stay := []solver.PropCopyAction{{Disk: "t1", Action: solver.ActStay}}
	for _, tc := range []struct {
		name    string
		kind    solver.PropKind
		copies  []solver.PropCopyAction
		verdict solver.CopyVerdict
		want    bool
	}{
		{"renamed", solver.PropRename, nil, solver.VerdictMoved, true},
		{"kept", solver.PropKept, nil, solver.VerdictGone, true},
		{"gone", solver.PropGone, nil, solver.VerdictGone, true},
		{"rival", solver.PropRival, nil, solver.VerdictMoved, true},
		{"deleted", solver.PropDeletion, []solver.PropCopyAction{{Disk: "t1", Action: solver.ActTrash}}, solver.VerdictThere, true},
		{"deleted, its copy moved and sent to the trash", solver.PropDeletion, []solver.PropCopyAction{{Disk: "t1", Action: solver.ActTrash}}, solver.VerdictMoved, true},
		{"deleted, a copy that did not move stays", solver.PropDeletion, stay, solver.VerdictThere, true},
		{"deleted, a copy that moved stays", solver.PropDeletion, stay, solver.VerdictMoved, false},
		{"gives way", solver.PropGiveWay, nil, solver.VerdictThere, false},
		{"held", solver.PropHeld, nil, solver.VerdictGone, false},
		{"path taken", solver.PropPathTaken, nil, solver.VerdictMoved, false},
		{"waits", solver.PropWait, nil, solver.VerdictGone, false},
		{"nothing", solver.PropNone, nil, solver.VerdictThere, false},
	} {
		p, f := seenOn(watch.CopySeen{Verdict: tc.verdict})
		p.noteMoved(&solver.PropDecision{Kind: tc.kind, Copies: tc.copies}, f)
		if p.moved != tc.want || p.decidedNow[1] != tc.want {
			t.Errorf("%s: further %v, decided now %v, want %v", tc.name, p.moved, p.decidedNow[1], tc.want)
		}
	}
}

// What a look found changed of a file waits for the next pass when this one decided its rename or its deletion, and not
// the change itself.
func TestAChangeARenameWentBeforeWaits(t *testing.T) {
	for _, tc := range []struct {
		verdict          solver.CopyVerdict
		decided, changed bool
		want             bool
	}{
		{solver.VerdictEdited, true, false, true},
		{solver.VerdictReplaced, true, false, true},
		{solver.VerdictThere, true, false, false},
		{solver.VerdictMoved, true, false, false},
		{solver.VerdictEdited, false, false, false},
		{solver.VerdictReplaced, false, false, false},
		{solver.VerdictEdited, true, true, false},
	} {
		p, _ := seenOn(watch.CopySeen{Verdict: tc.verdict})
		p.decidedNow[1], p.decidedFiles[1] = tc.decided, tc.changed
		if got := p.leftChanged("t1"); got != tc.want {
			t.Errorf("%s, renamed %v, its change decided %v: waits %v, want %v", tc.verdict, tc.decided, tc.changed, got, tc.want)
		}
		if p.leftChanged("t2") {
			t.Errorf("%s: waits for a disk nothing was found on", tc.verdict)
		}
	}
}

// A clock that has run out, to the nanosecond, is no time a file waits for.
func TestAClockThatHasRunOut(t *testing.T) {
	for _, tc := range []struct {
		gone sql.NullInt64
		want bool
	}{
		{sql.NullInt64{}, false},
		{sql.NullInt64{Int64: 69, Valid: true}, true},
		{sql.NullInt64{Int64: 70, Valid: true}, true},
		{sql.NullInt64{Int64: 71, Valid: true}, false},
	} {
		p := &pass{now: 100, debounce: 30}
		if got := p.hasDueClock(&catalog.FileRow{Copies: []catalog.CopyRow{{Disk: "t1"}, {Disk: "t2", GoneNS: tc.gone}}}); got != tc.want {
			t.Errorf("gone %+v: run out %v, want %v", tc.gone, got, tc.want)
		}
	}
}

// A trash job says the view deleted its file only of a deletion, and only for a copy that is gone: one the view deleted
// before at a name a file took since says nothing of that file (specs.md §15.5; flaw 115).
func TestWhatSaysTheViewDeletedAFile(t *testing.T) {
	for _, tc := range []struct {
		name    string
		kind    solver.PropKind
		verdict solver.CopyVerdict
		through bool
		want    bool
	}{
		{"deleted through the view", solver.PropDeletion, solver.VerdictGone, true, true},
		{"deleted directly", solver.PropDeletion, solver.VerdictGone, false, false},
		{"a copy at a name the view deleted before", solver.PropDeletion, solver.VerdictThere, true, false},
		{"a copy that makes way", solver.PropGiveWay, solver.VerdictGone, true, false},
	} {
		p, f := seenOn(watch.CopySeen{Verdict: tc.verdict})
		if tc.through {
			p.trashedAt = map[string]int64{"t1\x00a": 1}
		}
		if got := p.changeOf(&solver.PropDecision{Path: "a", Kind: tc.kind}, f).ThroughView; got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// The copies edited as they moved, once the pass took them at their new name: not one found at the date its row says,
// nor one whose file no row holds any more, whose copy there is gone, or whose row holds what the look found.
func TestTheCopiesEditedAsTheyMoved(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2")
	b.write("t1", "a", "film")
	b.write("t2", "a", "film")
	b.scan(true)
	b.settle()
	id := b.count("SELECT id FROM files WHERE lpath = CAST('a' AS BLOB)")
	ctime := int64(b.count("SELECT ctime_ns FROM copies WHERE disk_id = 't1'"))
	names := func(s watch.CopySeen) []watch.Named {
		t.Helper()
		p := newPass(b.db, b.config, b, true, nil, nil)
		p.seen = map[string][]watch.CopySeen{"t1": {s}}
		out, err := p.editedAsMoved(t.Context(), "t1")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	moved := watch.CopySeen{FileID: int64(id), Verdict: solver.VerdictMoved, Target: "a", CtimeNS: ctime + 1}
	here := []watch.Named{{Path: "a"}}
	if got := names(moved); !slices.Equal(got, here) {
		t.Errorf("edited as it moved: %+v, want %+v", got, here)
	}
	joined := moved
	joined.FileID = int64(id) + 1000
	if got := names(joined); !slices.Equal(got, here) {
		t.Errorf("joined the file at its new name: %+v, want %+v", got, here)
	}
	for name, change := range map[string]func(*watch.CopySeen){
		"the same date":           func(s *watch.CopySeen) { s.SameDate = true },
		"its row holds it":        func(s *watch.CopySeen) { s.CtimeNS = ctime },
		"it did not move":         func(s *watch.CopySeen) { s.Verdict = solver.VerdictEdited },
		"no file at its new name": func(s *watch.CopySeen) { s.FileID, s.Target = int64(id)+1000, "b" },
	} {
		s := moved
		change(&s)
		if got := names(s); len(got) != 0 {
			t.Errorf("%s: %+v, want none", name, got)
		}
	}
	if _, err := b.db.ExecContext(t.Context(), "UPDATE copies SET gone_ns = 1 WHERE disk_id = 't1'"); err != nil {
		t.Fatal(err)
	}
	if got := names(moved); len(got) != 0 {
		t.Errorf("its copy gone since: %+v, want none", got)
	}
}

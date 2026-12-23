package jobs

import (
	"fmt"
	"slices"
	"testing"
)

// Two files renamed to one name that no file holds, each on its own disk, g.mkv to h.mkv on t1 and zz.mkv to h.mkv on
// t2, as renames directly on each disk, or through mergerfs with the other disk away, leave them, are rivals: h.mkv
// becomes one file that holds both versions, in conflict, g.mkv's on t1 and zz.mkv's on t2, and what is left of each at
// its own path, the version that moved, goes to the trash, under either deletes.direct; the pool settles (specs.md
// §15.12, Rivals; flaw 98 of conformance/models/README.md, the maintainer's remedy of 2026-12-16, "conflict at the
// name"). Before, the pass renamed g.mkv to h.mkv, zz.mkv waited for that name, path-taken, and t2's job of g.mkv's
// rename found zz.mkv's copy at h.mkv: every pass decided both again, for good. What is left goes first, as a
// handover's: each rival is deleted, its copy that moved staying, so that a job that waits a pass still stands then
// under restore; the copies that moved join once nothing is left to go. A copy left at a rival's own path that changed
// holds a version that did not move: it stays, its file a file of its own there. Renamed seconds apart, the first due
// waits for the other, as alone it would take the name and the loop come back.
func TestTwoFilesRenamedToOneNameOnTwoDisksMakeAConflictThere(t *testing.T) {
	for _, tc := range []struct {
		name, direct               string
		edited, apart, late, paged bool
	}{
		{"propagate", "propagate", false, false, false, false},
		{"restore", "restore", false, false, false, false},
		{"edited", "propagate", true, false, false, false},
		{"apart", "propagate", false, true, false, false},
		// t1 cannot be written in the pass that decides: zz.mkv's copy left there goes a pass later, under restore too.
		{"late", "restore", false, false, true, false},
		// A thousand files between the two, g.mkv on the pass's first page and zz.mkv on the next: zz.mkv comes along to
		// g.mkv's, as rivals are decided together.
		{"paged", "propagate", false, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			// An edit's change time is the real clock's. Without one, the bench's clock, before any change time, gives each
			// move the time of the pass that finds it.
			if tc.edited {
				b.realClock()
			}
			b.reconfigure("[deletes]\ndirect = \"" + tc.direct + "\"\n")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Films/g.mkv", "film g")
				b.write(id, "Films/zz.mkv", "film zz")
				for i := range 1000 {
					if tc.paged {
						b.write(id, fmt.Sprintf("Films/ha/%04d.mkv", i), "f")
					}
				}
			}
			b.scan(true)
			if tc.edited {
				pastTick()
				b.write("t1", "Films/zz.mkv", "film ZZ")
			}
			b.rename("t1", "Films/g.mkv", "Films/h.mkv")
			var decided []Decision
			if tc.apart {
				// g.mkv's clock starts twenty seconds before zz.mkv's, deletes.debounce being thirty: g.mkv is due first,
				// and waits.
				decided = append(decided, b.pass().Decisions...)
				b.now += 20_000_000_000
				b.rename("t2", "Films/zz.mkv", "Films/h.mkv")
				decided = append(decided, b.pass().Decisions...)
				b.now += 15_000_000_000
				if out := b.pass(); len(out.Decisions) != 0 || len(out.Operations) != 0 || b.holding("Films/g.mkv") != "t2 " {
					t.Fatalf("g.mkv due alone: decided %+v, ran %+v, g.mkv on %q, want it waiting for zz.mkv", out.Decisions, out.Operations, b.holding("Films/g.mkv"))
				}
			} else {
				b.rename("t2", "Films/zz.mkv", "Films/h.mkv")
			}
			// A first pass starts the clocks of the copies moved; then a dry run says what a pass decides and sends to the
			// trash, as a pass does.
			decided = append(decided, b.pass().Decisions...)
			b.now += settleNS + 60_000_000_000
			dry := b.dryPass()
			wantTrash := []Operation{
				{Disk: "t1", Kind: KindTrash, Path: "Films/zz.mkv", Reason: reasonDeleted, Outcome: OutcomeToTrash},
				{Disk: "t2", Kind: KindTrash, Path: "Films/g.mkv", Reason: reasonDeleted, Outcome: OutcomeToTrash},
			}
			wantDry := []Decision{{Path: "Films/g.mkv", Kind: "deleted"}, {Path: "Films/zz.mkv", Kind: "deleted"}}
			if tc.edited {
				wantTrash, wantDry = wantTrash[1:], wantDry[:1]
			}
			if got := trashesOf(dry); !slices.Equal(got, wantTrash) {
				t.Errorf("the dry run sends %+v to the trash, want %+v", got, wantTrash)
			}
			if !slices.Equal(dry.Decisions, wantDry) {
				t.Errorf("the dry run decides %+v, want %+v", dry.Decisions, wantDry)
			}
			if tc.late {
				b.ro[b.dirs["t1"]] = true
				decided = append(decided, b.pass().Decisions...)
				delete(b.ro, b.dirs["t1"])
			}
			var out *Outcome
			for range 6 {
				out = b.pass()
				decided = append(decided, out.Decisions...)
				b.now += settleNS + 60_000_000_000
			}
			for _, want := range append(wantDry, []Decision{
				{Path: "Films/g.mkv", Kind: "renamed", To: "Films/h.mkv"},
				{Path: "Films/zz.mkv", Kind: "renamed", To: "Films/h.mkv"},
				{Path: "Films/h.mkv", Kind: "conflict"},
			}...) {
				if !slices.Contains(decided, want) {
					t.Errorf("decided %+v, want %+v among them", decided, want)
				}
			}
			if len(out.Decisions) != 0 || len(out.Operations) != 0 {
				t.Errorf("the sixth pass decides %+v and runs %+v, want a pool settled", out.Decisions, out.Operations)
			}
			if got := b.text("SELECT group_concat(CAST(lpath AS TEXT) || ' ' || state, ', ') FROM (SELECT lpath, state FROM files WHERE CAST(lpath AS TEXT) NOT LIKE 'Films/ha/%' ORDER BY lpath)"); got != map[bool]string{false: "Films/h.mkv conflict", true: "Films/h.mkv conflict, Films/zz.mkv ok"}[tc.edited] {
				t.Errorf("files %q", got)
			}
			if g, zz := b.readMedia("t1", "Films/h.mkv"), b.readMedia("t2", "Films/h.mkv"); g != "film g" || zz != "film zz" {
				t.Errorf("h.mkv holds %q on t1 and %q on t2, want each rival's version", g, zz)
			}
			if got := b.holding("Films/g.mkv"); got != "" {
				t.Errorf("g.mkv is on %q, want it gone", got)
			}
			if got, want := b.holding("Films/zz.mkv"), map[bool]string{false: "", true: "t1 t2 "}[tc.edited]; got != want {
				t.Errorf("zz.mkv is on %q, want %q", got, want)
			}
			if tc.edited {
				for _, id := range []string{"t1", "t2"} {
					if got := b.readMedia(id, "Films/zz.mkv"); got != "film ZZ" {
						t.Errorf("zz.mkv holds %q on %s, want the edit", got, id)
					}
				}
			}
			b.keptAll("film g", "film zz")
		})
	}
}

// Two files of one content renamed to one name, each on its own disk, are rivals that hold one version: h.mkv becomes
// one file whose two copies agree, told of as no conflict, the copies left at their own paths gone as rivals' are
// (specs.md §15.12, Rivals; flaw 98).
func TestTwoFilesOfOneContentRenamedToOneNameOnTwoDisksMakeNoConflict(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Films/g.mkv", "film")
		b.write(id, "Films/zz.mkv", "film")
	}
	b.scan(true)
	b.rename("t1", "Films/g.mkv", "Films/h.mkv")
	b.rename("t2", "Films/zz.mkv", "Films/h.mkv")
	var decided []Decision
	for range 6 {
		decided = append(decided, b.pass().Decisions...)
		b.now += settleNS + 60_000_000_000
	}
	want := []Decision{
		{Path: "Films/g.mkv", Kind: "deleted"}, {Path: "Films/zz.mkv", Kind: "deleted"},
		{Path: "Films/g.mkv", Kind: "renamed", To: "Films/h.mkv"}, {Path: "Films/zz.mkv", Kind: "renamed", To: "Films/h.mkv"},
	}
	if !slices.Equal(decided, want) {
		t.Errorf("decided %+v, want %+v", decided, want)
	}
	if got := b.filesLine(); got != "Films/h.mkv:t1/ok/user Films/h.mkv:t2/ok/user" {
		t.Errorf("files %q", got)
	}
}

// Three files renamed to one name, each on its own disk, g.mkv and h2.mkv on the pass's first page and zz.mkv on the
// next: a dry run decides the three together, as on one page, each deleted first, its copy that moved staying, zz.mkv
// pulled along though h2.mkv, which also wants the name, is in the page already (solver.Decide's rivals; flaw 98).
func TestThreeFilesRenamedToOneNameAreDecidedTogetherAcrossPages(t *testing.T) {
	names := []string{"Films/g.mkv", "Films/h2.mkv", "Films/zz.mkv"}
	run := func(apart bool) (string, string) {
		b := newBench(t, "t1", "t2", "t3")
		for _, id := range []string{"t1", "t2", "t3"} {
			for _, n := range names {
				b.write(id, n, "film "+n)
			}
			if apart {
				// g.mkv and h2.mkv close the first page, zz.mkv opens the next.
				for i := range 998 {
					b.write(id, fmt.Sprintf("Films/aa/%04d.mkv", i), "f")
				}
			}
		}
		b.scan(true)
		for i, n := range names {
			b.rename(fmt.Sprintf("t%d", i+1), n, "Films/t.mkv")
		}
		b.pass()
		b.now += settleNS + 60_000_000_000
		dry := b.dryPass()
		return fmt.Sprintf("%+v", dry.Decisions), fmt.Sprintf("%+v", dry.Operations)
	}
	decided, ops := run(false)
	if want := fmt.Sprintf("%+v", []Decision{{Path: "Films/g.mkv", Kind: "deleted"}, {Path: "Films/h2.mkv", Kind: "deleted"}, {Path: "Films/zz.mkv", Kind: "deleted"}}); decided != want {
		t.Errorf("on one page, the dry run decides %s, want %s", decided, want)
	}
	if d, o := run(true); d != decided || o != ops {
		t.Errorf("pages apart, the dry run decides %s and lists %s;\non one page %s and %s", d, o, decided, ops)
	}
}

// A file moved onto a name whose holder's copy on that disk is still to make, the passes on battery so that it stays
// so: the holder gives way to it there, as to a disk with no copy of it (givesWayTo; flaw 99). The two are decided
// together, the mover's copy left at its own path going to the trash, then the copy that moved joining the holder, in
// conflict, as the two versions differ. Before, the name was taken, and the move waited, path-taken, pass after pass.
func TestAFileMovedOntoANameWhoseCopyThereIsStillToMakeJoinsIt(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n", "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Films/g.mkv", "film g")
	}
	b.scan(true)
	b.write("t1", "Films/h.mkv", "film h")
	b.passScoped(nil, true)
	if got := b.holders("Films/h.mkv"); got != "t1:user:ok t2:atoll:pending" {
		t.Fatalf("copies of h.mkv: %q", got)
	}
	b.rename("t2", "Films/g.mkv", "Films/h.mkv")
	var decided []Decision
	for range 4 {
		decided = append(decided, b.passScoped(nil, true).Decisions...)
		b.now += settleNS + 60_000_000_000
	}
	want := []Decision{{Path: "Films/g.mkv", Kind: "deleted"}, {Path: "Films/g.mkv", Kind: "renamed", To: "Films/h.mkv"}, {Path: "Films/h.mkv", Kind: "conflict"}}
	if !slices.Equal(decided, want) {
		t.Errorf("decided %+v, want %+v", decided, want)
	}
	if got := b.filesLine(); got != "Films/h.mkv:t1/ok/user Films/h.mkv:t2/ok/user" {
		t.Errorf("files %q", got)
	}
	if h, g := b.readMedia("t1", "Films/h.mkv"), b.readMedia("t2", "Films/h.mkv"); h != "film h" || g != "film g" {
		t.Errorf("h.mkv holds %q on t1 and %q on t2", h, g)
	}
}

// A file overwritten directly on one disk, and its folder then renamed through the view before a pass: g.mkv renamed onto
// B/g.mkv on t1 alone, then B to C through the view on every disk, C/g.mkv holds g.mkv's version on t1 and B/g.mkv's on
// the others. The file whose copies the view moved there, where it presents it, is a rival as one moved directly: the
// passes make C/g.mkv a conflict that holds both versions, the view's rename is taken in, and the pool settles, as after
// the same renames made directly on each disk (specs.md §15.12, Rivals; flaw 110 of conformance/models/README.md, the
// maintainer's remedy of 2026-12-18, "rivals through the view too"). Before, the first by path took the name, its renames
// on the other disks found it taken, and the other waited for it, path-taken, pass after pass, the view's rename never
// taken in.
func TestAFolderRenamedThroughTheViewAboveAnOverwriteMakesAConflict(t *testing.T) {
	for _, way := range []string{"directly", "through the view"} {
		t.Run(way, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
			for _, id := range []string{"t1", "t2", "t3"} {
				b.write(id, "Films/g.mkv", "film g")
				b.write(id, "Shows/B/g.mkv", "film b")
			}
			b.scan(true)
			b.realClock()
			pastTick()
			b.rename("t1", "Films/g.mkv", "Shows/B/g.mkv")
			if way == "directly" {
				for _, id := range []string{"t1", "t2", "t3"} {
					b.rename(id, "Shows/B", "Shows/C")
				}
			} else if err := b.viewOf().Rename(t.Context(), "Shows/B", "Shows/C", false, viewer); err != nil {
				t.Fatal(err)
			}
			var last *Outcome
			for i := range 8 {
				// Every copy read whole, as what moved there waits for the copy at that name to be verified.
				if i == 4 {
					b.scan(true)
				}
				b.realClock()
				b.now += settleNS + 60_000_000_000
				last = b.pass()
			}
			if len(last.Decisions) != 0 || len(last.Operations) != 0 || b.stateOf("Shows/C/g.mkv") != "conflict" {
				t.Errorf("the eighth pass decides %+v and runs %+v, C/g.mkv %s; want nothing left to do, C/g.mkv in conflict", last.Decisions, last.Operations, b.stateOf("Shows/C/g.mkv"))
			}
			for id, want := range map[string]string{"t1": "film g", "t2": "film b", "t3": "film b"} {
				if got := b.readMedia(id, "Shows/C/g.mkv"); got != want {
					t.Errorf("C/g.mkv on %s holds %q, want %q", id, got, want)
				}
			}
			if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL"); n != 0 {
				t.Errorf("%d operations of the view never taken in", n)
			}
		})
	}
}

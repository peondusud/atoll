package jobs

import (
	"slices"
	"testing"
)

// A file renamed onto a name that another file holds, on a disk where that file has no copy, or one behind, its rename
// to that name not made, joins it there: the name holds both versions, in conflict, and what each leaves elsewhere goes
// to the trash, the copy behind as renamed, its bytes at the name on the other disk; the pool settles (specs.md §15.12,
// Rivals; flaw 99 of conformance/models/README.md, the maintainer's remedy of 2026-12-16, "conflict at the name, too").
// Before, zz.mkv waited for h.mkv, path-taken, and t2's rename of g.mkv's copy found zz.mkv's copy there, for good.
func TestAFileRenamedOntoANameHeldWithNoCopyThereJoinsIt(t *testing.T) {
	for _, tc := range []struct {
		name, direct string
		behind       bool
	}{
		{"behind", "propagate", true},
		{"behind, restore", "restore", true},
		{"no copy", "propagate", false},
		{"no copy, restore", "restore", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			b.reconfigure("[deletes]\ndirect = \"" + tc.direct + "\"\n")
			holder := "film h"
			if tc.behind {
				// g.mkv on both disks, renamed to h.mkv on t1, which the pass decides; t2 cannot be written then, and g.mkv's
				// copy stays there, behind.
				holder = "film g"
				for _, id := range []string{"t1", "t2"} {
					b.write(id, "Films/g.mkv", holder)
					b.write(id, "Films/zz.mkv", "film zz")
				}
				b.scan(true)
				b.rename("t1", "Films/g.mkv", "Films/h.mkv")
				b.pass()
				b.now += settleNS + 60_000_000_000
				b.ro[b.dirs["t2"]] = true
				b.pass()
				b.rename("t2", "Films/zz.mkv", "Films/h.mkv")
				delete(b.ro, b.dirs["t2"])
				// g.mkv's copy behind goes to the trash once a read verified the one at h.mkv on t1, which the user's move
				// left unverified: a full scan reads it.
				b.scan(true)
			} else {
				// h.mkv on t1 alone, its copy to t2 not made yet.
				b.write("t1", "Films/h.mkv", holder)
				for _, id := range []string{"t1", "t2"} {
					b.write(id, "Films/zz.mkv", "film zz")
				}
				b.scan(true)
				b.rename("t2", "Films/zz.mkv", "Films/h.mkv")
			}
			var decided []Decision
			var ran []Operation
			var out *Outcome
			for range 8 {
				out = b.pass()
				decided = append(decided, out.Decisions...)
				ran = append(ran, out.Operations...)
				b.now += settleNS + 60_000_000_000
			}
			for _, want := range []Decision{
				{Path: "Films/zz.mkv", Kind: "deleted"},
				{Path: "Films/zz.mkv", Kind: "renamed", To: "Films/h.mkv"},
				{Path: "Films/h.mkv", Kind: "conflict"},
			} {
				if !slices.Contains(decided, want) {
					t.Errorf("decided %+v, want %+v among them", decided, want)
				}
			}
			wantTrash := []Operation{{Disk: "t1", Kind: KindTrash, Path: "Films/zz.mkv", Reason: reasonDeleted, Outcome: "trashed"}}
			if tc.behind {
				wantTrash = append(wantTrash, Operation{Disk: "t2", Kind: KindTrash, Path: "Films/g.mkv", Reason: reasonRenamed, Outcome: "trashed"})
			}
			for _, want := range wantTrash {
				if !slices.Contains(ran, want) {
					t.Errorf("ran %+v, want %+v among them", ran, want)
				}
			}
			if len(out.Decisions) != 0 || len(out.Operations) != 0 {
				t.Errorf("the last pass decides %+v and runs %+v, want a pool settled", out.Decisions, out.Operations)
			}
			if got := b.text("SELECT group_concat(CAST(lpath AS TEXT) || ' ' || state, ', ') FROM (SELECT lpath, state FROM files ORDER BY lpath)"); got != "Films/h.mkv conflict" {
				t.Errorf("files %q", got)
			}
			if h1, h2 := b.readMedia("t1", "Films/h.mkv"), b.readMedia("t2", "Films/h.mkv"); h1 != holder || h2 != "film zz" {
				t.Errorf("h.mkv holds %q on t1 and %q on t2, want each version", h1, h2)
			}
			for _, gone := range []string{"Films/g.mkv", "Films/zz.mkv"} {
				if got := b.holding(gone); got != "" {
					t.Errorf("%s is on %q, want it gone", gone, got)
				}
			}
			b.keptAll(holder, "film zz")
		})
	}
}

package jobs

import (
	"fmt"
	"testing"
)

// A replacement through the view onto a name it presents from another disk than its source's (the maintainer's
// decision 8 of 2026-12-09), its copy replaced sent to the trash of that other disk, which is then failed, or taken out
// of the pool, before any pass: the copy replaced there reads gone through the view, an overwriting move, as that
// disk's walk would have read it, the file renamed goes to its name, and the operation is taken in: remedy (a) of
// flaw 79 of conformance/models/README.md, "the trash's disk too", the maintainer's remedy of 2026-12-12; before,
// that copy read unknown, and the file renamed waited for a name taken at every pass, the operation open for good.
func TestAViewReplacementAcrossDisksWhoseTrashDiskIsThenTakenOutSettles(t *testing.T) {
	for _, how := range []string{"failed", "retired"} {
		t.Run(how, func(t *testing.T) {
			b := acrossPool(t, "propagate", "t1", []string{"t2"})
			if got := b.presented("Films/b.mkv"); got != "t2" {
				t.Fatalf("b.mkv presented from %q", got)
			}
			if err := b.viewOf().Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			b.takeOut("t2", how)
			for range 4 {
				b.settle()
				b.now += settleNS + 60_000_000_000
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
			}
			if got := b.readMedia("t1", "Films/b.mkv"); got != "the film at a" {
				t.Errorf("t1 holds at b.mkv %q", got)
			}
			if got := b.text("SELECT group_concat(CAST(lpath AS TEXT), ' ') FROM files"); got != "Films/b.mkv" {
				t.Errorf("the catalog holds %s", got)
			}
			if got := b.text("SELECT group_concat(state, ' ') FROM files"); got != "degraded" {
				t.Errorf("the file's states: %s", got)
			}
			if got := b.presented("Films/b.mkv"); got != "t1" {
				t.Errorf("the view presents b.mkv from %q, want t1", got)
			}
			if out := b.pass(); len(out.Decisions) != 0 || len(out.Operations) != 0 {
				t.Errorf("one more pass still decides %+v and runs %+v", out.Decisions, out.Operations)
			}
		})
	}
}

func TestAReplacementWhoseTrashDiskIsLostReadsACopyBehind(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		for _, how := range []string{"failed", "retired"} {
			t.Run(direct+", "+how, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nreplicas = 2\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
				for _, id := range b.ids() {
					for i := range 8 {
						b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
					}
					b.write(id, "SA/g.mkv", "film g")
					b.write(id, "SA/h.mkv", "film h")
				}
				b.scan(true)
				b.passesLater(2)
				b.rename("t2", "SA/h.mkv", "SA/g.mkv")
				b.passesLater(2)
				saveThroughView(t, b, "t2", "SA/h.mkv", "a film saved")
				if n := b.count("SELECT count(*) FROM trash WHERE disk_id = 't1' AND lpath = CAST('SA/h.mkv' AS BLOB)"); n != 1 {
					t.Fatalf("%d copies of h.mkv are in the trash of t1, want the one the view presented", n)
				}
				b.gone[b.dirs["t1"]] = true
				b.passesLater(1)
				if got := b.text("SELECT CAST(c.old_lpath AS TEXT) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST('SA/g.mkv' AS BLOB) AND c.disk_id = 't1'"); got != "SA/h.mkv" {
					t.Fatalf("the catalog places the copy of t1 at %q, want it behind", got)
				}
				b.neverReadAgain(how, "t1")
				b.passesLater(6)
				holds(t, b, "SA/g.mkv", map[string]string{"t1": "absent", "t2": "film h", "t3": "film h"}, 0)
				holds(t, b, "SA/h.mkv", map[string]string{"t1": "absent", "t2": "a film saved", "t3": "a film saved"}, 0)
				if open := b.openViewOps(); len(open) != 0 {
					t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
				}
			})
		}
	}
}

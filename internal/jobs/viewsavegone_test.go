package jobs

import (
	"fmt"
	"testing"
)

// On t2, film A is moved directly onto film B's name, overwriting B's copy there; through the view, which presents B
// from t1, B is renamed onto A's name, replacing A there; one pass; on t2, A is moved directly back to its name; then
// A's name is saved through the view, landing on t3, before the next pass or while it runs. The save was made for B,
// which the view presented there, and waited for B to come there; but B is deleted since, its copies gone: the save
// waits for it no more, and joins A, whose version its user put back there, in conflict, both kept, the passes at rest
// (specs.md §15.10; the random test of the passes, seed 147677, reduced; a regression of this branch, never released).
// Before, the save waited with no row for good, Atoll's own view hiding it, and A's replica to t3 ended conflict at every
// pass.
func TestASaveForAFileDeletedSinceWaitsNoMore(t *testing.T) {
	const sag, sbh = "Shows/A/g.mkv", "Shows/B/h.mkv"
	for _, during := range []bool{false, true} {
		t.Run(fmt.Sprintf("during=%v", during), func(t *testing.T) {
			rules := "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \"restore\"\n"
			b := newBenchWith(t, rules, "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, sag, "film "+sag)
				b.write(id, sbh, "film "+sbh)
			}
			b.scan(true)
			b.passesLater(2)
			b.rename("t2", sag, sbh)
			pastTick()
			b.realClock()
			if err := b.gatedView().Rename(t.Context(), sbh, sag, false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			b.passesLater(1)
			b.rename("t2", sbh, sag)
			pastTick()
			saved := false
			save := func() {
				saved = true
				pastTick()
				saveThroughView(t, b, "t3", sag, "saved "+sag)
			}
			if !during {
				save()
			}
			b.fail = map[string]func(call, name string) error{b.dirs["t3"]: func(call, name string) error {
				if !saved && call == "mkdir" && name == "Atoll" {
					fail := b.fail
					b.fail = map[string]func(call, name string) error{}
					save()
					b.fail = fail
				}
				return nil
			}}
			b.passesLater(1)
			b.fail = map[string]func(call, name string) error{}
			if !saved {
				t.Fatal("the pass never made t3's workdir")
			}
			b.realClock()
			b.now += settleNS + 60_000_000_000
			b.asTheDaemon(t)
			if out := b.passesLater(1); len(out.Decisions) != 0 || len(out.Operations) != 0 {
				t.Errorf("a whole pass after the daemon's still decides %+v and runs %+v", out.Decisions, out.Operations)
			}
			for id, want := range map[string]string{"t1": "absent", "t2": "film " + sag, "t3": "saved " + sag} {
				if got := b.readMedia(id, sag); got != want {
					t.Errorf("%s: %s = %q, want %q", id, sag, got, want)
				}
				if got := b.readMedia(id, sbh); got != "absent" {
					t.Errorf("%s: %s = %q, want it absent", id, sbh, got)
				}
			}
			if got := b.text("SELECT state FROM files WHERE lpath = CAST('" + sag + "' AS BLOB)"); got != "conflict" {
				t.Errorf("%s is %s, want it in conflict", sag, got)
			}
			if n := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = ?", []byte(sag)); n != 2 {
				t.Errorf("%s has %d copies in the catalog, want 2", sag, n)
			}
		})
	}
}

package jobs

import (
	"fmt"
	"syscall"
	"testing"
)

// A film below a folder renamed through the view, its copy on t1 overwritten there directly by another film, which t2 moves
// to a third name: that other film takes the first's name, its copy on t3 behind, and the first waits for the name until a
// read verifies the copy a user moved there (specs.md §15.12, Rivals). The pass makes it (flaw 173), and a full scan or a
// scrub before it does as well: they then join one file there, in conflict. Before, a full scan left that copy out, as the
// first film's row on t1 gave the same name, its copy gone from there (the random test of the passes, seed 204625).
func TestACopyMovedOntoAnotherWaitsForAReadAlone(t *testing.T) {
	for _, by := range []string{"the pass", "scan --full", "scrub"} {
		t.Run(by, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \"restore\"\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				for i := range 8 {
					b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
				}
				b.write(id, "F/h.mkv", "film F")
				b.write(id, "SB/h.mkv", "film S")
			}
			b.scan(true)
			b.passesLater(2)
			pastTick()
			b.realClock()
			b.fail[b.dirs["t1"]] = func(call, _ string) error {
				if call == "rename" {
					return syscall.EIO
				}
				return nil
			}
			if err := b.gatedView().Rename(t.Context(), "SB", "SA", false, viewer); err != nil {
				t.Fatal(err)
			}
			delete(b.fail, b.dirs["t1"])
			pastTick()
			b.pass()
			pastTick()
			b.rename("t2", "F/h.mkv", "F/g.mkv")
			b.rename("t1", "F/h.mkv", "SA/h.mkv")
			pastTick()
			b.realClock()
			b.now += settleNS + 60_000_000_000
			if by != "the pass" {
				waits := false
				for i := 0; i < 6 && !waits; i++ {
					out, err := RunLaterOn(t.Context(), b.db, b.config, b, true, nil, nil, nil, nil, nil)
					if err != nil {
						t.Fatal(err)
					}
					waits, b.now = len(out.ToRead) > 0, max(b.now, out.NextDue.Int64)
				}
				const unread = "SELECT count(*) FROM copies WHERE verified_ns IS NULL"
				if !waits || b.count(unread) == 0 {
					t.Fatalf("no copy waits to be read: %s", b.filesLine())
				}
				if by == "scrub" {
					b.scrub(ScrubOptions{Apply: true})
				} else {
					b.scan(true)
				}
				if n := b.count(unread); n != 0 {
					t.Errorf("%s leaves %d copies not read: %s", by, n, b.filesLine())
				}
			}
			restsAsTheDaemon(t, b)
			for at, want := range map[string]string{
				"t1 SA/h.mkv": "film F", "t2 SA/h.mkv": "film S", "t3 SA/h.mkv": "film S",
				"t1 F/g.mkv": "film F", "t2 F/g.mkv": "film F", "t3 F/g.mkv": "film F",
			} {
				if got := b.readMedia(at[:2], at[3:]); got != want {
					t.Errorf("%s: %q, want %q: %s", at, got, want, b.filesLine())
				}
			}
			if got := b.text("SELECT state FROM files WHERE lpath = CAST('SA/h.mkv' AS BLOB)"); got != "conflict" {
				t.Errorf("the file at the name is %q, want conflict: %s", got, b.filesLine())
			}
		})
	}
}

package jobs

import (
	"testing"
)

// A file renamed through the view on a disk that then fails, or leaves the pool, before any pass, the name it took being
// another file's on a disk still read: moved there directly by a user, or made there. That rename went with its disk: the
// file keeps its name and what is left of it, and the other the name, neither in conflict, nothing sent to the trash, as
// when the first was renamed directly on the disk lost; the view presents both (specs.md §15.12, Rivals; the reason of
// flaw 98's remedy, "their bytes staying at the name on the other disk", is none on a disk never read again). Before, the
// last copy to be read of the first went to its disk's trash, and the second was in conflict with a version no disk of the
// pool held; never released.
func TestARenameThroughTheViewLostWithItsDiskLeavesTheNameToTheFileThere(t *testing.T) {
	const b1, z, c, d = "Films/b.mkv", "Films/z.mkv", "Films/c.mkv", "Films/d.mkv"
	for _, how := range []string{"failed", "retired"} {
		for _, form := range []string{"moved there", "moved there, a pass between", "moved there, the first moved on", "made there", "the first on the disk lost alone"} {
			t.Run(how+", "+form, func(t *testing.T) {
				const rules = "[defaults]\nsettle = \"0s\"\nreplicas = 0\n"
				b := newBenchWith(t, rules, "t1", "t2")
				for _, id := range b.ids() {
					b.write(id, b1, "film b")
					if id == "t1" || form != "the first on the disk lost alone" {
						b.write(id, z, "film z")
					}
				}
				b.scan(true)
				b.passesLater(1)
				if on := b.presented(z); on != "t1" {
					t.Fatalf("%s presented on %s", z, on)
				}
				pastTick()
				b.realClock()
				if err := b.gatedView().Rename(t.Context(), z, c, false, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
				if form == "moved there, a pass between" {
					b.pass()
				}
				b.base += rules
				b.neverReadAgain(how, "t1")
				want := map[string]string{b1: "absent", c: "film b", z: "film z"}
				switch form {
				case "made there":
					b.write("t2", c, "a new film")
					want[b1], want[c] = "film b", "a new film"
				case "the first on the disk lost alone":
					b.rename("t2", b1, c)
					want[z] = "absent"
				case "moved there, the first moved on":
					b.rename("t2", b1, c)
					b.rename("t2", z, d)
					want[z], want[d] = "absent", "film z"
				default:
					b.rename("t2", b1, c)
				}
				restsAsTheDaemon(t, b, "t1")
				for name, version := range want {
					if got := b.readMedia("t2", name); got != version {
						t.Errorf("t2 holds %q at %s, want %q: %s", got, name, version, b.filesLine())
					}
				}
				if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
					t.Errorf("%d files in conflict: %s", n, b.filesLine())
				}
				if n := b.count("SELECT count(*) FROM trash"); n != 0 {
					t.Errorf("%d copies in the trash: %s", n, b.filesLine())
				}
				if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = 'done'"); n != 0 {
					t.Errorf("%d operations of the view not taken in: %s", n, b.filesLine())
				}
				for name, version := range want {
					if on := b.presented(name); (on == "t2") != (version != "absent") {
						t.Errorf("the view presents %s from %q", name, on)
					}
				}
			})
		}
	}
}

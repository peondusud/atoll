package jobs

import "testing"

// A file renamed directly on one disk, then renamed through the view from another, which is lost for good, a pass having
// given the file its direct name meanwhile: what the view did on that disk went with it, and the file stays at the name it has
// (specs.md §18, §21.2; flaw 142 of conformance/models/README.md). Before, the view's operation was never taken in, the
// copy on the lost disk being behind at the name the operation emptied: the view presented the new name from that disk
// for good, a file nobody could open, and a folder's rename above it answered EXDEV.
func TestARenameThroughTheViewOfAFileRenamedElsewhereGoesWithItsDisk(t *testing.T) {
	const name, direct, to = "S/g.mkv", "F/g.mkv", "S/h.mkv"
	for _, how := range []string{"failed", "retired"} {
		for _, over := range []bool{false, true} {
			t.Run(how+map[bool]string{true: ", onto a file"}[over], func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
				for _, id := range b.ids() {
					b.write(id, "rest.mkv", "the rest")
					b.write(id, "F/rest.mkv", "the rest")
					b.write(id, name, "film g")
				}
				if over {
					b.write("t2", to, "film h")
				}
				b.scan(true)
				settlesThroughView(t, b)
				pastTick()
				b.rename("t3", name, direct)
				pastTick()
				b.realClock()
				b.now += settleNS + 60_000_000_000
				b.pass()
				pastTick()
				b.realClock()
				if err := b.viewOf().Rename(t.Context(), name, to, false, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
				// Its disk goes before a pass reads what the view did there: that pass gives the file its direct name.
				from := b.presented(to)
				b.gone[b.dirs[from]] = true
				b.realClock()
				b.now += settleNS + 60_000_000_000
				b.pass()
				b.gone = map[string]bool{}
				b.neverReadAgain(how, from)
				pastTick()
				restsAsTheDaemon(t, b, from)
				if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = 'done'"); n != 0 {
					t.Errorf("%d operations of the view not taken in: %s", n, b.filesLine())
				}
				if got := b.presented(direct); got == "" || got == from {
					t.Errorf("the view presents %s from %q: %s", direct, got, b.filesLine())
				}
			})
		}
	}
}

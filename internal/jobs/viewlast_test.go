package jobs

import (
	"fmt"
	"testing"
)

// A version the view put at a name, then replaced there by a file renamed from another disk, whose own disk fails or
// leaves the pool before any pass: it was replaced, as it is with that disk there, and its file is deleted on the other
// disks (specs.md §21.2, "The last replaces"; flaw 136 of conformance/models/README.md). Before, the pass read that file
// moved to the name for good: it waited for the name another had, hidden by the view, and the view's operations were
// never taken in.
func TestAVersionTheViewReplacedOnADiskLostSinceWasReplaced(t *testing.T) {
	const first, name = "Films/f.mkv", "A/g.mkv"
	for _, how := range []string{"", "failed", "retired"} {
		for _, direct := range []string{"propagate", "restore"} {
			for _, then := range []string{"", "renamed", "deleted"} {
				for _, passed := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/%s/then %s/passed %v", how, direct, then, passed), func(t *testing.T) {
						b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = %q\n", direct), "t1", "t2", "t3")
						for _, id := range b.ids() {
							b.write(id, first, "film f")
							b.write(id, name, "the film g")
						}
						b.scan(true)
						pastTick()
						b.realClock()
						if err := b.gatedView().Rename(t.Context(), first, name, false, viewer); err != nil {
							t.Fatal(err)
						}
						saveThroughView(t, b, "t3", name, "the version saved")
						at := name
						switch then {
						case "renamed":
							at = "A/h.mkv"
							if err := b.gatedView().Rename(t.Context(), name, at, true, viewer); err != nil {
								t.Fatal(err)
							}
						case "deleted":
							if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
								t.Fatal(err)
							}
						}
						pastTick()
						if passed {
							b.gone[b.dirs["t1"]] = true
							b.passes(1)
							b.gone = map[string]bool{}
						}
						if how != "" {
							b.neverReadAgain(how, "t1")
						}
						settlesThroughView(t, b)
						for _, id := range []string{"t1", "t2", "t3"} {
							if id == "t1" && how != "" {
								continue
							}
							if got := b.readMedia(id, first); got != "absent" {
								t.Errorf("%s holds %q at %s, replaced since", id, got, first)
							}
							want := "the version saved"
							if then == "deleted" {
								want = "absent"
							}
							if got := b.readMedia(id, at); got != want {
								t.Errorf("%s holds %q at %s, want %q", id, got, at, want)
							}
						}
					})
				}
			}
		}
	}
}

// A file the view deleted, one of its copies changed directly since, as another moved on a disk that then fails or leaves
// the pool: the file kept for that change is presented, and the deletion taken in, as that disk says nothing more
// (specs.md §21.2; flaw 137 of conformance/models/README.md). Before, the copy there, whose clock never ends, held the
// deletion open for good, the view hiding the file.
func TestAFileKeptAfterADeletionThroughTheViewIsPresentedOnceADiskIsLost(t *testing.T) {
	const name, other = "A/g.mkv", "Films/h.mkv"
	for _, how := range []string{"failed", "retired"} {
		for _, direct := range []string{"propagate", "restore"} {
			for _, gone := range []string{"moved", "removed"} {
				t.Run(how+"/"+direct+"/"+gone, func(t *testing.T) {
					b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = %q\n", direct), "t1", "t2", "t3")
					b.write("t2", name, "film g")
					b.write("t3", name, "film g")
					b.scan(true)
					b.passes(2)
					b.realClock()
					pastTick()
					if b.presented(name) != "t2" {
						t.Fatalf("the view presents the file from %s", b.presented(name))
					}
					if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
						t.Fatal(err)
					}
					pastTick()
					b.write("t3", name, "edited since")
					if gone == "moved" {
						b.rename("t1", name, other)
					} else {
						b.remove("t1", name)
					}
					pastTick()
					b.realClock()
					b.now += settleNS / 2
					b.pass()
					b.gone[b.dirs["t1"]] = true
					b.passes(2)
					b.gone = map[string]bool{}
					b.neverReadAgain(how, "t1")
					restsAsTheDaemon(t, b, "t1")
					if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = 'done'"); n != 0 {
						t.Errorf("%d operations of the view no pass took in", n)
					}
					if got := b.readMedia("t2", name); got != "edited since" {
						t.Errorf("t2 holds %q", got)
					}
					if b.presented(name) == "" {
						t.Error("the view hides the file kept")
					}
				})
			}
		}
	}
}

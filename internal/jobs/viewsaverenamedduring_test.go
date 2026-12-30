package jobs

import (
	"fmt"
	"testing"
)

func (b *bench) actAtCall(disk string, calls int, act func()) (acted bool) {
	b.t.Helper()
	b.fail = map[string]func(call, name string) error{b.dirs[disk]: func(string, string) error {
		if calls--; calls == -1 {
			fail := b.fail
			b.fail = map[string]func(call, name string) error{}
			act()
			b.fail, acted = fail, true
		}
		return nil
	}}
	b.pass()
	b.fail = map[string]func(call, name string) error{}
	return acted
}

func TestASaveBroughtToAFilmsNameThenRenamedDuringAPassKeepsItsLastName(t *testing.T) {
	const save = "a save made through the view on t2"
	for _, replicas := range []int{0, 1} {
		t.Run(fmt.Sprintf("replicas %d", replicas), func(t *testing.T) {
			moments := 0
			for calls := 0; ; calls += 3 {
				b := benchOnTheKernelsClock(t, "propagate", replicas, map[string][]string{"F/g": {"t1", "t3"}, "B/h": {"t1", "t2", "t3"}})
				pastTick()
				b.realClock()
				saveThroughView(t, b, "t2", "B/h", save)
				pastTick()
				b.realClock()
				renamedInView(t, b, "B/h", "F/g")
				pastTick()
				b.realClock()
				if !b.actAtCall("t2", calls, func() {
					pastTick()
					b.realClock()
					renamedInView(t, b, "F/g", "F/h")
					pastTick()
				}) {
					break
				}
				moments++
				b.passesLater(5)
				kept := 0
				for _, id := range b.ids() {
					for _, name := range []string{"F/g", "B/h"} {
						if got := b.readMedia(id, name); got != "absent" {
							t.Errorf("renamed at call %d of the pass: %s holds %q at %s", calls, id, got, name)
						}
					}
					if got := b.readMedia(id, "F/h"); got == save {
						kept++
					} else if got != "absent" {
						t.Errorf("renamed at call %d of the pass: %s holds %q at F/h", calls, id, got)
					}
				}
				if kept != replicas+1 {
					t.Errorf("renamed at call %d of the pass: %d disks hold the save at F/h, want %d", calls, kept, replicas+1)
				}
				b.inNoConflict()
			}
			if moments < 8 {
				t.Errorf("the pass made calls on t2 at %d moments, want 8 at least", moments)
			}
		})
	}
}

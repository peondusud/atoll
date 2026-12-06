package jobs

import (
	"syscall"
	"testing"
)

// A folder the view removed and then made again at its name, before a pass, stays: the pass takes away from the disks
// where it was not empty what the removal left there, a disk that refused it, but never what a later operation of the
// view put at that name on a disk, its own, made for the user after the removal (specs.md §21.2, "A folder the view
// removed goes from each disk where it was not empty yet"; an observation of 2026-12-06, found with observation 10's
// test: before, the pass took the folder made again away too, as what the removal left there, and the user's folder
// was gone; empty, nothing in it was lost). Shows/D, an empty folder on t1 and t2; the view removes it, t2 refusing at
// once when refuse says so, and makes it again, on t1 (t2 the fuller).
func TestAFolderTheViewMakesAgainAfterItsRemovalStays(t *testing.T) {
	for _, tc := range []struct {
		name   string
		refuse bool
	}{
		{"removed from both", false},
		{"t2 refusing the removal", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.mkdir(id, "Shows/D")
				b.write(id, "Shows/x.mkv", "the episode")
			}
			b.scan(true)
			b.now += 60_000_000_000
			if tc.refuse {
				b.fail[b.dirs["t2"]] = func(call, name string) error {
					if call == "rmdir" && name == "D" {
						return syscall.EACCES
					}
					return nil
				}
			}
			if err := b.viewOf().Rmdir(t.Context(), "Shows/D", viewer); err != nil {
				t.Fatal(err)
			}
			b.fail[b.dirs["t2"]] = nil
			if got := b.exists("t2", "media/Shows/D"); got != tc.refuse {
				t.Fatalf("t2 holds Shows/D after the removal: %v", got)
			}
			b.spaces = map[string][2]int64{b.dirs["t2"]: {1 << 30, 1 << 28}}
			if _, err := b.viewOf().Mkdir(t.Context(), "Shows/D", 0o755, viewer); err != nil {
				t.Fatal(err)
			}
			if !b.exists("t1", "media/Shows/D") {
				t.Fatal("the view did not make Shows/D again on t1")
			}
			b.passes(3)
			if !b.exists("t1", "media/Shows/D") {
				t.Error("the folder the view made again after its removal is gone from t1")
			}
			if b.exists("t2", "media/Shows/D") {
				t.Error("what the removal left on t2 is still there")
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("operations of the view not taken in: %+v", open)
			}
		})
	}
}

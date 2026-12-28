package jobs

import "testing"

func TestARenameOfTheViewUndoneHidesNothingAtItsName(t *testing.T) {
	const first, replaced, third = "A/h.mkv", "B/g.mkv", "F/x.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		t.Run(direct, func(t *testing.T) {
			all := []string{"t1", "t2", "t3"}
			b := benchOnTheKernelsClock(t, direct, 1, map[string][]string{first: {"t1", "t2"}, replaced: {"t2", "t3"}, third: {"t1", "t2"}, "A/k.mkv": all, "B/k.mkv": all, "F/k.mkv": all})
			b.actsOfForm(t, "move t2 A/h.mkv B/g.mkv; rename B/g.mkv F/x.mkv; rename A/h.mkv B/g.mkv")
			if open := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL"); open != 0 {
				t.Errorf("%d operations of the view no pass took in: %s", open, b.filesLine())
			}
			last, other := third, replaced
			if direct == "propagate" {
				last, other = replaced, third
			}
			for _, id := range []string{"t1", "t2"} {
				if got := b.readMedia(id, last); got != "film "+first {
					t.Errorf("%s holds %q at %s: %s", id, got, last, b.filesLine())
				}
			}
			if got := b.readMedia("t3", other); direct == "restore" && got != "film "+replaced {
				t.Errorf("t3 holds %q at %s: %s", got, other, b.filesLine())
			}
		})
	}
}

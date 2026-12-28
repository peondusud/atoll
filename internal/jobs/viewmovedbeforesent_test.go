package jobs

import (
	"strings"
	"testing"
)

func TestACopyMovedAwayDirectlyIsNotWhatTheViewSentFromItsName(t *testing.T) {
	const moved, held, renamed = "A/z.mkv", "B/g.mkv", "F/g.mkv"
	all := []string{"t1", "t2", "t3"}
	for _, c := range []struct{ name, acts string }{
		{"renamed there, then saved", "move t2 A/z.mkv B/g.mkv; rename F/g.mkv A/z.mkv; save A/z.mkv t3"},
		{"edited, renamed there, then saved", "edit t2 F/g.mkv; move t2 A/z.mkv B/g.mkv; rename F/g.mkv A/z.mkv; save A/z.mkv t3"},
		{"renamed there, then saved twice", "move t2 A/z.mkv B/g.mkv; rename F/g.mkv A/z.mkv; save A/z.mkv t3; save A/z.mkv t3"},
	} {
		for _, direct := range []string{"propagate", "restore"} {
			t.Run(c.name+" "+direct, func(t *testing.T) {
				b := benchOnTheKernelsClock(t, direct, 1, map[string][]string{moved: all, held: {"t1", "t3"}, renamed: {"t2", "t3"}, "A/k.mkv": all, "B/k.mkv": all, "F/k.mkv": all})
				b.actsOfForm(t, c.acts)
				saved := 0
				for _, id := range all {
					if strings.HasPrefix(b.readMedia(id, moved), "saved on ") {
						saved++
					}
				}
				if saved != 2 {
					t.Errorf("%d copies of the save: %s", saved, b.filesLine())
				}
				if state := b.text("SELECT state FROM files WHERE lpath = CAST(? AS BLOB)", held); state != "conflict" {
					t.Errorf("%s is %s: %s", held, state, b.filesLine())
				}
				if got := b.readMedia("t2", held); got != "film "+moved {
					t.Errorf("t2 holds %q at %s", got, held)
				}
				if open := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL"); open != 0 {
					t.Errorf("%d operations of the view no pass took in", open)
				}
			})
		}
	}
}

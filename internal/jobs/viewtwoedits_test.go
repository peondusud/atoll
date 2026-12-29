package jobs

import (
	"strings"
	"testing"
)

func TestTwoEditsMadeDirectlyAroundWhatTheViewDidAreAConflict(t *testing.T) {
	const film, other = "F/h.mkv", "A/z.mkv"
	all := []string{"t1", "t2", "t3"}
	for _, c := range []struct {
		name, acts string
		replicas   int
		films      map[string][]string
		conflict   string
		want       map[string]string
	}{
		{"saved, renamed over another and saved again, both copies left at its old name edited",
			"save A/z.mkv t1; rename A/z.mkv F/h.mkv; save F/h.mkv t1; edit t3 A/z.mkv; edit t1 A/z.mkv longer", 1,
			map[string][]string{film: {"t2", "t3"}, other: {"t1", "t3"}}, other,
			map[string]string{"t1 A/z.mkv": "edited on ", "t3 A/z.mkv": "edited on ", "t1 F/h.mkv": "saved on "}},
		{"the same on every disk, no replica",
			"save A/z.mkv t3; rename A/z.mkv F/h.mkv; save F/h.mkv t3; edit t2 A/z.mkv; edit t3 A/z.mkv longer", 0,
			map[string][]string{film: all, other: all}, other,
			map[string]string{"t2 A/z.mkv": "edited on ", "t3 A/z.mkv": "edited on ", "t3 F/h.mkv": "saved on "}},
		{"saved twice where a film was renamed from, the first save edited, the second one's disk away",
			"rename F/h.mkv A/z.mkv; save F/h.mkv t1; save F/h.mkv t3; edit t1 F/h.mkv; away t3; back", 1,
			map[string][]string{film: {"t2", "t3"}, other: {"t1", "t3"}}, film,
			map[string]string{"t1 F/h.mkv": "edited on ", "t3 F/h.mkv": "saved on ", "t2 A/z.mkv": "film F/h.mkv"}},
	} {
		for _, direct := range []string{"propagate", "restore"} {
			t.Run(c.name+" "+direct, func(t *testing.T) {
				films := map[string][]string{"A/k.mkv": all, "F/k.mkv": all}
				for name, on := range c.films {
					films[name] = on
				}
				b := benchOnTheKernelsClock(t, direct, c.replicas, films)
				b.actsOfForm(t, c.acts)
				for at, prefix := range c.want {
					id, name, _ := strings.Cut(at, " ")
					if got := b.readMedia(id, name); !strings.HasPrefix(got, prefix) {
						t.Errorf("%s holds %q at %s, want %q: %s", id, got, name, prefix, b.filesLine())
					}
				}
				if state := b.text("SELECT state FROM files WHERE lpath = CAST(? AS BLOB)", c.conflict); state != "conflict" {
					t.Errorf("%s is %s: %s", c.conflict, state, b.filesLine())
				}
			})
		}
	}
}

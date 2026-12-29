package jobs

import "testing"

func TestAFilmRenamedOverAnotherIsNeverLeftInATrashAlone(t *testing.T) {
	all := []string{"t1", "t2", "t3"}
	two := map[string][]string{"A/g.mkv": {"t1", "t2"}, "A/h.mkv": {"t1", "t2"}}
	for name, c := range map[string]struct {
		films map[string][]string
		acts  string
		want  map[string]string
	}{
		"its old name saved twice": {two, "rename A/g.mkv A/h.mkv; save A/g.mkv t3; save A/g.mkv t2",
			map[string]string{"A/h.mkv": "film A/g.mkv", "A/g.mkv": "saved on t2"}},
		"below a folder just renamed": {two, "rename A B; rename B/g.mkv B/h.mkv; save B/g.mkv t3; save B/g.mkv t2",
			map[string]string{"B/h.mkv": "film A/g.mkv", "B/g.mkv": "saved on t2"}},
		"the name it took left by a second film, given to its own": {two, "rename A/h.mkv A/x.mkv; rename A/g.mkv A/h.mkv; rename A/x.mkv A/g.mkv; save A/g.mkv t2",
			map[string]string{"A/h.mkv": "film A/g.mkv", "A/g.mkv": "saved on t2"}},
		"after passes without its disk": {two, "rename A/g.mkv A/h.mkv; save A/g.mkv t3; save A/g.mkv t2; away t1; pass; later",
			map[string]string{"A/h.mkv": "film A/g.mkv", "A/g.mkv": "saved on t2"}},
	} {
		for _, direct := range []string{"propagate", "restore"} {
			for _, state := range []string{"failed", "retired"} {
				t.Run(name+", "+direct+", "+state, func(t *testing.T) {
					films := map[string][]string{"A/k.mkv": all, "F/k.mkv": all}
					for at, on := range c.films {
						films[at] = on
					}
					b := benchOnTheKernelsClock(t, direct, 1, films)
					b.playForm(t, c.acts)
					b.gone = map[string]bool{}
					b.neverReadAgain(state, "t1")
					b.passesLater(6)
					for at, want := range c.want {
						for _, id := range all[1:] {
							if got := b.readMedia(id, at); got != want {
								t.Errorf("%s holds %q at %s, want %q", id, got, at, want)
							}
						}
					}
					b.settledView()
				})
			}
		}
	}
}

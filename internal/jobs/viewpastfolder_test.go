package jobs

import "testing"

func TestWhatTheViewDidPastAFolderJustRenamedStandsOnceADiskIsLost(t *testing.T) {
	all := []string{"t1", "t2", "t3"}
	const taken = "rename A B; rename B/g.mkv B/x.mkv; save B/g.mkv t3; save B/g.mkv t2; "
	for name, c := range map[string]struct {
		films    map[string][]string
		replicas int
		acts     string
		lost     string
		want     map[string]string
	}{
		"a late copy the view took to its film's name": {
			map[string][]string{"A/g.mkv": {"t1", "t2"}}, 1, taken + "away t1; pass; later", "t1",
			map[string]string{"B/x.mkv": "film A/g.mkv", "B/g.mkv": "saved on t2"},
		},
		"a late copy taken there, its film renamed on": {
			map[string][]string{"A/g.mkv": {"t1", "t2"}, "A/h.mkv": all}, 1, taken + "rename B/x.mkv B/y.mkv; away t1; pass; later", "t1",
			map[string]string{"B/x.mkv": "absent", "B/y.mkv": "film A/g.mkv", "B/g.mkv": "saved on t2", "B/h.mkv": "film A/h.mkv"},
		},
		"a late copy taken there, its film deleted": {
			map[string][]string{"A/g.mkv": {"t1", "t2"}, "A/h.mkv": all}, 1, taken + "delete B/x.mkv; away t1; pass; later", "t1",
			map[string]string{"B/x.mkv": "absent", "B/g.mkv": "saved on t2", "B/h.mkv": "film A/h.mkv"},
		},
		"a late copy taken there, its film replaced": {
			map[string][]string{"A/g.mkv": {"t1", "t2"}, "A/h.mkv": all}, 1, taken + "rename B/h.mkv B/x.mkv; away t1; pass; later", "t1",
			map[string]string{"B/x.mkv": "film A/h.mkv", "B/g.mkv": "saved on t2", "B/h.mkv": "absent"},
		},
		"a film renamed over another, saved, then given the name the other had": {
			map[string][]string{"A/g.mkv": all, "A/h.mkv": {"t1", "t3"}}, 2,
			"rename A B; rename B/h.mkv B/x.mkv; rename B/g.mkv B/x.mkv; save B/x.mkv t1; rename B/x.mkv B/h.mkv", "t1",
			map[string]string{"B/h.mkv": "film A/g.mkv", "B/g.mkv": "absent", "B/x.mkv": "absent"},
		},
		"a film saved under two names, its first save's disk away": {
			map[string][]string{"A/g.mkv": {"t1", "t3"}}, 0,
			"rename A B; save B/g.mkv t1; rename B/g.mkv B/x.mkv; save B/x.mkv t3; rename B/x.mkv B/h.mkv; away t1; pass; later", "t1",
			map[string]string{"B/h.mkv": "saved on t3", "B/g.mkv": "absent", "B/x.mkv": "absent"},
		},
		"a film saved, renamed and deleted, another disk lost since": {
			map[string][]string{"A/g.mkv": all}, 0,
			"rename A B; save B/g.mkv t1; rename B/g.mkv B/h.mkv; delete B/h.mkv; later; later", "t3",
			map[string]string{"B/g.mkv": "absent", "B/h.mkv": "absent"},
		},
	} {
		for _, direct := range []string{"propagate", "restore"} {
			for _, state := range []string{"failed", "retired"} {
				t.Run(name+", "+direct+", "+state, func(t *testing.T) {
					films := map[string][]string{"A/k.mkv": all, "F/k.mkv": all}
					for at, on := range c.films {
						films[at] = on
					}
					b := benchOnTheKernelsClock(t, direct, c.replicas, films)
					b.playForm(t, c.acts)
					b.gone = map[string]bool{}
					b.neverReadAgain(state, c.lost)
					b.passesLater(6)
					for at, want := range c.want {
						held := false
						for _, id := range all {
							if id == c.lost {
								continue
							}
							got := b.readMedia(id, at)
							held = held || got == want
							if got != want && got != "absent" {
								t.Errorf("%s holds %q at %s, want %q", id, got, at, want)
							}
						}
						if want != "absent" && !held {
							t.Errorf("no disk left holds %s", at)
						}
					}
					b.settledView()
				})
			}
		}
	}
}

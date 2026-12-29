package jobs

import (
	"testing"
)

func TestAFilmDeletedThroughTheViewStaysDeletedOnceItsDiskIsBack(t *testing.T) {
	const saved = "saved through the view"
	all := []string{"t1", "t2", "t3"}
	for _, direct := range []string{"propagate", "restore"} {
		for _, tc := range []struct {
			name, away, want string
			acts             func(t *testing.T, b *bench)
		}{
			{"saved, renamed, deleted", "t2", "absent", func(t *testing.T, b *bench) {
				saveThroughView(t, b, "t2", "B/g.mkv", saved)
				renamedInView(t, b, "B/g.mkv", "B/h.mkv")
				unlinkedInView(t, b, "B/h.mkv")
			}},
			{"deleted, saved, renamed", "t1", saved, func(t *testing.T, b *bench) {
				unlinkedInView(t, b, "B/g.mkv")
				saveThroughView(t, b, "t1", "B/g.mkv", saved)
				renamedInView(t, b, "B/g.mkv", "B/h.mkv")
			}},
		} {
			t.Run(direct+" "+tc.name, func(t *testing.T) {
				b := benchOnTheKernelsClock(t, direct, 2, map[string][]string{"A/g.mkv": all, "A/h.mkv": all})
				renamedInView(t, b, "A", "B")
				tc.acts(t, b)
				b.gone = map[string]bool{b.dirs[tc.away]: true}
				b.passesLater(3)
				b.gone = map[string]bool{}
				b.passesLater(6)
				for _, id := range all {
					if got := b.readMedia(id, "B/h.mkv"); got != tc.want {
						t.Errorf("%s holds %q at B/h.mkv, want %q", id, got, tc.want)
					}
					if got := b.readMedia(id, "B/g.mkv"); got != "absent" {
						t.Errorf("%s holds %q at B/g.mkv, want nothing", id, got)
					}
				}
				if n := b.text("SELECT count(*) FROM files WHERE state = 'conflict'"); n != "0" {
					t.Errorf("%s files in conflict", n)
				}
				if out := b.pass(); len(out.Decisions)+len(out.Operations) > 0 {
					t.Errorf("a pass after them does %v %v", out.Decisions, out.Operations)
				}
			})
		}
	}
}

func renamedInView(t *testing.T, b *bench, from, to string) {
	t.Helper()
	if err := b.gatedView().Rename(t.Context(), from, to, false, viewer); err != nil {
		t.Fatal(err)
	}
}

func unlinkedInView(t *testing.T, b *bench, name string) {
	t.Helper()
	if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
		t.Fatal(err)
	}
}

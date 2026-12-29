package jobs

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func benchOnTheKernelsClock(t *testing.T, direct string, replicas int, films map[string][]string) *bench {
	t.Helper()
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = "+strconv.Itoa(replicas)+"\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
	b.now = time.Now().Add(-time.Hour).UnixNano()
	for _, id := range b.ids() {
		for i := range 8 {
			b.write(id, "Rest/"+strconv.Itoa(i)+".mkv", "rest "+strconv.Itoa(i))
		}
	}
	for name, on := range films {
		for _, id := range on {
			b.write(id, name, "film "+name)
		}
	}
	b.scan(true)
	for range 2 {
		pastTick()
		b.realClock()
		b.pass()
	}
	return b
}

func (b *bench) lookedOnItsClock() {
	b.t.Helper()
	b.exec("UPDATE copies SET looked_ns = first_seen_ns")
}

func (b *bench) actsOfForm(t *testing.T, acts string) {
	t.Helper()
	b.playForm(t, acts)
	b.passesLater(6)
}

func (b *bench) playForm(t *testing.T, acts string) {
	t.Helper()
	view := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, act := range strings.Split(acts, "; ") {
		f := strings.Fields(act)
		pastTick()
		b.realClock()
		switch f[0] {
		case "save":
			saveThroughView(t, b, f[2], f[1], "saved on "+f[2])
		case "rename":
			view(b.gatedView().Rename(t.Context(), f[1], f[2], false, viewer))
		case "delete":
			view(b.gatedView().Unlink(t.Context(), f[1], viewer))
		case "edit":
			b.write(f[1], f[2], strings.Join(append([]string{"edited on", f[1], "at", f[2]}, f[3:]...), " "))
		case "move":
			b.rename(f[1], f[2], f[3])
		case "away":
			b.gone = map[string]bool{b.dirs[f[1]]: true}
			for range 2 {
				pastTick()
				b.realClock()
				b.pass()
			}
		case "back":
			b.gone = map[string]bool{}
		case "pass":
			b.pass()
		case "later":
			b.passesLater(1)
		default:
			t.Fatalf("no act %q", act)
		}
	}
	pastTick()
	b.realClock()
}

func TestAnEditMadeDirectlyStaysBesideWhatTheViewDid(t *testing.T) {
	const film, other = "F/h.mkv", "A/z.mkv"
	all := []string{"t1", "t2", "t3"}
	for _, c := range []struct {
		name, acts string
		replicas   int
		films      map[string][]string
		edited     string
		saved      string
	}{
		{"saved, its disk away", "save F/h.mkv t1; edit t3 F/h.mkv; away t1; back", 0, map[string][]string{film: all}, film, film},
		{"edited first, its disk away", "edit t3 F/h.mkv; save F/h.mkv t1; away t1; back", 0, map[string][]string{film: all}, film, film},
		{"saved where the view had renamed another", "rename A/z.mkv F/h.mkv; save F/h.mkv t1; edit t3 F/h.mkv", 0,
			map[string][]string{other: {"t1", "t2"}, film: {"t2", "t3"}}, film, film},
		{"saved so, two replicas", "rename A/z.mkv F/h.mkv; save F/h.mkv t1; edit t3 F/h.mkv", 2,
			map[string][]string{other: {"t1", "t2"}, film: {"t2", "t3"}}, film, film},
		{"saved so, the film that moved edited too", "rename A/z.mkv F/h.mkv; save F/h.mkv t1; edit t3 F/h.mkv; edit t2 A/z.mkv", 2,
			map[string][]string{other: {"t1", "t2"}, film: {"t2", "t3"}}, film, film},
		{"saved, then deleted, its disk away", "save F/h.mkv t2; delete F/h.mkv; edit t3 F/h.mkv; away t2; back", 1, map[string][]string{film: {"t2", "t3"}}, film, ""},
		{"saved, then renamed, its disk away", "save F/h.mkv t2; rename F/h.mkv A/h.mkv; edit t3 F/h.mkv; away t2; back", 0, map[string][]string{film: all}, film, "A/h.mkv"},
		{"another renamed there after a save", "save A/z.mkv t2; edit t3 A/z.mkv; rename F/h.mkv A/z.mkv", 1,
			map[string][]string{film: {"t2", "t3"}, other: {"t1", "t3"}}, other, ""},
		{"another renamed there, its disk away", "rename A/z.mkv F/h.mkv; edit t3 F/h.mkv; away t1; back", 0, map[string][]string{film: all, other: all}, film, ""},
		{"saved again where it was renamed from", "save A/z.mkv t2; rename A/z.mkv A/h.mkv; save A/z.mkv t2; edit t1 A/z.mkv", 0, map[string][]string{other: all}, other, other},
		{"saved twice, the first one's disk away", "save A/z.mkv t2; save A/z.mkv t1; edit t2 A/z.mkv; away t2; back", 0, map[string][]string{other: all}, other, other},
		{"saved where another was renamed, a third disk away", "rename A/z.mkv F/h.mkv; save F/h.mkv t1; edit t3 F/h.mkv; away t2; back", 0,
			map[string][]string{other: {"t1", "t2"}, film: {"t2", "t3"}}, film, film},
		{"edited at both names after a rename and a save", "rename F/h.mkv A/z.mkv; save A/z.mkv t3; edit t3 F/h.mkv; edit t1 A/z.mkv", 0,
			map[string][]string{film: all, other: all}, other, other},
		{"renamed onto a save, its disk away", "save F/h.mkv t1; rename A/z.mkv F/h.mkv; edit t3 A/z.mkv; away t1; back", 0, map[string][]string{film: all, other: all}, film, ""},
		{"renamed onto two saves, its disk away", "save F/h.mkv t2; save F/h.mkv t3; rename A/z.mkv F/h.mkv; edit t2 A/z.mkv; away t1; back", 0,
			map[string][]string{film: all, other: all}, film, ""},
		{"renamed onto two saves, both names edited", "save A/z.mkv t3; save A/z.mkv t1; rename F/h.mkv A/z.mkv; edit t3 A/z.mkv; edit t3 F/h.mkv; away t2; back", 1,
			map[string][]string{film: {"t2", "t3"}, other: {"t1", "t3"}}, other, ""},
	} {
		for _, direct := range []string{"propagate", "restore"} {
			t.Run(c.name+" "+direct, func(t *testing.T) {
				films := map[string][]string{"A/k.mkv": all, "F/k.mkv": all}
				for name, on := range c.films {
					films[name] = on
				}
				b := benchOnTheKernelsClock(t, direct, c.replicas, films)
				b.actsOfForm(t, c.acts)
				held := func(name, prefix string) (n int) {
					for _, id := range all {
						if strings.HasPrefix(b.readMedia(id, name), prefix) {
							n++
						}
					}
					return n
				}
				if held(c.edited, "edited on ") == 0 {
					t.Errorf("nothing holds the edit at %s: %s", c.edited, b.filesLine())
				}
				if c.saved != "" && held(c.saved, "saved on ") == 0 {
					t.Errorf("nothing holds the save at %s: %s", c.saved, b.filesLine())
				}
				state := b.text("SELECT state FROM files WHERE lpath = CAST(? AS BLOB)", c.edited)
				if two := c.saved == c.edited || held(c.edited, "film ") > 0; two != (state == "conflict") {
					t.Errorf("%s is %s: %s", c.edited, state, b.filesLine())
				}
				for _, act := range strings.Split(c.acts, "; ") {
					if f := strings.Fields(act); f[0] == "edit" && held(film, "edited on "+f[1]+" at "+f[2])+held(other, "edited on "+f[1]+" at "+f[2]) == 0 {
						t.Errorf("nothing holds what %q wrote: %s", act, b.filesLine())
					}
				}
				if state != "conflict" {
					b.allTakenIn()
					if n, err := b.treeOf().Lookup(t.Context(), c.edited); err != nil || n == nil || !strings.HasPrefix(b.readMedia(n.Disk, c.edited), "edited on ") {
						t.Errorf("the view shows %v at %s (%v): %s", n, c.edited, err, b.filesLine())
					}
				}
			})
		}
	}
}

func TestASaveMadeAfterAnotherThroughTheViewIsNoEditBesideIt(t *testing.T) {
	const film = "F/h.mkv"
	all := []string{"t1", "t2", "t3"}
	for _, away := range []string{"t1", "t2"} {
		t.Run(away, func(t *testing.T) {
			b := benchOnTheKernelsClock(t, "propagate", 2, map[string][]string{film: all, "F/k.mkv": all})
			b.actsOfForm(t, "save F/h.mkv t1; save F/h.mkv t2; away "+away+"; back")
			for _, id := range all {
				if got := b.readMedia(id, film); got != "saved on t2" {
					t.Errorf("%s holds %q: %s", id, got, b.filesLine())
				}
			}
			b.allTakenIn()
		})
	}
}

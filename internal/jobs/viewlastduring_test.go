package jobs

import (
	"fmt"
	"testing"
)

func lastDuringBench(t *testing.T, direct string, films map[string][]string, names ...string) *bench {
	t.Helper()
	return filmsBench(t, "settle = \"0s\"\nreplicas = 2", direct, films, names...)
}

func filmsBench(t *testing.T, defaults, direct string, films map[string][]string, names ...string) *bench {
	t.Helper()
	b := newBenchWith(t, "[defaults]\n"+defaults+"\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
	for _, id := range b.ids() {
		b.write(id, "Films/rest.mkv", "the rest of Films")
		b.write(id, "Shows/rest.mkv", "the rest of Shows")
	}
	for _, name := range names {
		for _, id := range films[name] {
			b.write(id, name, "the film "+name)
		}
	}
	b.scan(true)
	b.passesLater(3)
	b.realClock()
	pastTick()
	return b
}

func TestTheLastFileTheViewPutAtANameDuringAPassReplacesTheOneItSavedThere(t *testing.T) {
	const f, s, g = "Films/f.mkv", "Shows/s.mkv", "Shows/g.mkv"
	names := []string{f, s, g}
	everyDisk := []string{"t1", "t2", "t3"}
	for _, tc := range []struct {
		name  string
		films map[string][]string
		saves map[string]string
		again string
		left  []string
		want  string
	}{
		{"a film renamed there", map[string][]string{f: {"t1", "t2"}, s: {"t1", "t3"}, g: everyDisk}, map[string]string{s: "t2"}, "", []string{f, s}, "the film " + f},
		{"a film saved, renamed there", map[string][]string{f: {"t2", "t3"}, s: {"t1", "t2"}, g: everyDisk}, map[string]string{f: "t1", s: "t3"}, "", []string{f, s}, "a longer save of " + f},
		{"that name saved again", map[string][]string{f: {"t1", "t2"}, s: {"t1", "t3"}, g: {"t1", "t2"}}, map[string]string{s: "t2"}, "t3", []string{s}, "the last save of all"},
	} {
		for _, direct := range []string{"propagate", "restore"} {
			for _, during := range everyDisk {
				t.Run(tc.name+", "+direct+", as "+during+" is read", func(t *testing.T) {
					b := lastDuringBench(t, direct, tc.films, names...)
					for _, name := range []string{f, s} {
						if on := tc.saves[name]; on != "" {
							saveThroughView(t, b, on, name, "a longer save of "+name)
							pastTick()
							b.realClock()
						}
					}
					actThroughView(t, b, viewAct{s, g})
					pastTick()
					b.duringAPass(during, func() {
						pastTick()
						b.realClock()
						if tc.again != "" {
							saveThroughView(t, b, tc.again, g, tc.want)
						} else {
							actThroughView(t, b, viewAct{f, g})
						}
						pastTick()
					})
					settlesThroughView(t, b, tc.left...)
					b.holdsEverywhere(g, tc.want, 2)
					if got := b.text("SELECT state FROM files WHERE CAST(lpath AS TEXT) = '" + g + "'"); got != "ok" {
						t.Errorf("%s is %s: %s", g, got, b.filesLine())
					}
				})
			}
		}
	}
}

func TestAFileSavedAgainUnchangedDuringAPassKeepsItsCopies(t *testing.T) {
	const g = "Shows/g.mkv"
	everyDisk := []string{"t1", "t2", "t3"}
	for _, direct := range []string{"propagate", "restore"} {
		for _, first := range everyDisk {
			for _, again := range everyDisk {
				for _, during := range everyDisk {
					t.Run(first+", then "+again+", "+direct+", as "+during+" is read", func(t *testing.T) {
						b := lastDuringBench(t, direct, map[string][]string{g: everyDisk}, g)
						saveThroughView(t, b, first, g, "the same save")
						pastTick()
						b.duringAPass(during, func() {
							pastTick()
							saveThroughView(t, b, again, g, "the same save")
							pastTick()
						})
						restsAsTheDaemon(t, b)
						b.holdsEverywhere(g, "the same save", 2)
						if n := len(b.openViewOps()); n != 0 {
							t.Errorf("%d operations of the view no pass took in", n)
						}
						if n := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE CAST(f.lpath AS TEXT) = '" + g + "' AND c.state = 'stale'"); n != 0 {
							t.Errorf("%d copies stale: %s", n, b.filesLine())
						}
					})
				}
			}
		}
	}
}

func TestAFilmFoundAtItsNewNameAsItsOldOneIsSavedIsNoNewFile(t *testing.T) {
	const f, a, z = "Films/f.mkv", "Shows/a.mkv", "Shows/z.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, during := range []string{"t1", "t2"} {
			t.Run(direct+", as "+during+" is read", func(t *testing.T) {
				b := filmsBench(t, "settle = \"0s\"\nreplicas = 1", direct, map[string][]string{f: {"t2", "t3"}, a: {"t1", "t3"}, z: {"t2", "t3"}}, f, a, z)
				actThroughView(t, b, viewAct{f, z})
				b.passesLater(3)
				pastTick()
				b.realClock()
				actThroughView(t, b, viewAct{z, a}, viewAct{a, f})
				b.passesLater(1)
				pastTick()
				b.realClock()
				saveThroughView(t, b, "t2", a, "a new film a")
				pastTick()
				b.duringAPass(during, func() {
					pastTick()
					saveThroughView(t, b, "t2", z, "a new film z")
					pastTick()
				})
				settlesThroughView(t, b)
				b.holdsEverywhere(f, "the film "+f, 2)
				b.holdsEverywhere(a, "a new film a", 2)
				b.holdsEverywhere(z, "a new film z", 2)
			})
		}
	}
}

func TestAFilmRenamedThereAndBackThenSavedDuringAPassIsInNoConflict(t *testing.T) {
	const f, a, z = "Films/f.mkv", "Shows/a.mkv", "Shows/z.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, saved := range []string{"t2", "t3"} {
			t.Run(direct+", saved on "+saved, func(t *testing.T) {
				b := filmsBench(t, "settle = \"0s\"\nreplicas = 1", direct, map[string][]string{f: {"t1", "t2", "t3"}, a: {"t2", "t3"}}, f, a)
				saveThroughView(t, b, "t1", a, "a new film a")
				b.passesLater(1)
				pastTick()
				b.realClock()
				actThroughView(t, b, viewAct{f, z}, viewAct{z, f})
				pastTick()
				b.duringAPass("t2", func() {
					pastTick()
					saveThroughView(t, b, saved, f, "a new film f")
					pastTick()
				})
				settlesThroughView(t, b, z)
				b.holdsEverywhere(f, "a new film f", 2)
				b.holdsEverywhere(a, "a new film a", 2)
			})
		}
	}
}

func symlinkThroughView(t *testing.T, b *bench, disk, name string) {
	t.Helper()
	b.spaces = map[string][2]int64{}
	for _, id := range b.ids() {
		b.spaces[b.dirs[id]] = [2]int64{1 << 41, 1 << 39}
	}
	b.spaces[b.dirs[disk]] = [2]int64{1 << 41, 1 << 40}
	b.realClock()
	if _, err := b.gatedView().Symlink(t.Context(), name, "elsewhere", viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
}

func TestALinkRenamedThroughTheViewOverAFileJustSavedReplacesIt(t *testing.T) {
	const g, link = "Shows/g.mkv", "Films/link"
	for _, direct := range []string{"propagate", "restore"} {
		for _, saved := range []string{"t1", "t2", "t3"} {
			for _, then := range []string{"", "deleted since", "taken away directly since"} {
				t.Run("saved on "+saved+", "+direct+", "+then, func(t *testing.T) {
					b := lastDuringBench(t, direct, map[string][]string{g: {"t1", "t2", "t3"}}, g)
					saveThroughView(t, b, saved, g, "a longer save")
					pastTick()
					symlinkThroughView(t, b, "t2", link)
					actThroughView(t, b, viewAct{link, g})
					pastTick()
					b.realClock()
					switch then {
					case "deleted since":
						actThroughView(t, b, viewAct{g, ""})
						pastTick()
					case "taken away directly since":
						b.remove("t2", g)
					}
					b.passesLater(6)
					if n := len(b.openViewOps()); n != 0 {
						t.Errorf("%d operations of the view no pass took in", n)
					}
					kept := 0
					for _, id := range b.ids() {
						held := b.exists(id, "media/"+g)
						switch {
						case then == "taken away directly since" && saved != "t2":
							if b.readMedia(id, g) == "a longer save" {
								kept++
							}
						case then == "" && id == "t2":
							if !held {
								t.Errorf("the link left %s", id)
							}
						case held:
							t.Errorf("%s holds %q at %s, which a link replaced", id, b.readMedia(id, g), g)
						}
					}
					if then == "taken away directly since" && saved != "t2" && kept == 0 {
						t.Errorf("no disk holds the save any more, and nothing replaces it: %s", b.filesLine())
					}
				})
			}
		}
	}
}

func createThroughView(t *testing.T, b *bench, disk, name, text string) {
	t.Helper()
	b.spaces = map[string][2]int64{}
	for _, id := range b.ids() {
		b.spaces[b.dirs[id]] = [2]int64{1 << 41, 1 << 39}
	}
	b.spaces[b.dirs[disk]] = [2]int64{1 << 41, 1 << 40}
	b.realClock()
	f, _, err := b.gatedView().Create(t.Context(), name, 0o644, viewer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte(text), 0); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	pastTick()
}

func TestAFilmRenamedThroughTheViewOverAFileItMadeIsNoVersionItReplaced(t *testing.T) {
	const f, h, g = "Films/first.mkv", "Shows/h.mkv", "Shows/g.mkv"
	films := map[string][]string{f: {"t1", "t2"}, h: {"t2", "t3"}, g: {"t1", "t2", "t3"}}
	for _, during := range []string{"", "t1", "t2", "t3"} {
		t.Run("the last rename as "+during+" is read", func(t *testing.T) {
			b := lastDuringBench(t, "propagate", films, f, h, g)
			actThroughView(t, b, viewAct{g, ""})
			pastTick()
			createThroughView(t, b, "t1", g, "a file made there")
			actThroughView(t, b, viewAct{h, g})
			last := func() {
				pastTick()
				b.realClock()
				actThroughView(t, b, viewAct{f, g})
				pastTick()
			}
			if during == "" {
				last()
			} else {
				b.duringAPass(during, last)
			}
			settlesThroughView(t, b, f, h)
			b.holdsEverywhere(g, "the film "+f, 2)
			if n := b.count("SELECT count(*) FROM trash WHERE CAST(lpath AS TEXT) = ? AND size = ?", g, len("the film "+f)); n != 0 {
				t.Errorf("the film renamed last is in the trash %d times", n)
			}
		})
	}
}

func TestAFileSavedThroughTheViewDuringAPassIsNoCopyOfTheOneBefore(t *testing.T) {
	const h, g = "Shows/h.mkv", "Shows/g.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, during := range []string{"t1", "t2"} {
			t.Run(direct+", as "+during+" is read", func(t *testing.T) {
				b := lastDuringBench(t, direct, map[string][]string{h: {"t1", "t2"}}, h)
				saveThroughView(t, b, "t2", g, "save 1")
				saveThroughView(t, b, "t2", h, "save 2")
				actThroughView(t, b, viewAct{h, g})
				b.duringAPass(during, func() {
					pastTick()
					saveThroughView(t, b, "t3", g, "save 3")
				})
				settlesThroughView(t, b, h)
				b.holdsEverywhere(g, "save 3", 2)
			})
		}
	}
}

func TestALinkRenamedThroughTheViewOverACopyMadeStaleReplacesTheFile(t *testing.T) {
	const g, link = "Shows/g.mkv", "Films/link"
	for _, during := range []string{"t1", "t2", "t3"} {
		t.Run("as "+during+" is read", func(t *testing.T) {
			b := lastDuringBench(t, "propagate", map[string][]string{g: {"t1", "t2", "t3"}}, g)
			saveThroughView(t, b, "t3", g, "a longer save")
			symlinkThroughView(t, b, "t1", link)
			b.duringAPass(during, func() {
				pastTick()
				b.realClock()
				actThroughView(t, b, viewAct{link, g})
				pastTick()
			})
			b.passesLater(6)
			if n := len(b.openViewOps()); n != 0 {
				t.Errorf("%d operations of the view no pass took in", n)
			}
			for _, id := range b.ids() {
				if held := b.exists(id, "media/"+g); held != (id == "t1") {
					t.Errorf("%s holds something at %s: %t", id, g, held)
				}
			}
		})
	}
}

func TestAFilmOverwrittenByOneWhoseNameTheViewTouchedSinceWaitsForIt(t *testing.T) {
	const f, g, other = "Films/f.mkv", "Shows/g.mkv", "Shows/other.mkv"
	for _, during := range []string{"t1", "t2", "t3"} {
		t.Run("as "+during+" is read", func(t *testing.T) {
			b := filmsBench(t, "replicas = 1", "propagate", map[string][]string{f: {"t1", "t2", "t3"}, g: {"t1", "t2", "t3"}, other: {"t1", "t2", "t3"}}, f, g, other)
			actThroughView(t, b, viewAct{f, g})
			pastTick()
			symlinkThroughView(t, b, "t1", f)
			saveThroughView(t, b, "t3", other, "a longer save")
			pastTick()
			b.realClock()
			actThroughView(t, b, viewAct{f, other})
			b.duringAPass(during, func() {
				pastTick()
				symlinkThroughView(t, b, "t1", f)
			})
			b.passesLater(6)
			if n := len(b.openViewOps()); n != 0 {
				t.Errorf("%d operations of the view no pass took in", n)
			}
			b.holdsEverywhere(g, "the film "+f, 2)
			for _, id := range b.ids() {
				if held := b.exists(id, "media/"+f); held != (id == "t1") {
					t.Errorf("%s holds something at %s: %t", id, f, held)
				}
			}
		})
	}
}

func TestAnOldCopyIsNotSentOnToANameASaveOfItsFilmTook(t *testing.T) {
	const f, g = "Films/f.mkv", "Shows/g.mkv"
	for _, first := range []string{"t1", "t3"} {
		t.Run("saved again on "+first+" first", func(t *testing.T) {
			b := filmsBench(t, "replicas = 1", "propagate", map[string][]string{f: {"t1", "t2"}, g: {"t2", "t3"}}, f, g)
			saveThroughView(t, b, "t1", f, "a longer save")
			pastTick()
			b.realClock()
			actThroughView(t, b, viewAct{f, g})
			pastTick()
			createThroughView(t, b, first, f, "a file made there")
			saveThroughView(t, b, "t2", f, "the last save of all")
			settlesThroughView(t, b)
			b.holdsEverywhere(g, "a longer save", 2)
			b.holdsEverywhere(f, "the last save of all", 2)
			if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
				t.Errorf("%d files in conflict: %s", n, b.filesLine())
			}
		})
	}
}

func TestASavedFilmRenamedThroughTheViewIsFollowedWhereALinkTookItsName(t *testing.T) {
	const f, g = "Films/f.mkv", "Shows/g.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		t.Run(direct, func(t *testing.T) {
			b := filmsBench(t, "replicas = 1", direct, map[string][]string{f: {"t1", "t3"}}, f)
			saveThroughView(t, b, "t2", f, "a longer save")
			pastTick()
			b.pass()
			b.realClock()
			actThroughView(t, b, viewAct{f, g})
			pastTick()
			symlinkThroughView(t, b, "t2", f)
			b.passesLater(6)
			if n := len(b.openViewOps()); n != 0 {
				t.Errorf("%d operations of the view no pass took in", n)
			}
			held := 0
			for _, id := range b.ids() {
				if got := b.readMedia(id, g); got == "a longer save" {
					held++
				} else if got != "absent" {
					t.Errorf("%s holds %q at %s", id, got, g)
				}
				if at := b.exists(id, "media/"+f); at != (id == "t2") {
					t.Errorf("%s holds something at %s: %t", id, f, at)
				}
			}
			if held != 2 {
				t.Errorf("%d disks hold the save at %s, not 2", held, g)
			}
		})
	}
}

func TestTheLastSaveAfterTwoNamesAreExchangedReplacesNoOtherFilm(t *testing.T) {
	const f, g, aside = "Films/f.mkv", "Shows/g.mkv", "Shows/aside.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, saved := range []string{"t1", "t2", "t3"} {
			t.Run(direct+", saved on "+saved+" last", func(t *testing.T) {
				b := lastDuringBench(t, direct, map[string][]string{f: {"t1", "t2"}, g: {"t1", "t2", "t3"}}, f, g)
				saveThroughView(t, b, "t1", f, "a longer save")
				for _, act := range []viewAct{{f, aside}, {g, f}, {aside, g}} {
					pastTick()
					b.realClock()
					actThroughView(t, b, act)
				}
				pastTick()
				saveThroughView(t, b, saved, g, "the last save of all")
				settlesThroughView(t, b, aside)
				b.holdsEverywhere(f, "the film "+g, 2)
				b.holdsEverywhere(g, "the last save of all", 2)
			})
		}
	}
}

func TestAFileRenamedThroughTheViewOverACopySentOnKeepsItsNewName(t *testing.T) {
	const f, z, g = "Films/f.mkv", "Shows/z.mkv", "Shows/g.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, during := range []string{"", "t1", "t3"} {
			t.Run(direct+", as "+during+" is read", func(t *testing.T) {
				b := lastDuringBench(t, direct, map[string][]string{f: {"t1", "t3"}, z: {"t1", "t3"}}, f, z)
				actThroughView(t, b, viewAct{z, g})
				pastTick()
				b.realClock()
				actThroughView(t, b, viewAct{f, z})
				pastTick()
				saveThroughView(t, b, "t3", z, "a longer save")
				last := func() {
					pastTick()
					b.realClock()
					actThroughView(t, b, viewAct{z, g})
					pastTick()
				}
				if during == "" {
					b.pass()
					last()
				} else {
					b.duringAPass(during, last)
				}
				settlesThroughView(t, b, f, z)
				b.holdsEverywhere(g, "a longer save", 2)
			})
		}
	}
}

func TestAFileMadeWhereAFilmSavedTwiceWasRenamedAwayIsAnotherFile(t *testing.T) {
	const f, g = "Films/f.mkv", "Shows/g.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, passes := range []int{0, 1, 3} {
			t.Run(fmt.Sprintf("%s, %d passes after the rename", direct, passes), func(t *testing.T) {
				b := filmsBench(t, "replicas = 1", direct, map[string][]string{f: {"t1", "t2"}}, f)
				saveThroughView(t, b, "t2", f, "a longer save")
				pastTick()
				saveThroughView(t, b, "t3", f, "the last save of all")
				b.passesLater(1)
				actThroughView(t, b, viewAct{f, g})
				pastTick()
				b.passesLater(passes)
				createThroughView(t, b, "t2", f, "a file made there")
				settlesThroughView(t, b)
				b.holdsEverywhere(g, "the last save of all", 2)
				b.holdsEverywhere(f, "a file made there", 2)
				if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
					t.Errorf("%d files in conflict: %s", n, b.filesLine())
				}
			})
		}
	}
}

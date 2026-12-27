package jobs

import (
	"path/filepath"
	"testing"
)

func (b *bench) onceMoved(disk, call, name, point string, act func()) (acted *bool) {
	b.t.Helper()
	moved, done := false, new(bool)
	once := func() {
		if *done {
			return
		}
		*done = true
		fail, at := b.fail, b.at
		b.fail, b.at = nil, nil
		pastTick()
		act()
		pastTick()
		b.fail, b.at = fail, at
	}
	b.fail = map[string]func(call, name string) error{b.dirs[disk]: func(made, at string) error {
		if point == "" && moved {
			once()
		}
		moved = moved || made == call && (name == "" || at == filepath.Base(name))
		return nil
	}}
	b.at = map[string]func(){}
	var reached func()
	reached = func() {
		if moved {
			once()
		} else {
			b.at[point] = reached
		}
	}
	b.at[point] = reached
	return done
}

func TestAFileSavedWhileItsCopyIsRenamedIsItsNewVersion(t *testing.T) {
	const f, g = "Films/f.mkv", "Shows/g.mkv"
	everyDisk := []string{"t1", "t2", "t3"}
	for _, direct := range []bool{false, true} {
		for _, old := range []bool{false, true} {
			for _, point := range []string{"", "moved", "target-synced", "source-synced"} {
				name := "at " + point + ", through the view"
				if direct {
					name = "at " + point + ", directly"
				}
				if old {
					name += ", its old name saved before"
				}
				t.Run(name, func(t *testing.T) {
					b := filmsBench(t, "settle = \"0s\"\nreplicas = 1", "propagate", map[string][]string{f: everyDisk}, f)
					actThroughView(t, b, viewAct{f, g})
					pastTick()
					b.pass()
					if old {
						b.realClock()
						saveThroughView(t, b, "t1", f, "a file saved at the old name")
						pastTick()
					}
					acted := b.onceMoved("t3", "rename", g, point, func() {
						if direct {
							b.write("t3", "new.save", "a longer save")
							b.rename("t3", "new.save", g)
							return
						}
						saveThroughView(t, b, "t3", g, "a longer save")
					})
					b.now += settleNS + 60_000_000_000
					b.pass()
					b.fail, b.at = nil, nil
					if !*acted {
						t.Fatalf("no rename on t3 reached %q", point)
					}
					settlesThroughView(t, b)
					b.holdsEverywhere(g, "a longer save", 2)
					if old {
						b.holdsEverywhere(f, "a file saved at the old name", 2)
					}
					if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
						t.Errorf("%d files in conflict: %s", n, b.filesLine())
					}
				})
			}
		}
	}
}

func TestAFileSavedWhileTwoNamesAreExchangedStaysAtItsName(t *testing.T) {
	const f, g, h = "Films/f.mkv", "Shows/g.mkv", "Shows/h.mkv"
	everyDisk := []string{"t1", "t2", "t3"}
	for _, saved := range []string{f, g} {
		for _, point := range []string{"", "moved", "target-synced", "source-synced"} {
			t.Run(saved+", at "+point, func(t *testing.T) {
				b := filmsBench(t, "settle = \"0s\"\nreplicas = 1", "propagate", map[string][]string{f: everyDisk, g: everyDisk}, f, g)
				for _, act := range []viewAct{{f, h}, {g, f}, {h, g}} {
					actThroughView(t, b, act)
					pastTick()
				}
				acted := b.onceMoved("t3", "exchange", "", point, func() { saveThroughView(t, b, "t3", saved, "a longer save") })
				for range 3 {
					b.now += settleNS + 60_000_000_000
					b.pass()
				}
				b.fail, b.at = nil, nil
				if !*acted {
					t.Fatalf("no exchange on t3 reached %q", point)
				}
				settlesThroughView(t, b)
				b.holdsEverywhere(saved, "a longer save", 2)
				other, text := g, "the film "+f
				if saved == g {
					other, text = f, "the film "+g
				}
				b.holdsEverywhere(other, text, 2)
				if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
					t.Errorf("%d files in conflict: %s", n, b.filesLine())
				}
			})
		}
	}
}

func TestALateCopySentOnDuringAPassIsNoNewFile(t *testing.T) {
	const f, g, h = "Films/f.mkv", "Shows/g.mkv", "Shows/h.mkv"
	everyDisk := []string{"t1", "t2", "t3"}
	for _, during := range everyDisk {
		t.Run("as "+during+" is read", func(t *testing.T) {
			b := filmsBench(t, "settle = \"0s\"\nreplicas = 1", "propagate", map[string][]string{f: everyDisk, h: everyDisk}, f, h)
			actThroughView(t, b, viewAct{f, g})
			pastTick()
			actThroughView(t, b, viewAct{h, f})
			pastTick()
			b.pass()
			b.duringAPass(during, func() {
				pastTick()
				b.realClock()
				saveThroughView(t, b, "t3", f, "a longer save")
				pastTick()
			})
			settlesThroughView(t, b, h)
			b.holdsEverywhere(f, "a longer save", 2)
			b.holdsEverywhere(g, "the film "+f, 2)
			if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
				t.Errorf("%d files in conflict: %s", n, b.filesLine())
			}
		})
	}
}

func TestALateCopyOfAFilmSavedSinceIsNotSentOn(t *testing.T) {
	const f, z, g = "Films/f.mkv", "Shows/z.mkv", "Shows/g.mkv"
	b := filmsBench(t, "settle = \"0s\"\nreplicas = 1", "propagate", map[string][]string{f: {"t1", "t2"}, z: {"t1", "t3"}}, f, z)
	actThroughView(t, b, viewAct{z, f})
	pastTick()
	saveThroughView(t, b, "t2", f, "a longer save")
	pastTick()
	b.realClock()
	actThroughView(t, b, viewAct{f, g})
	pastTick()
	saveThroughView(t, b, "t3", f, "a file made there")
	pastTick()
	saveThroughView(t, b, "t1", f, "the last save of all")
	settlesThroughView(t, b, z)
	b.holdsEverywhere(g, "a longer save", 2)
	b.holdsEverywhere(f, "the last save of all", 2)
	if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
		t.Errorf("%d files in conflict: %s", n, b.filesLine())
	}
}

func TestACopySentOnToANameAnotherFileHoldsIsRenamedOnceItIsFree(t *testing.T) {
	const f, g = "Films/f.mkv", "Shows/g.mkv"
	b := filmsBench(t, "settle = \"0s\"\nreplicas = 1", "propagate", map[string][]string{f: {"t1", "t2", "t3"}}, f)
	saveThroughView(t, b, "t1", f, "a longer save")
	pastTick()
	b.realClock()
	actThroughView(t, b, viewAct{f, g})
	pastTick()
	createThroughView(t, b, "t1", f, "a file made there")
	saveThroughView(t, b, "t2", g, "the save after it")
	saveThroughView(t, b, "t3", f, "the last save of all")
	settlesThroughView(t, b)
	b.holdsEverywhere(g, "the save after it", 2)
	b.holdsEverywhere(f, "the last save of all", 2)
}

func TestACopyAtollMadeWhereTheViewHadMadeAFileStays(t *testing.T) {
	const f, g, h = "Films/f.mkv", "Shows/g.mkv", "Shows/h.mkv"
	b := filmsBench(t, "settle = \"0s\"\nreplicas = 2", "propagate", map[string][]string{f: {"t1", "t2", "t3"}, h: {"t2", "t3"}}, f, h)
	actThroughView(t, b, viewAct{h, g})
	pastTick()
	createThroughView(t, b, "t2", h, "a file made there")
	b.pass()
	pastTick()
	b.realClock()
	saveThroughView(t, b, "t3", g, "a longer save")
	pastTick()
	b.realClock()
	actThroughView(t, b, viewAct{g, h})
	pastTick()
	b.pass()
	b.realClock()
	actThroughView(t, b, viewAct{f, g})
	pastTick()
	saveThroughView(t, b, "t1", g, "the last save of all")
	settlesThroughView(t, b, f)
	b.holdsEverywhere(h, "a longer save", 3)
	b.holdsEverywhere(g, "the last save of all", 3)
	if n := b.count("SELECT count(*) FROM trash WHERE disk_id = 't2' AND CAST(lpath AS TEXT) = '" + h + "'"); n > 1 {
		t.Errorf("%d copies of %s in the trash of t2, want the file made there alone", n, h)
	}
}

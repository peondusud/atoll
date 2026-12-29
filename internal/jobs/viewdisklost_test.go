package jobs

import (
	"fmt"
	"testing"
)

func TestWhatTheViewDidIsCarriedOutOnceADiskIsLost(t *testing.T) {
	const saved, again = "saved through the view", "saved again through the view"
	all := []string{"t1", "t2", "t3"}
	for _, tc := range []struct {
		name, disk string
		replicas   int
		want       map[string]string
		acts       func(t *testing.T, b *bench)
	}{
		{"deleted, another renamed there, a third disk lost", "t2", 0, map[string]string{"B/g.mkv": "absent", "B/h.mkv": "film A/g.mkv"}, func(t *testing.T, b *bench) {
			renamedInView(t, b, "A", "B")
			unlinkedInView(t, b, "B/h.mkv")
			renamedInView(t, b, "B/g.mkv", "B/h.mkv")
		}},
		{"saved, renamed over another, saved again on the disk lost", "t2", 1, map[string]string{"B/g.mkv": "absent", "B/h.mkv": saved}, func(t *testing.T, b *bench) {
			renamedInView(t, b, "A", "B")
			saveThroughView(t, b, "t1", "B/g.mkv", saved)
			renamedInView(t, b, "B/g.mkv", "B/h.mkv")
			saveThroughView(t, b, "t2", "B/h.mkv", again)
		}},
		{"renamed over another, saved, renamed back", "t1", 1, map[string]string{"B/g.mkv": "absent", "B/h.mkv": "film A/h.mkv"}, func(t *testing.T, b *bench) {
			renamedInView(t, b, "A", "B")
			renamedInView(t, b, "B/h.mkv", "B/g.mkv")
			saveThroughView(t, b, "t1", "B/g.mkv", saved)
			renamedInView(t, b, "B/g.mkv", "B/h.mkv")
		}},
		{"deleted, another renamed there and back", "t1", 0, map[string]string{"B/g.mkv": "film A/g.mkv", "B/h.mkv": "absent"}, func(t *testing.T, b *bench) {
			renamedInView(t, b, "A", "B")
			unlinkedInView(t, b, "B/h.mkv")
			renamedInView(t, b, "B/g.mkv", "B/h.mkv")
			renamedInView(t, b, "B/h.mkv", "B/g.mkv")
		}},
		{"saved, renamed, saved again on another disk", "t1", 2, map[string]string{"A/g.mkv": "absent", "A/x.mkv": again}, func(t *testing.T, b *bench) {
			saveThroughView(t, b, "t1", "A/g.mkv", saved)
			renamedInView(t, b, "A/g.mkv", "A/x.mkv")
			saveThroughView(t, b, "t2", "A/x.mkv", again)
		}},
		{"saved, saved again on the disk lost, renamed over another", "t2", 2, map[string]string{"B/g.mkv": saved, "B/h.mkv": "film A/h.mkv"}, func(t *testing.T, b *bench) {
			renamedInView(t, b, "A", "B")
			saveThroughView(t, b, "t1", "B/g.mkv", saved)
			saveThroughView(t, b, "t2", "B/g.mkv", again)
			renamedInView(t, b, "B/g.mkv", "B/h.mkv")
		}},
		{"saved, saved again on the first disk, renamed over another", "t1", 2, map[string]string{"B/g.mkv": saved, "B/h.mkv": "film A/h.mkv"}, func(t *testing.T, b *bench) {
			renamedInView(t, b, "A", "B")
			saveThroughView(t, b, "t2", "B/g.mkv", saved)
			saveThroughView(t, b, "t1", "B/g.mkv", again)
			renamedInView(t, b, "B/g.mkv", "B/h.mkv")
		}},
		{"saved, renamed over another and back", "t1", 0, map[string]string{"B/g.mkv": "film A/g.mkv", "B/h.mkv": "film A/h.mkv"}, func(t *testing.T, b *bench) {
			renamedInView(t, b, "A", "B")
			saveThroughView(t, b, "t1", "B/g.mkv", saved)
			renamedInView(t, b, "B/g.mkv", "B/h.mkv")
			renamedInView(t, b, "B/h.mkv", "B/g.mkv")
		}},
		{"renamed, saved there on the disk lost, its old name saved since", "t3", 2, map[string]string{"A/g.mkv": again, "A/x.mkv": "film A/g.mkv"}, func(t *testing.T, b *bench) {
			renamedInView(t, b, "A/g.mkv", "A/x.mkv")
			saveThroughView(t, b, "t3", "A/x.mkv", saved)
			saveThroughView(t, b, "t1", "A/g.mkv", again)
		}},
	} {
		for _, state := range []string{"failed", "retired"} {
			for _, away := range []bool{true, false} {
				name := tc.name + ", " + state
				if away {
					name += " after passes with it away"
				}
				t.Run(name, func(t *testing.T) {
					b := benchOnTheKernelsClock(t, "propagate", tc.replicas, map[string][]string{"A/g.mkv": all, "A/h.mkv": all})
					tc.acts(t, b)
					if away {
						b.gone = map[string]bool{b.dirs[tc.disk]: true}
						b.passesLater(2)
					}
					b.neverReadAgain(state, tc.disk)
					b.passesLater(6)
					for _, id := range all {
						for file, want := range tc.want {
							if got := b.readMedia(id, file); id != tc.disk && got != want {
								t.Errorf("%s holds %q at %s, want %q", id, got, file, want)
							}
						}
					}
					b.settledView()
				})
			}
		}
	}
}

func TestAFilmRenamedOverAnotherIsNoConflictOnceTheLastSaveThereIsLost(t *testing.T) {
	const saved, again = "saved through the view", "saved again through the view"
	for _, state := range []string{"failed", "retired"} {
		t.Run(state, func(t *testing.T) {
			b := benchOnTheKernelsClock(t, "propagate", 0, map[string][]string{"A/g.mkv": {"t1", "t2", "t3"}, "A/h.mkv": {"t2", "t3"}})
			saveThroughView(t, b, "t3", "A/g.mkv", saved)
			renamedInView(t, b, "A/g.mkv", "A/h.mkv")
			saveThroughView(t, b, "t3", "A/g.mkv", again)
			saveThroughView(t, b, "t1", "A/h.mkv", saved)
			b.neverReadAgain(state, "t1")
			b.passesLater(6)
			for file, want := range map[string]string{"A/g.mkv": again, "A/h.mkv": "film A/g.mkv"} {
				held := 0
				for _, id := range []string{"t2", "t3"} {
					switch got := b.readMedia(id, file); got {
					case want:
						held++
					case "absent":
					default:
						t.Errorf("%s holds %q at %s, want %q", id, got, file, want)
					}
				}
				if held == 0 {
					t.Errorf("no copy of %q at %s", want, file)
				}
			}
			b.settledView()
		})
	}
}

func TestAFilmSavedThenReplacedByAnotherStaysDeletedOnceTheirDiskIsLost(t *testing.T) {
	all := []string{"t1", "t2", "t3"}
	for _, back := range []bool{false, true} {
		for _, state := range []string{"failed", "retired"} {
			t.Run(fmt.Sprintf("%s, renamed back %v", state, back), func(t *testing.T) {
				b := benchOnTheKernelsClock(t, "restore", 2, map[string][]string{"A/g.mkv": all, "A/h.mkv": all})
				saveThroughView(t, b, "t1", "A/g.mkv", "saved through the view")
				renamedInView(t, b, "A/g.mkv", "A/k.mkv")
				renamedInView(t, b, "A/h.mkv", "A/k.mkv")
				want := map[string]string{"A/g.mkv": "absent", "A/h.mkv": "absent", "A/k.mkv": "film A/h.mkv"}
				if back {
					renamedInView(t, b, "A/k.mkv", "A/g.mkv")
					want = map[string]string{"A/g.mkv": "film A/h.mkv", "A/h.mkv": "absent", "A/k.mkv": "absent"}
				}
				b.neverReadAgain(state, "t1")
				b.passesLater(6)
				for _, id := range []string{"t2", "t3"} {
					for file, text := range want {
						if got := b.readMedia(id, file); got != text {
							t.Errorf("%s holds %q at %s, want %q", id, got, file, text)
						}
					}
				}
				b.settledView()
			})
		}
	}
}

func TestARenameBackThroughTheViewIsNoConflictOnceItsDiskIsBack(t *testing.T) {
	const saved = "saved through the view"
	all := []string{"t1", "t2", "t3"}
	b := benchOnTheKernelsClock(t, "propagate", 2, map[string][]string{"A/g.mkv": all, "A/h.mkv": all})
	renamedInView(t, b, "A", "B")
	renamedInView(t, b, "B/h.mkv", "B/g.mkv")
	saveThroughView(t, b, "t1", "B/g.mkv", saved)
	renamedInView(t, b, "B/g.mkv", "B/h.mkv")
	b.gone = map[string]bool{b.dirs["t1"]: true}
	b.passesLater(3)
	b.gone = map[string]bool{}
	b.passesLater(6)
	for _, id := range all {
		if got := b.readMedia(id, "B/h.mkv"); got != saved {
			t.Errorf("%s holds %q at B/h.mkv, want %q", id, got, saved)
		}
		if got := b.readMedia(id, "B/g.mkv"); got != "absent" {
			t.Errorf("%s holds %q at B/g.mkv, want nothing", id, got)
		}
	}
	b.settledView()
}

func TestTheNamesAreRightOnceTheDiskOfTheLastOfSeveralActsIsLost(t *testing.T) {
	const saved, again = "saved through the view", "saved again through the view"
	all := []string{"t1", "t2", "t3"}
	for _, tc := range []struct {
		name, direct, disk string
		replicas           int
		films              map[string][]string
		want               map[string]string
		acts               func(t *testing.T, b *bench)
	}{
		{"a film renamed over another and brought back, its place saved between, one more save there", "restore", "t2", 1,
			map[string][]string{"A/g.mkv": all, "A/h.mkv": all, "A/k.mkv": all}, map[string]string{"A/g.mkv": "film A/g.mkv", "A/h.mkv": "absent", "A/k.mkv": "absent"},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A/g.mkv", "A/k.mkv")
				renamedInView(t, b, "A/h.mkv", "A/g.mkv")
				saveThroughView(t, b, "t2", "A/g.mkv", saved)
				saveThroughView(t, b, "t1", "A/g.mkv", again)
				renamedInView(t, b, "A/k.mkv", "A/h.mkv")
				renamedInView(t, b, "A/h.mkv", "A/g.mkv")
			}},
		{"a film saved where another was renamed from, replaced by that one", "propagate", "t2", 1,
			map[string][]string{"A/g.mkv": all, "A/h.mkv": all, "A/k.mkv": all}, map[string]string{"A/g.mkv": "film A/g.mkv", "A/h.mkv": "absent", "A/k.mkv": "absent"},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A/g.mkv", "A/k.mkv")
				renamedInView(t, b, "A/h.mkv", "A/g.mkv")
				saveThroughView(t, b, "t2", "A/g.mkv", saved)
				renamedInView(t, b, "A/k.mkv", "A/g.mkv")
			}},
		{"a save renamed over two films and back, saved again on the disk lost", "restore", "t1", 0,
			map[string][]string{"A/g.mkv": {"t1", "t3"}, "A/h.mkv": all}, map[string]string{"A/g.mkv": "film A/g.mkv", "A/h.mkv": "absent", "A/k.mkv": "absent", "A/x.mkv": "absent"},
			func(t *testing.T, b *bench) {
				saveThroughView(t, b, "t2", "A/g.mkv", saved)
				renamedInView(t, b, "A/h.mkv", "A/k.mkv")
				renamedInView(t, b, "A/g.mkv", "A/k.mkv")
				renamedInView(t, b, "A/k.mkv", "A/x.mkv")
				renamedInView(t, b, "A/x.mkv", "A/g.mkv")
				saveThroughView(t, b, "t1", "A/g.mkv", again)
			}},
		{"a save renamed over two films, then away, saved there on the disk lost", "propagate", "t1", 0,
			map[string][]string{"A/g.mkv": {"t1", "t3"}, "A/h.mkv": all, "A/k.mkv": all}, map[string]string{"A/g.mkv": "film A/g.mkv", "A/h.mkv": "absent", "A/k.mkv": "absent", "A/x.mkv": "absent"},
			func(t *testing.T, b *bench) {
				saveThroughView(t, b, "t2", "A/g.mkv", saved)
				renamedInView(t, b, "A/h.mkv", "A/k.mkv")
				renamedInView(t, b, "A/g.mkv", "A/k.mkv")
				renamedInView(t, b, "A/k.mkv", "A/x.mkv")
				saveThroughView(t, b, "t1", "A/x.mkv", again)
			}},
		{"a film renamed twice and back over what was saved there since", "propagate", "t1", 2,
			map[string][]string{"A/g.mkv": {"t1", "t3"}, "A/k.mkv": all}, map[string]string{"A/g.mkv": "absent", "A/h.mkv": "film A/g.mkv", "A/k.mkv": "absent"},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A/g.mkv", "A/h.mkv")
				renamedInView(t, b, "A/h.mkv", "A/k.mkv")
				saveThroughView(t, b, "t2", "A/h.mkv", saved)
				renamedInView(t, b, "A/k.mkv", "A/h.mkv")
			}},
		{"a save renamed over another film, then away, a third film renamed there", "propagate", "t1", 0,
			map[string][]string{"A/g.mkv": {"t1", "t2"}, "A/h.mkv": {"t1", "t2"}, "A/k.mkv": all},
			map[string]string{"A/g.mkv": "absent", "A/h.mkv": "film A/h.mkv", "A/k.mkv": "film A/g.mkv", "A/x.mkv": "film A/k.mkv"},
			func(t *testing.T, b *bench) {
				saveThroughView(t, b, "t1", "A/h.mkv", saved)
				renamedInView(t, b, "A/h.mkv", "A/k.mkv")
				renamedInView(t, b, "A/k.mkv", "A/x.mkv")
				renamedInView(t, b, "A/g.mkv", "A/k.mkv")
			}},
		{"a film saved on each disk, renamed over another, its old name saved anew", "propagate", "t2", 1,
			map[string][]string{"A/g.mkv": {"t2", "t3"}, "A/h.mkv": {"t1", "t3"}}, map[string]string{"A/g.mkv": "a new film saved there", "A/h.mkv": "film A/h.mkv"},
			func(t *testing.T, b *bench) {
				saveThroughView(t, b, "t1", "A/g.mkv", saved)
				saveThroughView(t, b, "t3", "A/g.mkv", again)
				saveThroughView(t, b, "t2", "A/g.mkv", "saved a third time")
				renamedInView(t, b, "A/g.mkv", "A/h.mkv")
				saveThroughView(t, b, "t3", "A/g.mkv", "a new film saved there")
			}},
		{"a film saved on each disk, renamed, its old name saved anew", "restore", "t2", 1,
			map[string][]string{"A/g.mkv": {"t2", "t3"}}, map[string]string{"A/g.mkv": "a new film saved there"},
			func(t *testing.T, b *bench) {
				saveThroughView(t, b, "t1", "A/g.mkv", saved)
				saveThroughView(t, b, "t3", "A/g.mkv", again)
				saveThroughView(t, b, "t2", "A/g.mkv", "saved a third time")
				renamedInView(t, b, "A/g.mkv", "A/x.mkv")
				saveThroughView(t, b, "t3", "A/g.mkv", "a new film saved there")
			}},
		{"a film renamed, saved on a disk with no copy, renamed back, deleted", "restore", "t1", 0,
			map[string][]string{"A/g.mkv": {"t1", "t3"}}, map[string]string{"A/g.mkv": "absent", "A/h.mkv": "absent"},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A/g.mkv", "A/h.mkv")
				saveThroughView(t, b, "t2", "A/h.mkv", saved)
				renamedInView(t, b, "A/h.mkv", "A/g.mkv")
				unlinkedInView(t, b, "A/g.mkv")
			}},
		{"a folder renamed, a film in it saved on a disk with no copy, then deleted", "propagate", "t1", 0,
			map[string][]string{"A/g.mkv": {"t1", "t3"}}, map[string]string{"A/g.mkv": "absent", "B/g.mkv": "absent"},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A", "B")
				saveThroughView(t, b, "t2", "B/g.mkv", saved)
				unlinkedInView(t, b, "B/g.mkv")
			}},
		{"a folder renamed, a film taken out of it, saved on another disk, renamed again, deleted", "propagate", "t1", 1,
			map[string][]string{"A/g.mkv": all, "F/k.mkv": all}, map[string]string{"A/g.mkv": "absent", "C/g.mkv": "absent", "F/k.mkv": "film F/k.mkv", "F/x.mkv": "absent", "F/h.mkv": "absent"},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A", "C")
				renamedInView(t, b, "C/g.mkv", "F/x.mkv")
				saveThroughView(t, b, "t2", "F/x.mkv", saved)
				renamedInView(t, b, "F/x.mkv", "F/h.mkv")
				unlinkedInView(t, b, "F/h.mkv")
			}},
		{"a folder renamed, a film in it renamed over another, saved on another disk, renamed again, deleted", "restore", "t1", 1,
			map[string][]string{"A/g.mkv": all, "F/k.mkv": all}, map[string]string{"A/g.mkv": "absent", "C/g.mkv": "absent", "F/k.mkv": "absent", "F/h.mkv": "absent"},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A", "C")
				renamedInView(t, b, "C/g.mkv", "F/k.mkv")
				saveThroughView(t, b, "t2", "F/k.mkv", saved)
				renamedInView(t, b, "F/k.mkv", "F/h.mkv")
				unlinkedInView(t, b, "F/h.mkv")
			}},
		{"a save in a folder renamed, renamed over another film there, a pass between", "restore", "t1", 1,
			map[string][]string{"A/g.mkv": all, "A/h.mkv": {"t1", "t3"}}, map[string]string{"A/g.mkv": "absent", "A/h.mkv": "absent", "B/g.mkv": "absent", "B/h.mkv": "film A/g.mkv"},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A", "B")
				saveThroughView(t, b, "t1", "B/g.mkv", saved)
				renamedInView(t, b, "B/g.mkv", "B/h.mkv")
				b.passesLater(2)
			}},
		{"a save in a folder renamed, renamed again, another film there renamed over it", "propagate", "t2", 1,
			map[string][]string{"A/g.mkv": {"t2", "t3"}, "A/h.mkv": {"t2", "t3"}}, map[string]string{"A/g.mkv": "absent", "A/h.mkv": "absent", "B/g.mkv": "absent", "B/h.mkv": "absent", "B/x.mkv": "film A/h.mkv"},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A", "B")
				saveThroughView(t, b, "t1", "B/g.mkv", saved)
				renamedInView(t, b, "B/g.mkv", "B/x.mkv")
				renamedInView(t, b, "B/h.mkv", "B/x.mkv")
			}},
		{"a film in a folder renamed, renamed over another, then again", "restore", "t1", 1,
			map[string][]string{"A/g.mkv": {"t1", "t3"}, "F/k.mkv": all}, map[string]string{"A/g.mkv": "absent", "B/g.mkv": "absent", "F/k.mkv": "absent", "F/h.mkv": "film A/g.mkv"},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A", "B")
				renamedInView(t, b, "B/g.mkv", "F/k.mkv")
				renamedInView(t, b, "F/k.mkv", "F/h.mkv")
			}},
		{"a film saved twice, the last save renamed over another, back, and there again", "propagate", "t1", 2,
			map[string][]string{"A/g.mkv": {"t1", "t3"}, "A/k.mkv": all}, map[string]string{"A/g.mkv": saved, "A/k.mkv": "film A/k.mkv"},
			func(t *testing.T, b *bench) {
				saveThroughView(t, b, "t2", "A/g.mkv", saved)
				saveThroughView(t, b, "t1", "A/g.mkv", again)
				renamedInView(t, b, "A/g.mkv", "A/k.mkv")
				renamedInView(t, b, "A/k.mkv", "A/g.mkv")
				renamedInView(t, b, "A/g.mkv", "A/k.mkv")
			}},
		{"two films renamed in a row, the last name saved, the first renamed there and back", "restore", "t1", 2,
			map[string][]string{"A/g.mkv": {"t1", "t3"}, "A/h.mkv": all}, map[string]string{"A/g.mkv": "absent", "A/h.mkv": saved, "A/x.mkv": "film A/h.mkv"},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A/h.mkv", "A/x.mkv")
				renamedInView(t, b, "A/g.mkv", "A/h.mkv")
				b.passesLater(1)
				saveThroughView(t, b, "t2", "A/h.mkv", saved)
				renamedInView(t, b, "A/x.mkv", "A/g.mkv")
				renamedInView(t, b, "A/g.mkv", "A/x.mkv")
			}},
		{"a save renamed over two films of a folder just renamed, the first one's name saved again", "restore", "t3", 1,
			map[string][]string{"A/g.mkv": {"t1", "t3"}, "A/h.mkv": {"t1", "t2"}, "A/k.mkv": all}, map[string]string{"B/g.mkv": "absent", "B/h.mkv": again, "B/x.mkv": "film A/h.mkv"},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A", "B")
				saveThroughView(t, b, "t3", "B/x.mkv", saved)
				renamedInView(t, b, "B/x.mkv", "B/h.mkv")
				renamedInView(t, b, "B/g.mkv", "B/x.mkv")
				renamedInView(t, b, "B/h.mkv", "B/x.mkv")
				saveThroughView(t, b, "t1", "B/h.mkv", again)
			}},
		{"the same, the copy the folder carried moved directly to another name", "propagate", "t3", 1,
			map[string][]string{"A/g.mkv": {"t1", "t3"}, "A/h.mkv": {"t1", "t2"}, "A/k.mkv": all}, map[string]string{"B/g.mkv": "absent", "B/h.mkv": again, "B/x.mkv": "absent", "B/z.mkv": "film A/h.mkv"},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A", "B")
				saveThroughView(t, b, "t3", "B/x.mkv", saved)
				renamedInView(t, b, "B/x.mkv", "B/h.mkv")
				renamedInView(t, b, "B/g.mkv", "B/x.mkv")
				renamedInView(t, b, "B/h.mkv", "B/x.mkv")
				b.rename("t2", "B/h.mkv", "B/z.mkv")
				saveThroughView(t, b, "t1", "B/h.mkv", again)
			}},
		{"a save over a film renamed onto another's name, renamed, then a film renamed over it", "restore", "t2", 1,
			map[string][]string{"A/g.mkv": all, "A/h.mkv": {"t2", "t3"}, "A/k.mkv": all}, map[string]string{"A/g.mkv": "absent", "A/h.mkv": "absent", "A/k.mkv": "absent", "A/x.mkv": "film A/h.mkv"},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A/g.mkv", "A/k.mkv")
				saveThroughView(t, b, "t2", "A/k.mkv", saved)
				renamedInView(t, b, "A/k.mkv", "A/x.mkv")
				renamedInView(t, b, "A/h.mkv", "A/x.mkv")
			}},
		{"a film of a folder renamed, renamed twice, over another, saved there, that save renamed on", "propagate", "t1", 2,
			map[string][]string{"A/g.mkv": all, "F/k.mkv": all, "F/m.mkv": all}, map[string]string{"A/g.mkv": "absent", "B/g.mkv": "absent", "B/x.mkv": "absent", "F/k.mkv": "absent", "F/x.mkv": saved},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A", "B")
				renamedInView(t, b, "B/g.mkv", "B/x.mkv")
				renamedInView(t, b, "B/x.mkv", "F/k.mkv")
				saveThroughView(t, b, "t2", "F/k.mkv", saved)
				renamedInView(t, b, "F/k.mkv", "F/x.mkv")
			}},
		{"another film saved, renamed to the name one left, then back and there again", "restore", "t1", 2,
			map[string][]string{"A/g.mkv": {"t2", "t3"}, "A/h.mkv": all}, map[string]string{"A/g.mkv": "film A/g.mkv", "A/h.mkv": "absent", "A/x.mkv": "film A/h.mkv"},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A/h.mkv", "A/x.mkv")
				saveThroughView(t, b, "t1", "A/g.mkv", saved)
				renamedInView(t, b, "A/g.mkv", "A/x.mkv")
				renamedInView(t, b, "A/x.mkv", "A/g.mkv")
				renamedInView(t, b, "A/g.mkv", "A/x.mkv")
			}},
		{"in a folder just renamed, a film renamed over another and back, saved, that save renamed onto a third", "propagate", "t1", 0,
			map[string][]string{"A/g.mkv": all, "A/h.mkv": all, "F/k.mkv": all}, map[string]string{"B/g.mkv": "absent", "B/h.mkv": "absent", "F/k.mkv": saved, "B/x.mkv": "absent"},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A", "B")
				renamedInView(t, b, "B/h.mkv", "B/g.mkv")
				renamedInView(t, b, "B/g.mkv", "B/h.mkv")
				saveThroughView(t, b, "t3", "B/h.mkv", saved)
				renamedInView(t, b, "B/h.mkv", "B/x.mkv")
				renamedInView(t, b, "B/x.mkv", "F/k.mkv")
			}},
		{"a save renamed over a film, a third given its old name", "propagate", "t3", 1,
			map[string][]string{"A/g.mkv": {"t2", "t3"}, "A/h.mkv": {"t1", "t2"}, "A/k.mkv": all}, map[string]string{"A/g.mkv": "film A/h.mkv", "A/h.mkv": "absent", "A/k.mkv": "film A/g.mkv"},
			func(t *testing.T, b *bench) {
				saveThroughView(t, b, "t3", "A/g.mkv", saved)
				renamedInView(t, b, "A/g.mkv", "A/k.mkv")
				renamedInView(t, b, "A/h.mkv", "A/g.mkv")
			}},
		{"a save renamed over a film, one on the disk lost alone given its old name", "propagate", "t3", 0,
			map[string][]string{"A/g.mkv": {"t2", "t3"}, "A/h.mkv": {"t3"}, "A/k.mkv": all}, map[string]string{"A/g.mkv": "film A/g.mkv", "A/h.mkv": "absent", "A/k.mkv": "film A/k.mkv"},
			func(t *testing.T, b *bench) {
				saveThroughView(t, b, "t3", "A/g.mkv", saved)
				renamedInView(t, b, "A/g.mkv", "A/k.mkv")
				renamedInView(t, b, "A/h.mkv", "A/g.mkv")
			}},
		{"a film saved on two disks, then renamed on the second", "propagate", "t1", 1,
			map[string][]string{"A/g.mkv": all, "A/h.mkv": all}, map[string]string{"A/g.mkv": "film A/g.mkv", "A/h.mkv": "absent", "A/x.mkv": saved},
			func(t *testing.T, b *bench) {
				saveThroughView(t, b, "t2", "A/h.mkv", saved)
				saveThroughView(t, b, "t1", "A/h.mkv", again)
				renamedInView(t, b, "A/h.mkv", "A/x.mkv")
			}},
		{"a film saved on two disks, then given the name another had when it was deleted", "restore", "t1", 1,
			map[string][]string{"A/g.mkv": all, "A/h.mkv": all}, map[string]string{"A/g.mkv": "absent", "A/h.mkv": "absent", "A/x.mkv": saved},
			func(t *testing.T, b *bench) {
				saveThroughView(t, b, "t2", "A/h.mkv", saved)
				renamedInView(t, b, "A/g.mkv", "A/x.mkv")
				unlinkedInView(t, b, "A/x.mkv")
				saveThroughView(t, b, "t1", "A/h.mkv", again)
				renamedInView(t, b, "A/h.mkv", "A/x.mkv")
			}},
		{"a save given the name of a film deleted, a pass, then renamed on", "propagate", "t1", 1,
			map[string][]string{"A/g.mkv": all, "A/h.mkv": {"t2", "t3"}}, map[string]string{"A/g.mkv": "absent", "A/h.mkv": "absent", "A/k.mkv": "film A/g.mkv"},
			func(t *testing.T, b *bench) {
				unlinkedInView(t, b, "A/h.mkv")
				renamedInView(t, b, "A/g.mkv", "A/x.mkv")
				saveThroughView(t, b, "t1", "A/x.mkv", saved)
				renamedInView(t, b, "A/x.mkv", "A/h.mkv")
				b.pass()
				renamedInView(t, b, "A/h.mkv", "A/k.mkv")
			}},
		{"a film saved, then renamed, its old name saved on that disk and on another", "propagate", "t1", 1,
			map[string][]string{"A/g.mkv": all, "A/h.mkv": all}, map[string]string{"A/g.mkv": again, "A/h.mkv": "film A/h.mkv", "A/x.mkv": "film A/g.mkv"},
			func(t *testing.T, b *bench) {
				saveThroughView(t, b, "t1", "A/g.mkv", saved)
				renamedInView(t, b, "A/g.mkv", "A/x.mkv")
				saveThroughView(t, b, "t1", "A/g.mkv", saved)
				saveThroughView(t, b, "t2", "A/g.mkv", again)
			}},
		{"a film saved, renamed over one it has no disk but this in common with, its old name saved on another", "propagate", "t1", 1,
			map[string][]string{"A/g.mkv": {"t2", "t3"}, "A/h.mkv": {"t1", "t2"}}, map[string]string{"A/g.mkv": "film A/h.mkv", "A/h.mkv": again},
			func(t *testing.T, b *bench) {
				saveThroughView(t, b, "t1", "A/h.mkv", saved)
				renamedInView(t, b, "A/h.mkv", "A/g.mkv")
				saveThroughView(t, b, "t3", "A/h.mkv", again)
			}},
		{"the same, then a pass", "restore", "t1", 1,
			map[string][]string{"A/g.mkv": {"t2", "t3"}, "A/h.mkv": {"t1", "t2"}}, map[string]string{"A/g.mkv": "film A/h.mkv", "A/h.mkv": again},
			func(t *testing.T, b *bench) {
				saveThroughView(t, b, "t1", "A/h.mkv", saved)
				renamedInView(t, b, "A/h.mkv", "A/g.mkv")
				saveThroughView(t, b, "t3", "A/h.mkv", again)
				b.pass()
			}},
		{"the same in a folder renamed before", "propagate", "t1", 1,
			map[string][]string{"A/g.mkv": {"t1", "t2"}, "A/h.mkv": {"t2", "t3"}}, map[string]string{"B/g.mkv": "film A/h.mkv", "B/h.mkv": again},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A", "B")
				saveThroughView(t, b, "t1", "B/h.mkv", saved)
				renamedInView(t, b, "B/h.mkv", "B/g.mkv")
				saveThroughView(t, b, "t2", "B/h.mkv", again)
			}},
		{"the same in a folder renamed before, over the only copy of a film", "propagate", "t1", 0,
			map[string][]string{"A/g.mkv": {"t3"}, "A/h.mkv": {"t1", "t2"}}, map[string]string{"B/g.mkv": "film A/h.mkv", "B/h.mkv": again},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A", "B")
				saveThroughView(t, b, "t1", "B/h.mkv", saved)
				renamedInView(t, b, "B/h.mkv", "B/g.mkv")
				saveThroughView(t, b, "t3", "B/h.mkv", again)
			}},
		{"a film renamed, then over another, that name saved on another disk, its old name taken and left since", "restore", "t1", 1,
			map[string][]string{"A/g.mkv": all, "A/h.mkv": {"t1", "t3"}, "F/k.mkv": all},
			map[string]string{"A/g.mkv": saved, "A/h.mkv": "absent", "A/x.mkv": "absent", "F/k.mkv": again},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A/h.mkv", "A/x.mkv")
				saveThroughView(t, b, "t2", "A/g.mkv", saved)
				renamedInView(t, b, "A/g.mkv", "A/h.mkv")
				renamedInView(t, b, "A/x.mkv", "F/k.mkv")
				renamedInView(t, b, "A/h.mkv", "A/g.mkv")
				saveThroughView(t, b, "t2", "F/k.mkv", again)
			}},
		{"a film saved, renamed over another, its old name saved twice", "propagate", "t1", 2,
			map[string][]string{"A/g.mkv": all, "A/h.mkv": all}, map[string]string{"A/g.mkv": again, "A/h.mkv": "film A/g.mkv"},
			func(t *testing.T, b *bench) {
				saveThroughView(t, b, "t1", "A/g.mkv", saved)
				renamedInView(t, b, "A/g.mkv", "A/h.mkv")
				saveThroughView(t, b, "t1", "A/g.mkv", saved)
				saveThroughView(t, b, "t2", "A/g.mkv", again)
			}},
		{"a film saved, renamed over another, its old name saved twice then renamed, below a folder renamed", "propagate", "t1", 2,
			map[string][]string{"A/g.mkv": all, "A/h.mkv": all}, map[string]string{"B/g.mkv": "absent", "B/h.mkv": "film A/g.mkv", "B/x.mkv": again},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A", "B")
				saveThroughView(t, b, "t1", "B/g.mkv", saved)
				renamedInView(t, b, "B/g.mkv", "B/h.mkv")
				saveThroughView(t, b, "t1", "B/g.mkv", saved)
				saveThroughView(t, b, "t2", "B/g.mkv", again)
				renamedInView(t, b, "B/g.mkv", "B/x.mkv")
			}},
		{"a film saved, renamed over another, its old name taken by a film then by a save", "propagate", "t1", 0,
			map[string][]string{"A/g.mkv": all, "A/h.mkv": all, "F/k.mkv": all},
			map[string]string{"C/g.mkv": "absent", "C/h.mkv": again, "C/x.mkv": "absent", "F/k.mkv": "film A/h.mkv"},
			func(t *testing.T, b *bench) {
				renamedInView(t, b, "A", "C")
				saveThroughView(t, b, "t1", "C/h.mkv", saved)
				renamedInView(t, b, "C/h.mkv", "F/k.mkv")
				saveThroughView(t, b, "t3", "C/x.mkv", again)
				renamedInView(t, b, "C/g.mkv", "C/h.mkv")
				renamedInView(t, b, "C/x.mkv", "C/h.mkv")
			}},
		{"a save given the name of a film deleted, then a pass", "restore", "t1", 1,
			map[string][]string{"A/g.mkv": all, "A/h.mkv": {"t2", "t3"}}, map[string]string{"A/g.mkv": "absent", "A/h.mkv": "film A/g.mkv"},
			func(t *testing.T, b *bench) {
				unlinkedInView(t, b, "A/h.mkv")
				saveThroughView(t, b, "t1", "A/g.mkv", saved)
				renamedInView(t, b, "A/g.mkv", "A/h.mkv")
				b.pass()
			}},
	} {
		for _, state := range []string{"failed", "retired"} {
			for _, away := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s, %s, after passes with it away %v", tc.name, state, away), func(t *testing.T) {
					b := benchOnTheKernelsClock(t, tc.direct, tc.replicas, tc.films)
					tc.acts(t, b)
					if away {
						b.gone = map[string]bool{b.dirs[tc.disk]: true}
						b.passesLater(2)
					}
					b.neverReadAgain(state, tc.disk)
					b.passesLater(6)
					for file, want := range tc.want {
						held := 0
						for _, id := range all {
							switch got := b.readMedia(id, file); {
							case id == tc.disk:
							case got == want:
								held++
							case got != "absent":
								t.Errorf("%s holds %q at %s, want %q", id, got, file, want)
							}
						}
						if held == 0 {
							t.Errorf("no copy of %q at %s: %s", want, file, b.filesLine())
						}
					}
					b.settledView()
				})
			}
		}
	}
}

func TestASaveReplacedFromADiskLostGoesWithTheRenameThatReplacedIt(t *testing.T) {
	b := benchOnTheKernelsClock(t, "propagate", 0, map[string][]string{"A/h.mkv": {"t1", "t3"}})
	renamedInView(t, b, "A/h.mkv", "A/x.mkv")
	saveThroughView(t, b, "t2", "A/h.mkv", "saved through the view")
	renamedInView(t, b, "A/x.mkv", "A/h.mkv")
	b.neverReadAgain("failed", "t1")
	b.passesLater(6)
	if got := b.readMedia("t3", "A/h.mkv"); got != "film A/h.mkv" {
		t.Errorf("t3 holds %q at A/h.mkv", got)
	}
	b.settledView()
}

func (b *bench) settledView() {
	b.t.Helper()
	if n := b.text("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state <> 'undone'"); n != "0" {
		b.t.Errorf("%s operations of the view not taken in", n)
	}
	if n := b.text("SELECT count(*) FROM files WHERE state = 'conflict'"); n != "0" {
		b.t.Errorf("%s files in conflict", n)
	}
	if out := b.pass(); len(out.Decisions)+len(out.Operations) > 0 {
		b.t.Errorf("a pass after them does %v %v", out.Decisions, out.Operations)
	}
}

func TestTheActsOfADiskLostThatCameBackToTheirNameAreTakenIn(t *testing.T) {
	all := []string{"t1", "t2", "t3"}
	for name, c := range map[string]struct {
		films    map[string][]string
		replicas int
		acts     string
		want     map[string]string
	}{
		"a film renamed there and back, a save renamed onto it": {
			map[string][]string{"A/g.mkv": {"t2", "t3"}, "A/h.mkv": all}, 0,
			"save A/h.mkv t2; rename A/g.mkv F/m.mkv; rename F/m.mkv A/g.mkv; rename A/h.mkv A/g.mkv; rename A/g.mkv A/x.mkv; save A/x.mkv t2; away t2",
			map[string]string{"A/g.mkv": "film A/g.mkv", "A/h.mkv": "film A/h.mkv", "A/x.mkv": "absent"},
		},
		"a film renamed over another, saved on a third disk, renamed back by way of another name": {
			map[string][]string{"A/g.mkv": all, "A/h.mkv": {"t1", "t2"}}, 1,
			"rename A/h.mkv A/g.mkv; save A/g.mkv t3; rename A/g.mkv A/h.mkv; rename A/h.mkv F/m.mkv; rename F/m.mkv A/h.mkv",
			map[string]string{"A/g.mkv": "absent", "A/h.mkv": "saved on t3", "F/m.mkv": "absent"},
		},
	} {
		for _, state := range []string{"failed", "retired"} {
			t.Run(name+", "+state, func(t *testing.T) {
				c.films["A/k.mkv"], c.films["F/k.mkv"] = all, all
				b := benchOnTheKernelsClock(t, "propagate", c.replicas, c.films)
				b.playForm(t, c.acts)
				b.gone = map[string]bool{}
				b.neverReadAgain(state, "t2")
				b.passesLater(6)
				for _, id := range []string{"t1", "t3"} {
					for at, want := range c.want {
						if got := b.readMedia(id, at); got != want && got != "absent" {
							t.Errorf("%s holds %q at %s, want %q", id, got, at, want)
						}
					}
				}
				for at, want := range c.want {
					if want != "absent" && b.readMedia("t1", at) != want && b.readMedia("t3", at) != want {
						t.Errorf("no disk left holds %s", at)
					}
				}
				b.settledView()
			})
		}
	}
}

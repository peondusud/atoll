package jobs

import "testing"

func TestAFilmSavedAgainWhereAPassMadeItsReplicaIsNotTheOneRenamedAwayBefore(t *testing.T) {
	const f, a, z = "Films/f.mkv", "Shows/a.mkv", "Shows/z.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, then := range []string{a, f} {
			t.Run(direct+", "+then+" saved last", func(t *testing.T) {
				b := filmsBench(t, "settle = \"0s\"\nreplicas = 1", direct, map[string][]string{f: {"t1", "t3"}, a: {"t1", "t2", "t3"}, z: {"t1", "t2"}}, f, a, z)
				actThroughView(t, b, viewAct{z, a})
				saveThroughView(t, b, "t1", a, "a, saved over z")
				b.passesLater(1)
				saveThroughView(t, b, "t2", f, "f, saved on another disk")
				b.passesLater(1)
				b.realClock()
				actThroughView(t, b, viewAct{a, f})
				saveThroughView(t, b, "t1", a, "a new film a")
				b.passesLater(1)
				want := map[string]string{f: "a, saved over z", a: "a new film a"}
				want[then] = "saved last of all"
				on := "t2"
				if !b.exists(on, "media/"+a) {
					on = "t3"
				}
				if !b.exists(on, "media/"+a) {
					t.Fatalf("no replica of %s yet: %s", a, b.filesLine())
				}
				saveThroughView(t, b, on, then, want[then])
				if got := b.text("SELECT CAST(lpath AS TEXT) FROM files WHERE id = (SELECT presented_id FROM view_ops WHERE kind = 'replace' ORDER BY id DESC LIMIT 1)"); got != then {
					t.Errorf("the journal says that the save at %s replaced %q", then, got)
				}
				settlesThroughView(t, b, z)
				for name, text := range want {
					b.holdsEverywhere(name, text, 2)
					if got := b.text("SELECT state FROM files WHERE CAST(lpath AS TEXT) = '" + name + "'"); got != "ok" {
						t.Errorf("%s is %s: %s", name, got, b.filesLine())
					}
				}
			})
		}
	}
}

func TestAFilmSentOnToANameAPassIsFreeingWaitsForIt(t *testing.T) {
	const f, a, z = "Films/f.mkv", "Shows/a.mkv", "Shows/z.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		t.Run(direct, func(t *testing.T) {
			b := filmsBench(t, "replicas = 1", direct, map[string][]string{f: {"t1", "t3"}, a: {"t1", "t2"}, z: {"t1", "t3"}}, f, a, z)
			actThroughView(t, b, viewAct{z, a}, viewAct{f, z})
			saveThroughView(t, b, "t3", z, "z, saved")
			pastTick()
			looks, acted := 0, false
			b.fail = map[string]func(call, name string) error{b.dirs["t3"]: func(call, name string) error {
				if looks == 2 && !acted {
					acted = true
					fail := b.fail
					b.fail = nil
					pastTick()
					b.realClock()
					actThroughView(t, b, viewAct{z, a})
					pastTick()
					b.fail = fail
				}
				if call == "stat" && name == "a.mkv" {
					looks++
				}
				return nil
			}}
			b.realClock()
			b.now += settleNS + 60_000_000_000
			b.pass()
			b.fail = nil
			if !acted {
				t.Fatal("the pass did not look twice at the copy the view sent on")
			}
			settlesThroughView(t, b, f, z)
			b.holdsEverywhere(a, "z, saved", 2)
		})
	}
}

func TestAFileMadeAtTheOldNameOfALinkIsNotTakenWhereTheLinkWent(t *testing.T) {
	const h, f, z = "Films/h.mkv", "Films/f.mkv", "Shows/z.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, to := range []string{h, "Films/link"} {
			for _, when := range []string{"as t1 is read", "as t2 is read", "t3 away"} {
				t.Run(direct+", the link to "+to+", "+when, func(t *testing.T) {
					b := filmsBench(t, "settle = \"0s\"\nreplicas = 1", direct, map[string][]string{h: {"t1", "t2", "t3"}}, h)
					symlinkThroughView(t, b, "t1", z)
					actThroughView(t, b, viewAct{z, to})
					createThroughView(t, b, "t2", z, "a new film z")
					rename := func() {
						pastTick()
						b.realClock()
						actThroughView(t, b, viewAct{z, f})
						pastTick()
					}
					if when == "t3 away" {
						b.gone[b.dirs["t3"]] = true
						b.passesLater(2)
						rename()
						b.passesLater(2)
						delete(b.gone, b.dirs["t3"])
					} else {
						b.duringAPass(when[3:5], rename)
					}
					settlesThroughView(t, b, z)
					b.holdsEverywhere(f, "a new film z", 2)
					if n := b.count("SELECT count(*) FROM files WHERE CAST(lpath AS TEXT) = '" + z + "' OR state = 'conflict'"); n != 0 {
						t.Errorf("%s", b.filesLine())
					}
				})
			}
		}
	}
}

func TestAVersionSentToTheTrashFromItsNewNameLeavesTheOldOneToALink(t *testing.T) {
	const f, a, z = "Films/f.mkv", "Shows/a.mkv", "Shows/z.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, way := range []string{"renamed", "renamed twice"} {
			for _, then := range []string{"deleted", "saved again", "replaced by another"} {
				t.Run(direct+", "+way+", "+then, func(t *testing.T) {
					b := filmsBench(t, "settle = \"0s\"\nreplicas = 1", direct, map[string][]string{f: {"t1", "t3"}, a: {"t1", "t2", "t3"}}, f, a)
					saveThroughView(t, b, "t2", f, "the film f, saved")
					pastTick()
					b.passesLater(1)
					pastTick()
					b.realClock()
					if way == "renamed" {
						actThroughView(t, b, viewAct{f, z})
					} else {
						actThroughView(t, b, viewAct{f, "Shows/y.mkv"}, viewAct{"Shows/y.mkv", z})
					}
					symlinkThroughView(t, b, "t2", f)
					b.passesLater(1)
					pastTick()
					b.realClock()
					want := ""
					switch then {
					case "deleted":
						if err := b.gatedView().Unlink(t.Context(), z, viewer); err != nil {
							t.Fatal(err)
						}
					case "saved again":
						want = "the film f, saved again"
						saveThroughView(t, b, "t3", z, want)
					default:
						want = "the film " + a
						actThroughView(t, b, viewAct{a, z})
					}
					settlesThroughView(t, b)
					if want != "" {
						b.holdsEverywhere(z, want, 2)
					}
					if n := b.count("SELECT count(*) FROM files WHERE CAST(lpath AS TEXT) = '" + f + "'"); n != 0 {
						t.Errorf("a version before stays at %s, beside the link: %s", f, b.filesLine())
					}
				})
			}
		}
	}
}

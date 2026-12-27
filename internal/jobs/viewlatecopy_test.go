package jobs

import (
	"fmt"
	"strings"
	"testing"
)

func lateCopyBench(t *testing.T, direct string, more ...string) *bench {
	t.Helper()
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
	for _, id := range b.ids() {
		b.write(id, "rest.mkv", "the rest")
		b.write(id, "Films/k.mkv", "kept")
	}
	for _, id := range []string{"t1", "t3"} {
		b.write(id, "Shows/k.mkv", "kept too")
		b.write(id, "New/k.mkv", "kept as well")
	}
	b.write("t1", lateName, "the film")
	pastTick()
	b.write("t2", lateName, "the film")
	for _, id := range more {
		b.write(id, lateName, "the film")
	}
	b.scan(true)
	settlesThroughView(t, b)
	return b
}

func holdsOn(t *testing.T, b *bench, want map[string]string, ids ...string) {
	t.Helper()
	for path, text := range want {
		n := 0
		for _, id := range ids {
			switch got := b.readMedia(id, path); got {
			case text:
				n++
			case "absent":
			default:
				t.Errorf("%s holds %q at %s: %s", id, got, path, b.filesLine())
			}
		}
		if text != "" && n != 2 {
			t.Errorf("%d copies of %q at %s, want 2: %s", n, text, path, b.filesLine())
		}
	}
	if n := b.count("SELECT count(*) FROM files WHERE state <> 'ok'"); n != 0 {
		t.Errorf("%d files are not right: %s", n, b.filesLine())
	}
	if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL"); n != 0 {
		t.Errorf("%d operations of the view still open", n)
	}
}

const lateName = "Films/h.mkv"

func TestASaveAtAnOldNameSendsTheLateCopyThereToItsFilmsName(t *testing.T) {
	const old = lateName
	for _, name := range []string{"Films/z.mkv", "Shows/z.mkv", "New/z.mkv"} {
		for _, then := range []string{"nothing", "failed", "retired", "away, then failed", "a pass, then failed"} {
			t.Run(name+", "+then, func(t *testing.T) {
				b := lateCopyBench(t, "propagate")
				pastTick()
				if err := b.gatedView().Rename(t.Context(), old, name, false, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
				saveThroughView(t, b, "t3", old, "a save")
				saveThroughView(t, b, "t2", old, "another save")
				if got := b.readMedia("t2", name); got != "the film" {
					t.Errorf("t2 holds %q at %s once its old name is saved there", got, name)
				}
				if got := b.readMedia("t2", old); got != "another save" {
					t.Errorf("t2 holds %q at %s", got, old)
				}

				ids := []string{"t2", "t3"}
				switch then {
				case "nothing":
					ids = b.ids()
					restsAsTheDaemon(t, b)
				case "away, then failed":
					b.gone = map[string]bool{b.dirs["t1"]: true}
					b.passesLater(3)
					b.gone = map[string]bool{}
					b.neverReadAgain("failed", "t1")
					restsAsTheDaemon(t, b, "t1")
				case "a pass, then failed":
					b.passesLater(1)
					b.neverReadAgain("failed", "t1")
					restsAsTheDaemon(t, b, "t1")
				default:
					b.neverReadAgain(then, "t1")
					restsAsTheDaemon(t, b, "t1")
				}
				b.passesLater(2)
				holdsOn(t, b, map[string]string{name: "the film", old: "another save"}, ids...)
			})
		}
	}
}

func TestAFilmDeletedOnceItsLateCopyWasSentOnStaysDeleted(t *testing.T) {
	const name = "Shows/z.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, away := range []string{"", "t1", "t2", "t3"} {
			t.Run(direct+", away "+away, func(t *testing.T) {
				b := lateCopyBench(t, direct)
				pastTick()
				if err := b.gatedView().Rename(t.Context(), lateName, name, false, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
				saveThroughView(t, b, "t3", lateName, "a save")
				saveThroughView(t, b, "t2", lateName, "another save")
				if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
				if away != "" {
					b.gone = map[string]bool{b.dirs[away]: true}
					b.passesLater(3)
					b.gone = map[string]bool{}
				}
				restsAsTheDaemon(t, b)
				b.passesLater(2)
				holdsOn(t, b, map[string]string{name: "", lateName: "another save"}, b.ids()...)
			})
		}
	}
}

func TestASaveWhereAUserRemovedALateCopyIsAFileOfItsOwn(t *testing.T) {
	const name = "Shows/z.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, reused := range []bool{false, true} {
			for _, then := range []string{"kept", "deleted", "moved, then deleted", "saved again", "saved again, then deleted"} {
				for _, away := range []string{"", "t2"} {
					if direct == "restore" && !reused || away != "" && then != "kept" && then != "deleted" {
						continue
					}
					t.Run(fmt.Sprintf("%s, inode reused %v, %s, away %s", direct, reused, then, away), func(t *testing.T) {
						b := lateCopyBench(t, direct)
						pastTick()
						if err := b.gatedView().Rename(t.Context(), lateName, name, false, viewer); err != nil {
							t.Fatal(err)
						}
						pastTick()
						b.remove("t2", lateName)
						saveThroughView(t, b, "t2", lateName, "a save")
						if reused {
							b.exec("UPDATE copies SET file_key = (SELECT max(file_key) FROM view_ops WHERE disk_id = 't2' AND kind = 'rename') " +
								"WHERE disk_id = 't2' AND file_id = (SELECT id FROM files WHERE CAST(lpath AS TEXT) = 'Films/h.mkv')")
						}
						want := map[string]string{name: "the film", lateName: "a save"}
						at := lateName
						switch then {
						case "moved, then deleted":
							at = "Films/y.mkv"
							if err := b.gatedView().Rename(t.Context(), lateName, at, false, viewer); err != nil {
								t.Fatal(err)
							}
							pastTick()
						case "saved again", "saved again, then deleted":
							saveThroughView(t, b, "t2", lateName, "another save")
							want[lateName] = "another save"
						}
						if strings.HasSuffix(then, "deleted") {
							if err := b.gatedView().Unlink(t.Context(), at, viewer); err != nil {
								t.Fatal(err)
							}
							pastTick()
							want[lateName], want[at] = "", ""
						}
						if away != "" {
							b.gone = map[string]bool{b.dirs[away]: true}
							b.passesLater(3)
							b.gone = map[string]bool{}
						}
						restsAsTheDaemon(t, b)
						b.passesLater(2)
						holdsOn(t, b, want, b.ids()...)
					})
				}
			}
		}
	}
}

func TestASaveWhereAUserMovedAnotherFilmOverALateCopyLeavesBothFilms(t *testing.T) {
	const name, other = "Shows/z.mkv", "Films/g.mkv"
	for direct, kept := range map[string]string{"propagate": "", "restore": "the other film"} {
		for _, away := range []string{"", "t1", "t2"} {
			t.Run(direct+", away "+away, func(t *testing.T) {
				b := lateCopyBench(t, direct)
				for _, id := range b.ids() {
					b.write(id, other, "the other film")
				}
				b.scan(true)
				settlesThroughView(t, b)
				pastTick()
				if err := b.gatedView().Rename(t.Context(), lateName, name, false, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
				saveThroughView(t, b, "t3", lateName, "a save")
				b.rename("t2", other, lateName)
				saveThroughView(t, b, "t2", lateName, "another save")
				if got := b.readMedia("t2", other); got != "absent" {
					t.Errorf("t2 holds %q at %s: the view undid a move its user made", got, other)
				}
				if away != "" {
					b.gone = map[string]bool{b.dirs[away]: true}
					b.passesLater(3)
					b.gone = map[string]bool{}
				}
				restsAsTheDaemon(t, b)
				b.passesLater(2)
				holdsOn(t, b, map[string]string{name: "the film", lateName: "another save", other: kept}, b.ids()...)
			})
		}
	}
}

func TestAFilmRenamedOnADiskAwayWaitsForThatDiskWhereItsLateCopyWentDirectly(t *testing.T) {
	const name, other = "Shows/z.mkv", "Films/g.mkv"
	for _, tc := range []struct {
		name        string
		do          func(t *testing.T, b *bench)
		late, other string
	}{
		{"removed", func(_ *testing.T, b *bench) { b.remove("t2", lateName) }, "", "the other film"},
		{"removed, then saved there", func(t *testing.T, b *bench) {
			b.remove("t2", lateName)
			saveThroughView(t, b, "t2", lateName, "a save")
		}, "a save", "the other film"},
		{"another film moved over it", func(_ *testing.T, b *bench) { b.rename("t2", other, lateName) }, "the other film", ""},
	} {
		for _, direct := range []string{"propagate", "restore"} {
			for _, third := range []bool{false, true} {
				for _, then := range []string{"back", "retired", "failed"} {
					if !third && then != "back" {
						continue
					}
					t.Run(fmt.Sprintf("%s, %s, a third copy %t, %s", tc.name, direct, third, then), func(t *testing.T) {
						more := []string{}
						if third {
							more = append(more, "t3")
						}
						b := lateCopyBench(t, direct, more...)
						for _, id := range []string{"t2", "t3"} {
							b.write(id, other, "the other film")
						}
						b.scan(true)
						settlesThroughView(t, b)
						pastTick()
						if err := b.gatedView().Rename(t.Context(), lateName, name, false, viewer); err != nil {
							t.Fatal(err)
						}
						if got := b.readMedia("t1", name); got != "the film" {
							t.Fatalf("t1 holds %q at %s", got, name)
						}
						pastTick()
						tc.do(t, b)
						b.gone = map[string]bool{b.dirs["t1"]: true}
						b.passesLater(3)
						if got := b.count("SELECT count(*) FROM jobs WHERE kind = 'trash' AND state <> 'done'"); got != 0 {
							t.Errorf("%d copies wait for the trash with the disk away: %s", got, b.filesLine())
						}
						if got := b.readMedia("t3", lateName); third && got != "the film" {
							t.Errorf("t3 holds %q at %s with the disk away", got, lateName)
						}
						b.gone = map[string]bool{}
						ids := b.ids()
						if then == "back" {
							restsAsTheDaemon(t, b)
						} else {
							b.neverReadAgain(then, "t1")
							ids = []string{"t2", "t3"}
							restsAsTheDaemon(t, b, "t1")
						}
						b.passesLater(2)
						holdsOn(t, b, map[string]string{name: "the film", lateName: tc.late, other: tc.other}, ids...)
					})
				}
			}
		}
	}
	t.Run("the film deleted through the view since", func(t *testing.T) {
		b := lateCopyBench(t, "propagate", "t3")
		pastTick()
		if err := b.gatedView().Rename(t.Context(), lateName, name, false, viewer); err != nil {
			t.Fatal(err)
		}
		if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
			t.Fatal(err)
		}
		b.remove("t2", lateName)
		b.gone = map[string]bool{b.dirs["t1"]: true}
		b.passesLater(3)
		b.neverReadAgain("retired", "t1")
		b.gone = map[string]bool{}
		restsAsTheDaemon(t, b, "t1")
		holdsOn(t, b, map[string]string{name: "", lateName: ""}, "t2", "t3")
	})
}

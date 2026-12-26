package jobs

import (
	"fmt"
	"testing"

	"github.com/peondusud/atoll/internal/config"
)

func TestAFilmReplacedBelowARenamedFolderIsOneFilmWhereItsOldNameIsMadeAgain(t *testing.T) {
	const ah, ch, ay, cy = "Shows/A/h.mkv", "Shows/C/h.mkv", "Shows/A/y.mkv", "Shows/C/y.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, on := range []string{"t1", "t2"} {
			for _, made := range []string{ah, ay} {
				for _, passes := range []int{0, 1, 2} {
					t.Run(direct+" "+on+" "+made+" "+string(rune('0'+passes)), func(t *testing.T) {
						b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2")
						besideTheRest(b)
						for _, id := range b.ids() {
							b.write(id, ah, "film h")
							b.write(id, ay, "film y")
							pastTick()
						}
						b.scan(true)
						b.passesLater(3)
						pastTick()
						b.realClock()
						actThroughView(t, b, viewAct{"Shows/A", "Shows/C"}, viewAct{cy, ch})
						pastTick()
						b.passesLater(passes)
						b.write(on, made, "a new film")
						pastTick()
						restsAsTheDaemon(t, b)
						want := map[string]string{ah: "absent", ay: "absent", cy: "absent", ch: "film y"}
						want[made] = "a new film"
						for _, id := range b.ids() {
							for p, text := range want {
								if got := b.readMedia(id, p); got != text {
									t.Errorf("%s holds %q at %s, want %q: %s", id, got, p, text, b.filesLine())
								}
							}
						}
					})
				}
			}
		}
	}
}

func TestAFilmReplacedBelowARenamedFolderWaitsForNoLostDisk(t *testing.T) {
	const ah, ch, ay, cy = "Shows/A/h.mkv", "Shows/C/h.mkv", "Shows/A/y.mkv", "Shows/C/y.mkv"
	for _, lost := range []string{"failed", "retired"} {
		t.Run(lost, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n", "t1", "t2", "t3")
			besideTheRest(b)
			b.write("t2", ah, "film h")
			b.write("t3", ay, "film y")
			b.scan(true)
			b.passesLater(3)
			pastTick()
			b.realClock()
			actThroughView(t, b, viewAct{"Shows/A", "Shows/C"}, viewAct{cy, ch})
			pastTick()
			b.passesLater(1)
			if lost == "failed" {
				b.config.Disks[2].State = config.DiskFailed
			} else {
				b.withoutDisk("t3")
			}
			b.write("t2", ah, "a new film")
			pastTick()
			b.realClock()
			b.passesLater(8)
			if open := b.openViewOps(); len(open) > 0 {
				t.Errorf("the view's operations are not taken in: %+v", open)
			}
			if got := b.readMedia("t2", ah); got != "a new film" {
				t.Errorf("t2 holds %q at %s: %s", got, ah, b.filesLine())
			}
		})
	}
}

func TestAFilmReplacedBelowARenamedFolderIsOneFilmOnADiskAwayMeanwhile(t *testing.T) {
	const ah, ch, ay, cy = "Shows/A/h.mkv", "Shows/C/h.mkv", "Shows/A/y.mkv", "Shows/C/y.mkv"
	for _, during := range []int{2, 3} {
		b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2")
		besideTheRest(b)
		for _, id := range b.ids() {
			b.write(id, ah, "film h")
			b.write(id, ay, "film y")
			pastTick()
		}
		b.scan(true)
		b.passesLater(3)
		pastTick()
		b.realClock()
		actThroughView(t, b, viewAct{"Shows/A", "Shows/C"}, viewAct{cy, ch})
		pastTick()
		b.gone = map[string]bool{b.dirs["t2"]: true}
		b.passesLater(during)
		b.gone = map[string]bool{}
		b.write("t1", ah, "a new film")
		pastTick()
		restsAsTheDaemon(t, b)
		for _, id := range b.ids() {
			for p, text := range map[string]string{ah: "a new film", ay: "absent", cy: "absent", ch: "film y"} {
				if got := b.readMedia(id, p); got != text {
					t.Errorf("%d passes: %s holds %q at %s, want %q: %s", during, id, got, p, text, b.filesLine())
				}
			}
		}
	}
}

func TestAnOlderCopyAtTheNameAFilmTakesGoesToTheTrashFromThere(t *testing.T) {
	const ah, ch, ay, cy = "Shows/A/h.mkv", "Shows/C/h.mkv", "Shows/A/y.mkv", "Shows/C/y.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, before := range []int{1, 2, 3} {
			t.Run(fmt.Sprintf("%s, %d passes", direct, before), func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2")
				besideTheRest(b)
				for _, id := range b.ids() {
					b.write(id, ah, "film h")
					b.write(id, ay, "film y")
					pastTick()
				}
				b.scan(true)
				b.passesLater(3)
				pastTick()
				b.realClock()
				actThroughView(t, b, viewAct{"Shows/A", "Shows/C"}, viewAct{cy, ch})
				pastTick()
				b.gone = map[string]bool{b.dirs["t2"]: true}
				b.passesLater(before)
				b.write("t1", ah, "a new film")
				pastTick()
				b.passesLater(2)
				b.gone = map[string]bool{}
				restsAsTheDaemon(t, b)
				for _, id := range b.ids() {
					for p, text := range map[string]string{ah: "a new film", ay: "absent", cy: "absent", ch: "film y"} {
						if got := b.readMedia(id, p); got != text {
							t.Errorf("%s holds %q at %s, want %q: %s", id, got, p, text, b.filesLine())
						}
					}
				}
				if got := b.text("SELECT COALESCE(group_concat(state, ' '), '') FROM files WHERE state <> 'ok'"); got != "" {
					t.Errorf("files left in another state: %s: %s", got, b.filesLine())
				}
			})
		}
	}
}

package jobs

import (
	"fmt"
	"strings"
	"testing"
)

func TestTheVersionBeforeStaysOnceTheDiskOfTheLastSaveIsLost(t *testing.T) {
	for _, seq := range [][]string{{"t1", "t3"}, {"t2", "t1"}, {"t3", "t3"}} {
		for _, folder := range []bool{false, true} {
			for _, passes := range []int{1, 2} {
				for _, how := range []string{"retired", "failed"} {
					for _, direct := range []string{"propagate", "restore"} {
						for _, deleted := range []bool{false, true} {
							t.Run(fmt.Sprintf("%s, folder renamed %v, %d passes, %s, %s, deleted %v", strings.Join(seq, " then "), folder, passes, how, direct, deleted), func(t *testing.T) {
								name, last := "Shows/A/h.mkv", seq[len(seq)-1]
								b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
								besideTheRest(b)
								for _, id := range b.ids() {
									b.write(id, name, "film h")
								}
								b.scan(true)
								b.passesLater(2)
								pastTick()
								b.realClock()
								if folder {
									if err := b.gatedView().Rename(t.Context(), "Shows/A", "Shows/C", false, viewer); err != nil {
										t.Fatal(err)
									}
									name = "Shows/C/h.mkv"
									pastTick()
								}
								for i, id := range seq {
									saveThroughView(t, b, id, name, fmt.Sprintf("save %d", i))
									pastTick()
								}
								if deleted {
									if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
										t.Fatal(err)
									}
									pastTick()
								}
								b.passesLater(passes)
								b.neverReadAgain(how, last)
								if how == "retired" {
									b.withoutDisk(last)
								}
								restsAsTheDaemon(t, b, last)
								held := map[string]bool{}
								for _, id := range []string{"t1", "t2", "t3"} {
									if id != last {
										held[b.readMedia(id, name)] = true
									}
								}
								if len(held) != 1 || held["absent"] != deleted {
									t.Errorf("the disks left hold %v: %s", held, b.filesLine())
								}
							})
						}
					}
				}
			}
		}
	}
}

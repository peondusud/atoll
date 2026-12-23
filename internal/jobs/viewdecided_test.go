package jobs

import (
	"fmt"
	"testing"
	"time"
)

func TestAnEditAPassKeptIsNotReplacedAgainByTheViewsOperationsThatStand(t *testing.T) {
	const from, name = "Films/g.mkv", "Films/h.mkv"
	for _, before := range []bool{true, false} {
		for _, over := range []bool{false, true} {
			for _, disks := range [][]string{{"t1", "t2"}, {"t1", "t2", "t3"}} {
				t.Run(fmt.Sprintf("edited before %t, by a rename %t, %d disks", before, over, len(disks)), func(t *testing.T) {
					b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n[deletes]\ndirect = \"propagate\"\n", disks...)
					for _, id := range disks {
						b.write(id, from, "film g")
						b.write(id, name, "the film h")
						for i := range 8 {
							b.write(id, fmt.Sprintf("Rest/%d.mkv", i), fmt.Sprintf("rest %d", i))
						}
					}
					b.scan(true)
					b.realClock()
					b.pass()
					edit := func() {
						pastTick()
						if over {
							b.write("t2", "Films/h.part", "edited directly")
							b.rename("t2", "Films/h.part", name)
						} else {
							b.write("t2", name, "edited directly")
						}
						pastTick()
						b.realClock()
					}
					if before {
						edit()
					}
					w := b.gatedView()
					if err := w.Rename(t.Context(), from, name, false, viewer); err != nil {
						t.Fatal(err)
					}
					if err := w.Unlink(t.Context(), name, viewer); err != nil {
						t.Fatal(err)
					}
					if _, err := w.Mkdir(t.Context(), name, 0o755, viewer); err != nil {
						t.Fatal(err)
					}
					if !before {
						edit()
					}
					for range 6 {
						b.realClock()
						b.now += time.Minute.Nanoseconds()
						b.pass()
					}
					if got := b.readMedia("t2", name); got != "edited directly" {
						t.Errorf("t2 holds %q, want the edit", got)
					}
					if n := b.count("SELECT count(*) FROM trash WHERE disk_id = 't2' AND lpath = CAST(? AS BLOB)", name); n != 0 {
						t.Errorf("the edit went %d times to the trash", n)
					}
					if got := b.readMedia("t2", from); got != "absent" {
						t.Errorf("t2 holds %q at the old name of the film deleted", got)
					}
				})
			}
		}
	}
}

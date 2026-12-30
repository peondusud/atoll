package jobs

import (
	"fmt"
	"testing"
)

func TestAFilmRenamedWhileADiskIsAwayThenDeletedWhileAnotherIsStaysDeleted(t *testing.T) {
	disks := []string{"t1", "t2", "t3"}
	for _, replicas := range []int{1, 2} {
		for _, user := range disks {
			for _, folder := range []bool{false, true} {
				t.Run(fmt.Sprintf("%d replicas, the user's copy on %s, a folder renamed %v", replicas, user, folder), func(t *testing.T) {
					config := "[defaults]\nsettle = \"0s\"\nreplicas = 1\n"
					if replicas == 2 {
						config = "[defaults]\nsettle = \"0s\"\nreplicas = 2\n"
					}
					b := newBenchWith(t, config, disks...)
					b.write(user, "A/x.mkv", "a film")
					b.scan(true)
					b.passesLater(2)
					from, to, name := "A/x.mkv", "A/y.mkv", "A/y.mkv"
					if folder {
						from, to, name = "A", "B", "B/x.mkv"
					}
					b.gone[b.dirs[user]] = true
					var others []string
					for _, id := range disks {
						if id != user && b.readMedia(id, "A/x.mkv") != "absent" {
							b.rename(id, from, to)
							others = append(others, id)
						}
					}
					b.passesLater(3)
					delete(b.gone, b.dirs[user])
					b.passesLater(3)
					if got := b.readMedia(user, name); got != "a film" {
						t.Fatalf("%s holds %q at the new name before the deletion", user, got)
					}
					away := others[0]
					b.gone[b.dirs[away]] = true
					b.passesLater(1)
					for _, id := range disks {
						if id != away && b.readMedia(id, name) != "absent" {
							b.remove(id, name)
						}
					}
					b.passesLater(3)
					delete(b.gone, b.dirs[away])
					b.passesLater(3)
					for _, id := range disks {
						if got := b.readMedia(id, name); got != "absent" {
							t.Errorf("%s holds the film its user deleted", id)
						}
					}
					if n := b.count("SELECT count(*) FROM files"); n != 0 {
						t.Errorf("%d files, want none", n)
					}
				})
			}
		}
	}
}

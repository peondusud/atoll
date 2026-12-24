package jobs

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestACopyReplacedByNoFileHoldsNoModificationBack(t *testing.T) {
	const other, film = "Films/h.mkv", "Shows/A/g.mkv"
	for _, disks := range []int{3, 4} {
		for _, replicas := range []int{1, 2} {
			for _, by := range []string{"folder", "link", "link above"} {
				for _, change := range []string{"written", "saved", "moved onto", "touched", "nothing"} {
					t.Run(fmt.Sprintf("%d disks, %d replicas, by a %s, %s", disks, replicas, by, change), func(t *testing.T) {
						b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = %d\n", replicas), []string{"t1", "t2", "t3", "t4"}[:disks]...)
						besideTheRest(b)
						for _, id := range []string{"t1", "t2", "t3"} {
							b.write(id, film, "film gg")
						}
						b.write("t2", other, "a film f")
						b.scan(true)
						b.passesLater(2)
						pastTick()
						b.realClock()
						place := filepath.Join(b.dirs["t3"], "media", filepath.FromSlash(film))
						if err := os.Remove(place); err != nil {
							t.Fatal(err)
						}
						left := place
						switch by {
						case "folder":
							if err := os.Mkdir(place, 0o755); err != nil {
								t.Fatal(err)
							}
						case "link":
							if err := os.Symlink("elsewhere", place); err != nil {
								t.Fatal(err)
							}
						case "link above":
							left = filepath.Dir(place)
							if err := os.Remove(left); err != nil {
								t.Fatal(err)
							}
							if err := os.Symlink("elsewhere", left); err != nil {
								t.Fatal(err)
							}
						}
						want := "film gg"
						switch change {
						case "written":
							want = "written"
							b.write("t2", film, want)
						case "saved":
							want = "a longer save"
							b.write("t2", "Shows/A/new", want)
							b.rename("t2", "Shows/A/new", film)
						case "moved onto":
							want = "a film f"
							b.rename("t2", other, film)
						case "touched":
							b.touch("t2", film, b.now+1_000_000_000)
						}
						b.now += 660_000_000_000
						if dry := b.dryPass(); change != "moved onto" && slices.ContainsFunc(dry.Operations, func(o Operation) bool { return o.Disk == "t3" && o.Kind == KindTrash }) {
							t.Errorf("a dry run sends what stands at the name to the trash: %+v", dry.Operations)
						}
						for range 5 {
							for _, o := range b.passesLater(1).Operations {
								if o.Disk == "t3" && o.Kind == KindTrash && change != "moved onto" {
									t.Errorf("what stands at the name goes to the trash: %+v", o)
								}
							}
						}
						last := b.passesLater(1)
						if len(last.Decisions) != 0 {
							t.Errorf("the last pass decides %+v", last.Decisions)
						}
						held := 0
						for _, id := range b.ids() {
							switch got := b.readMedia(id, film); got {
							case want:
								held++
							case "absent":
							default:
								t.Errorf("%s holds %q: %s", id, got, b.filesLine())
							}
						}
						rows := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE CAST(f.lpath AS TEXT) = '" + film + "' AND c.disk_id = 't3'")
						if change == "nothing" {
							if rows != 1 {
								t.Errorf("t3 has %d rows with nothing changed elsewhere: %s", rows, b.filesLine())
							}
							return
						}
						if held < 2 {
							t.Errorf("%d copies hold %q: %s, the last pass %+v", held, want, b.filesLine(), last.Operations)
						}
						if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
							t.Errorf("in conflict: %s", b.filesLine())
						}
						if _, err := os.Lstat(left); err != nil {
							t.Errorf("what stood at the name is gone: %v", err)
						}
						if len(last.Operations) != 0 || disks == 3 && rows != 0 {
							t.Errorf("t3 has %d rows, the last pass does %+v", rows, last.Operations)
						}
					})
				}
			}
		}
	}
}

func TestACopyReplacedByAFolderLeavesNoJobBehind(t *testing.T) {
	const film = "Shows/A/g.mkv"
	for _, change := range []string{"written", "touched", "in conflict"} {
		t.Run(change, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
			besideTheRest(b)
			for _, id := range b.ids() {
				b.write(id, film, "film g")
			}
			b.scan(true)
			b.passesLater(2)
			pastTick()
			b.realClock()
			b.fail[b.dirs["t3"]] = func(call, _ string) error {
				if strings.HasPrefix(call, "rename") {
					return unix.EACCES
				}
				return nil
			}
			want := "written once"
			b.write("t2", film, want)
			b.passesLater(1)
			if b.count("SELECT count(*) FROM jobs WHERE kind = 'trash' AND dst_disk = 't3'") != 1 {
				t.Fatalf("no job waits for t3: %s", b.jobsLine())
			}
			place := filepath.Join(b.dirs["t3"], "media", filepath.FromSlash(film))
			if err := os.Remove(place); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(place, 0o755); err != nil {
				t.Fatal(err)
			}
			pastTick()
			switch change {
			case "written":
				want = "written a second time"
				b.write("t2", film, want)
			case "touched":
				b.touch("t2", film, b.now+1_000_000_000)
			case "in conflict":
				b.write("t1", film, "written on t1")
				b.write("t2", film, "written on t2")
			}
			before := b.count("SELECT count(*) FROM events WHERE kind = 'modified'")
			b.now += 660_000_000_000
			if dry := b.dryPass(); slices.ContainsFunc(dry.Operations, func(o Operation) bool { return o.Disk == "t3" }) {
				t.Errorf("a dry run says an operation of t3: %+v", dry.Operations)
			}
			out := b.passesLater(1)
			if n := b.count("SELECT count(*) FROM jobs WHERE kind = 'trash' AND dst_disk = 't3'"); n != 0 {
				t.Errorf("a job left for t3: %s, %+v", b.jobsLine(), out)
			}
			if slices.ContainsFunc(out.Operations, func(o Operation) bool { return o.Disk == "t3" }) {
				t.Errorf("an operation of t3: %+v", out.Operations)
			}
			if n := b.count("SELECT count(*) FROM events WHERE kind = 'modified'"); change == "touched" && n != before {
				t.Errorf("a change of the metadata counts as a modification: %+v", out)
			}
			delete(b.fail, b.dirs["t3"])
			b.passesLater(4)
			if n := b.count("SELECT count(*) FROM copies WHERE disk_id = 't3' AND file_id IN (SELECT id FROM files WHERE CAST(lpath AS TEXT) = '" + film + "')"); n != 0 {
				t.Errorf("%d rows on t3: %s", n, b.filesLine())
			}
			for _, id := range []string{"t1", "t2"} {
				if got := b.readMedia(id, film); change != "in conflict" && got != want || change == "in conflict" && got != "written on "+id {
					t.Errorf("%s holds %q", id, got)
				}
			}
			if st, err := os.Lstat(place); err != nil || !st.IsDir() {
				t.Errorf("what stood at the name: %v %v", st, err)
			}
		})
	}
}

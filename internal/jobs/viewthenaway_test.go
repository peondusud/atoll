package jobs

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestASaveBeforeADiskIsUnpluggedReplacesItsCopyThere(t *testing.T) {
	const old, now = "Shows/B/h.mkv", "Shows/A/h.mkv"
	for _, copies := range [][]string{{"t1", "t2"}, {"t1", "t2", "t3"}} {
		for _, on := range []string{"t1", "t3"} {
			for _, folder := range []bool{true, false} {
				for _, refused := range []bool{false, true} {
					t.Run(fmt.Sprintf("%v, saved on %s, folder %v, refused %v", copies, on, folder, refused), func(t *testing.T) {
						b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
						besideTheRest(b)
						for _, id := range copies {
							b.write(id, old, "film h")
						}
						from, to := "Shows/B", "Shows/A"
						if !folder {
							from, to = old, now
							for _, id := range b.ids() {
								b.mkdir(id, "Shows/A")
							}
						}
						b.scan(true)
						b.passesLater(2)
						pastTick()
						b.realClock()
						if err := b.gatedView().Rename(t.Context(), from, to, false, viewer); err != nil {
							t.Fatal(err)
						}
						pastTick()
						saveThroughView(t, b, on, now, "a save")
						pastTick()
						b.gone = map[string]bool{b.dirs["t2"]: true}
						b.passesLater(3)
						b.gone = map[string]bool{}
						if refused {
							b.fail[b.dirs["t2"]] = func(call, _ string) error {
								if strings.HasPrefix(call, "rename") {
									return unix.EACCES
								}
								return nil
							}
							b.pass()
							delete(b.fail, b.dirs["t2"])
							if out := b.pass(); slices.ContainsFunc(out.Operations, func(o Operation) bool { return o.Kind == KindRename }) {
								t.Errorf("a copy to be deleted is renamed: %+v", out.Operations)
							}
						} else {
							said, done := trashesOf(b.dryPass()), trashesOf(b.pass())
							for _, list := range [][]Operation{said, done} {
								for i := range list {
									list[i].Outcome = ""
								}
							}
							if !slices.Equal(said, done) {
								t.Errorf("a dry run says %+v, the pass does %+v", said, done)
							}
						}
						restsAsTheDaemon(t, b)
						b.passesLater(2)
						for _, id := range b.ids() {
							if got := b.readMedia(id, now); got != "a save" && got != "absent" {
								t.Errorf("%s holds %q at the new name", id, got)
							}
							if got := b.readMedia(id, old); got != "absent" {
								t.Errorf("%s holds %q at the old name", id, got)
							}
						}
						if n := b.count("SELECT count(*) FROM files WHERE state = 'conflict'"); n != 0 {
							t.Errorf("%d files in conflict: %s", n, b.filesLine())
						}
						if open := b.openViewOps(); len(open) != 0 {
							t.Errorf("open: %+v", open)
						}
					})
				}
			}
		}
	}
}

func TestAFolderRenameWhoseDiskIsLostStandsWhereAPassCarriedIt(t *testing.T) {
	const old, now = "Shows/B/h.mkv", "Shows/C/h.mkv"
	for _, how := range []string{"away", "failed", "retired"} {
		for _, others := range [][]string{nil, {"Shows/B/g.mkv"}} {
			t.Run(fmt.Sprintf("%s, beside %v", how, others), func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"10m\"\nreplicas = 0\n", "t1", "t2", "t3")
				besideTheRest(b)
				b.mkdir("t2", "Shows/B")
				b.write("t1", old, "film h")
				b.write("t3", old, "film h")
				for _, name := range others {
					b.write("t3", name, "film g")
				}
				b.scan(true)
				b.passesLater(2)
				pastTick()
				b.realClock()
				b.fail[b.dirs["t3"]] = func(call, _ string) error {
					if strings.HasPrefix(call, "rename") {
						return unix.EIO
					}
					return nil
				}
				if err := b.gatedView().Rename(t.Context(), "Shows/B", "Shows/C", false, viewer); err != nil {
					t.Fatal(err)
				}
				delete(b.fail, b.dirs["t3"])
				pastTick()
				b.realClock()
				b.pass()
				if got := b.readMedia("t3", now); got != "film h" {
					t.Fatalf("t3 holds %q at the new name before the disk is lost", got)
				}
				switch how {
				case "away":
					b.gone = map[string]bool{b.dirs["t1"]: true}
				default:
					b.neverReadAgain("failed", "t1")
					if how == "retired" {
						b.withoutDisk("t1")
					}
				}
				for range 4 {
					out := b.passesLater(1)
					if got := b.readMedia("t3", now); got != "film h" {
						t.Fatalf("t3 holds %q at the new name, %q at the old: %+v %+v", got, b.readMedia("t3", old), out.Decisions, out.Operations)
					}
					if slices.ContainsFunc(out.Operations, func(o Operation) bool { return o.Kind == KindRename && o.Disk == "t3" }) {
						t.Errorf("a rename of t3: %+v", out.Operations)
					}
				}
				b.gone = map[string]bool{}
				b.passesLater(4)
				if got := b.readMedia("t3", now); got != "film h" {
					t.Errorf("t3 holds %q at the new name at last", got)
				}
				if n := b.count("SELECT count(*) FROM files WHERE lpath = CAST(? AS BLOB)", now); n != 1 {
					t.Errorf("the catalog: %s", b.filesLine())
				}
				if open := b.openViewOps(); len(open) != 0 {
					t.Errorf("open: %+v", open)
				}
			})
		}
	}
}

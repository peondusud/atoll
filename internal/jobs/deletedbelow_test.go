package jobs

import (
	"fmt"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/trash"
)

func TestAFilmDeletedBelowAFolderADiskMissedStaysDeleted(t *testing.T) {
	const ah, ch, ag, cg = "Shows/A/h.mkv", "Shows/C/h.mkv", "Shows/A/g.mkv", "Shows/C/g.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, away := range []string{"never", "for a pass", "for two passes", "after a pass"} {
			for _, between := range []bool{false, true} {
				for _, sibling := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s, away %s, a pass between %v, another film %v", direct, away, between, sibling), func(t *testing.T) {
						b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2")
						besideTheRest(b)
						b.write("t2", ah, "film h")
						if sibling {
							b.write("t2", ag, "film g")
						}
						b.scan(true)
						b.passesLater(3)
						if got := b.readMedia("t1", ah); got != "film h" {
							t.Fatalf("t1 holds %q at %s, want the copy Atoll makes there", got, ah)
						}
						pastTick()
						b.fail = map[string]func(call, name string) error{b.dirs["t1"]: func(call, _ string) error {
							if call == "rename" {
								return syscall.EIO
							}
							return nil
						}}
						b.realClock()
						if err := b.gatedView().Rename(t.Context(), "Shows/A", "Shows/C", false, viewer); err != nil {
							t.Fatal(err)
						}
						b.fail = map[string]func(call, name string) error{}
						if between {
							b.passLater()
						}
						if away == "for a pass" || away == "for two passes" {
							b.gone = map[string]bool{b.dirs["t1"]: true}
						}
						b.realClock()
						if err := b.gatedView().Unlink(t.Context(), ch, viewer); err != nil {
							t.Fatal(err)
						}
						pastTick()
						if away == "after a pass" {
							b.passLater()
							b.gone = map[string]bool{b.dirs["t1"]: true}
						}
						if away == "for a pass" {
							b.pass()
						} else if away != "never" {
							b.passesLater(2)
						}
						b.gone = map[string]bool{}
						restsAsTheDaemon(t, b)
						for _, id := range b.ids() {
							for _, p := range []string{ah, ch} {
								if got := b.readMedia(id, p); got != "absent" {
									t.Errorf("%s holds %q at %s, deleted through the view: %s", id, got, p, b.filesLine())
								}
							}
							if got := b.readMedia(id, cg); sibling && got != "film g" {
								t.Errorf("%s holds %q at %s, want film g: %s", id, got, cg, b.filesLine())
							}
							if got := b.readMedia(id, ag); got != "absent" {
								t.Errorf("%s still holds %q at %s: %s", id, got, ag, b.filesLine())
							}
						}
					})
				}
			}
		}
	}
}

func TestAFilmDeletedBelowAFolderADiskMissedGoesOnceTheTrashTakesIt(t *testing.T) {
	const ah, ch = "Shows/A/h.mkv", "Shows/C/h.mkv"
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2")
	besideTheRest(b)
	b.write("t2", ah, "film h")
	b.scan(true)
	b.passesLater(3)
	pastTick()
	failing := func(only string) {
		b.fail = map[string]func(call, name string) error{b.dirs["t1"]: func(call, name string) error {
			if call == "rename" && (only == "" || name == only) {
				return syscall.EIO
			}
			return nil
		}}
	}
	failing("")
	b.realClock()
	if err := b.gatedView().Rename(t.Context(), "Shows/A", "Shows/C", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail = map[string]func(call, name string) error{}
	b.gone = map[string]bool{b.dirs["t1"]: true}
	b.realClock()
	if err := b.gatedView().Unlink(t.Context(), ch, viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
	b.pass()
	b.gone = map[string]bool{}
	b.realClock()
	b.now += settleNS + 60_000_000_000
	failing("h.mkv")
	out := b.passLater()
	if got := outcomeOf(out, KindFolder, "Shows/A"); got != trash.OutcomeRenamed {
		t.Errorf("the folder's rename ends %q: %+v", got, out.Operations)
	}
	if got := outcomeOf(out, KindTrash, ch); got != trash.OutcomeIOError {
		t.Errorf("the trash of %s ends %q: %+v", ch, got, out.Operations)
	}
	b.fail = map[string]func(call, name string) error{}
	restsAsTheDaemon(t, b)
	for _, id := range b.ids() {
		for _, p := range []string{ah, ch} {
			if got := b.readMedia(id, p); got != "absent" {
				t.Errorf("%s holds %q at %s, deleted through the view: %s", id, got, p, b.filesLine())
			}
		}
	}
	if b.exists("t1", "media/Shows/A") {
		t.Errorf("t1 holds the folder at its old name again: %s", b.filesLine())
	}
}

func TestAFilmDeletedWaitsForTheViewsRenameOfItsFolder(t *testing.T) {
	const ah, ch, cg = "Shows/A/h.mkv", "Shows/C/h.mkv", "Shows/C/g.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, passes := range []int{1, 2} {
			for _, sibling := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, %d passes away, another film %v", direct, passes, sibling), func(t *testing.T) {
					b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2")
					besideTheRest(b)
					b.write("t2", ah, "film h")
					if sibling {
						b.write("t2", "Shows/A/g.mkv", "film g")
					}
					b.scan(true)
					b.passesLater(3)
					pastTick()
					b.realClock()
					if err := b.gatedView().Rename(t.Context(), "Shows/A", "Shows/C", false, viewer); err != nil {
						t.Fatal(err)
					}
					b.exec("UPDATE view_ops SET state = 'planned', disk_id = 't1' WHERE kind = 'rename'")
					pastTick()
					b.realClock()
					if err := b.viewWithout("t1").Unlink(t.Context(), ch, viewer); err != nil {
						t.Fatal(err)
					}
					pastTick()
					b.gone = map[string]bool{b.dirs["t1"]: true}
					b.realClock()
					for range passes {
						b.now += settleNS + 60_000_000_000
						b.passLater()
					}
					b.gone = map[string]bool{}
					for range 2 {
						b.now += settleNS + 60_000_000_000
						dry, out := b.dryPass(), b.passLater()
						for _, p := range []string{ah, ch} {
							if got := outcomeOf(dry, KindTrash, p); got != "" {
								t.Errorf("a dry run lists the trash of %s, %q, while the view's rename is under way", p, got)
							}
							if got := outcomeOf(out, KindTrash, p); got != "" {
								t.Errorf("the trash of %s ends %q while the view's rename is under way", p, got)
							}
						}
					}
					if err := b.gatedView().Reprise(t.Context()); err != nil {
						t.Fatal(err)
					}
					restsAsTheDaemon(t, b)
					for _, id := range b.ids() {
						for _, p := range []string{ah, ch} {
							if got := b.readMedia(id, p); got != "absent" {
								t.Errorf("%s holds %q at %s, deleted through the view: %s", id, got, p, b.filesLine())
							}
						}
						if got := b.readMedia(id, cg); sibling && got != "film g" {
							t.Errorf("%s holds %q at %s, want film g: %s", id, got, cg, b.filesLine())
						}
					}
				})
			}
		}
	}
}

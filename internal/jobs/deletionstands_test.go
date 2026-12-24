package jobs

import (
	"fmt"
	"testing"
)

func TestADeletionThroughTheViewStandsOnADiskThatComesBack(t *testing.T) {
	const ag, ak, cg = "Shows/A/g.mkv", "Shows/A/k.mkv", "Shows/C/g.mkv"
	setup := func(t *testing.T, direct string) *bench {
		b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
		besideTheRest(b)
		for _, id := range b.ids() {
			b.write(id, ag, "film g")
			b.write(id, "Shows/A/f.mkv", "film f")
		}
		b.scan(true)
		b.passesLater(2)
		pastTick()
		b.realClock()
		return b
	}
	act := func(t *testing.T, b *bench, from, to, name string, passes int) {
		t.Helper()
		if from != "" {
			if err := b.gatedView().Rename(t.Context(), from, to, false, viewer); err != nil {
				t.Fatal(err)
			}
		}
		pastTick()
		b.passesLater(passes)
		b.realClock()
		if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
			t.Fatal(err)
		}
		pastTick()
	}
	for _, form := range []struct{ which, from, to, name string }{
		{"folder renamed", "Shows/A", "Shows/C", cg},
		{"file renamed", ag, ak, ak},
		{"not renamed", "", "", ag},
	} {
		for _, passes := range []int{0, 1} {
			for _, direct := range []string{"propagate", "restore"} {
				t.Run(fmt.Sprintf("%s, %d passes between, %s", form.which, passes, direct), func(t *testing.T) {
					b := setup(t, direct)
					act(t, b, form.from, form.to, form.name, passes)
					b.gone = map[string]bool{b.dirs["t3"]: true}
					b.passesLater(4)
					b.gone = map[string]bool{}
					restsAsTheDaemon(t, b)
					b.passesLater(2)
					for _, id := range b.ids() {
						for _, name := range []string{ag, ak, cg} {
							if got := b.readMedia(id, name); got != "absent" {
								t.Errorf("%s holds %q at %s", id, got, name)
							}
						}
					}
					if n := inTrash(b, ag, "deleted") + inTrash(b, ak, "deleted") + inTrash(b, cg, "deleted"); n != 3 {
						t.Errorf("%d copies in the trash, not 3: %s", n, b.filesLine())
					}
				})
			}
		}
	}
	for _, direct := range []string{"propagate", "restore"} {
		for _, saved := range []bool{false, true} {
			t.Run(fmt.Sprintf("deleted during the pass that follows the folder, saved %v, %s", saved, direct), func(t *testing.T) {
				b := setup(t, direct)
				if err := b.gatedView().Rename(t.Context(), "Shows/A", "Shows/C", false, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
				if saved {
					saveThroughView(t, b, "t1", cg, "a save")
					pastTick()
				}
				calls := 20
				b.fail = map[string]func(call, name string) error{b.dirs["t2"]: func(string, string) error {
					if calls--; calls == -1 {
						fail := b.fail
						b.fail = map[string]func(call, name string) error{}
						if err := b.gatedView().Unlink(t.Context(), cg, viewer); err != nil {
							t.Error(err)
						}
						b.fail = fail
					}
					return nil
				}}
				b.passesLater(1)
				b.fail = map[string]func(call, name string) error{}
				if calls >= 0 {
					t.Fatalf("%d calls short of the deletion", calls)
				}
				pastTick()
				b.gone = map[string]bool{b.dirs["t2"]: true}
				b.passesLater(4)
				b.gone = map[string]bool{}
				restsAsTheDaemon(t, b)
				b.passesLater(2)
				for _, id := range b.ids() {
					for _, name := range []string{ag, cg} {
						if got := b.readMedia(id, name); got != "absent" {
							t.Errorf("%s holds %q at %s: %s", id, got, name, b.filesLine())
						}
					}
				}
			})
		}
	}
	t.Run("moved by its user to another name", func(t *testing.T) {
		const kept = "Films/kept.mkv"
		b := setup(t, "propagate")
		act(t, b, "Shows/A", "Shows/C", cg, 1)
		b.gone = map[string]bool{b.dirs["t3"]: true}
		b.passesLater(4)
		b.mkdir("t3", "Films")
		b.rename("t3", cg, kept)
		b.gone = map[string]bool{}
		restsAsTheDaemon(t, b)
		b.passesLater(2)
		for _, id := range b.ids() {
			if got := b.readMedia(id, kept); got != "film g" {
				t.Errorf("%s holds %q at %s: %s", id, got, kept, b.filesLine())
			}
			if got := b.readMedia(id, cg); got != "absent" {
				t.Errorf("%s holds %q at %s", id, got, cg)
			}
		}
	})
}

func TestACopyLeftAtItsOldNameThenRemovedDeletesNothingTheViewRenamed(t *testing.T) {
	const from, to = "Shows/A/g.mkv", "Films/h.mkv"
	for _, over := range []bool{false, true} {
		for _, then := range []string{"edited", "touched", "left"} {
			for _, before := range []int{0, 1} {
				for _, away := range []bool{false, true} {
					for _, direct := range []string{"propagate", "restore"} {
						t.Run(fmt.Sprintf("over a file %v, %s, %d passes between, away %v, %s", over, then, before, away, direct), func(t *testing.T) {
							b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
							besideTheRest(b)
							b.write("t3", from, "film g")
							b.mkdir("t3", "Films")
							if over {
								b.write("t3", to, "film h")
							}
							b.scan(true)
							b.passesLater(2)
							pastTick()
							b.realClock()
							left := ""
							for _, id := range []string{"t1", "t2"} {
								if b.readMedia(id, from) == "film g" {
									left = id
								}
							}
							if left == "" {
								t.Fatalf("no copy of the film: %s", b.filesLine())
							}
							if err := b.gatedView().Rename(t.Context(), from, to, false, viewer); err != nil {
								t.Fatal(err)
							}
							if b.readMedia("t3", to) != "film g" || b.readMedia(left, from) != "film g" {
								t.Fatalf("the view renamed another copy: %s", b.filesLine())
							}
							pastTick()
							b.remove(left, from)
							want := "film g"
							switch then {
							case "edited":
								want = "film g, edited"
								b.write("t3", to, want)
							case "touched":
								b.touch("t3", to, 1_700_000_000_000_000_000)
							}
							pastTick()
							if away {
								b.passesLater(before)
								b.gone = map[string]bool{b.dirs["t3"]: true}
								b.passesLater(4)
								b.gone = map[string]bool{}
							}
							restsAsTheDaemon(t, b)
							b.passesLater(2)
							held := 0
							for _, id := range b.ids() {
								if got := b.readMedia(id, from); got != "absent" {
									t.Errorf("%s holds %q at %s", id, got, from)
								}
								if got := b.readMedia(id, to); got == want {
									held++
								} else if got != "absent" {
									t.Errorf("%s holds %q at %s", id, got, to)
								}
							}
							if held != 2 {
								t.Errorf("%d disks hold the film at %s, not 2: %s", held, to, b.filesLine())
							}
						})
					}
				}
			}
		}
	}
}

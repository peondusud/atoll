package jobs

import (
	"fmt"
	"strings"
	"testing"
)

func TestWhatTheViewDidOnADiskLostIsCarriedOutOnce(t *testing.T) {
	for _, tc := range []struct{ name, acts, want string }{
		{"a save renamed, then its name taken", "save Films/h.mkv; mv Films/h.mkv Shows/z.mkv; mv Shows/h.mkv Films/h.mkv",
			"Films/h.mkv=the show; Shows/z.mkv=saved"},
		{"a film renamed, then its name taken", "mv Films/h.mkv Shows/z.mkv; mv Shows/h.mkv Films/h.mkv",
			"Films/h.mkv=the show; Shows/z.mkv=the film"},
		{"a save deleted, then its name taken", "save Films/h.mkv; rm Films/h.mkv; mv Shows/h.mkv Films/h.mkv",
			"Films/h.mkv=the show"},
		{"a film deleted, then its name taken", "rm Films/h.mkv; mv Shows/h.mkv Films/h.mkv",
			"Films/h.mkv=the show"},
		{"a film renamed, its name taken, then deleted at its new one",
			"mv Films/h.mkv Shows/z.mkv; mv Shows/h.mkv Films/h.mkv; rm Shows/z.mkv", "Films/h.mkv=the show"},
	} {
		for _, how := range []string{"failed", "retired"} {
			t.Run(tc.name+", "+how, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
				for _, id := range b.ids() {
					b.write(id, "rest.mkv", "the rest")
					b.write(id, "Other/k.mkv", "kept")
				}
				b.write("t3", "Films/h.mkv", "the film")
				b.write("t3", "Shows/h.mkv", "the show")
				b.scan(true)
				settlesThroughView(t, b)
				for _, act := range strings.Split(tc.acts, "; ") {
					pastTick()
					f := strings.Fields(act)
					var err error
					switch f[0] {
					case "save":
						on := "t1"
						if b.exists(on, "media/"+f[1]) {
							on = "t2"
						}
						saveThroughView(t, b, on, f[1], "saved")
					case "mv":
						err = b.gatedView().Rename(t.Context(), f[1], f[2], false, viewer)
					case "rm":
						err = b.gatedView().Unlink(t.Context(), f[1], viewer)
					}
					if err != nil {
						t.Fatalf("%s: %v", act, err)
					}
				}
				pastTick()
				b.neverReadAgain(how, "t3")
				restsAsTheDaemon(t, b, "t3")
				b.passesLater(2)

				for _, w := range strings.Split(tc.want, "; ") {
					name, text, _ := strings.Cut(w, "=")
					for _, id := range []string{"t1", "t2"} {
						if got := b.readMedia(id, name); got != text {
							t.Errorf("%s holds %q at %s, want %q: %s", id, got, name, text, b.filesLine())
						}
					}
				}
				if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL"); n != 0 {
					t.Errorf("%d operations of the view still open", n)
				}
			})
		}
	}
}

func TestAFilmRenamedToADeletedOnesNameStaysWhereItsDiskIsLostDuringThePass(t *testing.T) {
	const name, from = "Films/h.mkv", "Shows/h.mkv"
	for _, calls := range []int{0, 5, 15, 25} {
		for _, how := range []string{"failed", "retired"} {
			t.Run(fmt.Sprintf("after %d calls, %s", calls, how), func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
				for _, id := range b.ids() {
					b.write(id, "rest.mkv", "the rest")
					b.write(id, "Films/k.mkv", "kept")
					b.write(id, "Shows/k.mkv", "kept too")
				}
				for _, id := range []string{"t1", "t2"} {
					b.write(id, name, "the film")
					b.write(id, from, "the show")
				}
				b.scan(true)
				settlesThroughView(t, b)
				pastTick()
				if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
				if err := b.gatedView().Rename(t.Context(), from, name, false, viewer); err != nil {
					t.Fatal(err)
				}
				pastTick()
				b.passesLater(1)
				left := calls
				b.fail = map[string]func(call, name string) error{b.dirs["t1"]: func(string, string) error {
					if left--; left < 0 {
						b.gone = map[string]bool{b.dirs["t1"]: true}
					}
					return nil
				}}
				b.passesLater(1)
				if left >= 0 {
					t.Fatalf("the pass made %d calls on t1", calls-left)
				}
				b.fail, b.gone = map[string]func(call, name string) error{}, map[string]bool{}
				b.neverReadAgain(how, "t1")
				restsAsTheDaemon(t, b, "t1")
				b.passesLater(2)
				for _, id := range []string{"t2", "t3"} {
					if got := b.readMedia(id, name); got != "the show" {
						t.Errorf("%s holds %q at %s: %s", id, got, name, b.filesLine())
					}
				}
			})
		}
	}
}

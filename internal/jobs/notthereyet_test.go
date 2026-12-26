package jobs

import (
	"errors"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/view/writer"
)

func TestAFilmBelowAFolderItsDiskMissedIsBusyUntilAPassMovesIt(t *testing.T) {
	const ah, ch, cz = "Shows/A/h.mkv", "Shows/C/h.mkv", "Shows/C/z.mkv"
	for _, act := range []string{"deleted", "renamed"} {
		t.Run(act, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2")
			besideTheRest(b)
			b.write("t2", ah, "film h")
			b.scan(true)
			b.passesLater(3)
			pastTick()
			b.fail = map[string]func(call, name string) error{b.dirs["t2"]: func(call, _ string) error {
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
			do := func() error {
				b.realClock()
				if act == "deleted" {
					return b.gatedView().Unlink(t.Context(), ch, viewer)
				}
				return b.gatedView().Rename(t.Context(), ch, cz, false, viewer)
			}
			if got := b.presented(ch); got == "" {
				t.Fatalf("the view lists nothing at %s", ch)
			}
			if err := do(); !errors.Is(err, writer.ErrNotThere) {
				t.Fatalf("%v, want %v", err, writer.ErrNotThere)
			}
			pastTick()
			b.passesLater(2)
			if err := do(); err != nil {
				t.Fatalf("after a pass: %v", err)
			}
			pastTick()
			restsAsTheDaemon(t, b)
			want := map[string]string{ah: "absent", ch: "absent", cz: "film h"}
			if act == "deleted" {
				want[cz] = "absent"
			}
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

package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

func TestNamesTheViewExchangedOnADiskLostLeaveNothingOpen(t *testing.T) {
	const f, a, z = "Films/h.mkv", "Shows/h.mkv", "Shows/z.mkv"
	type act struct{ do, from, to string }
	for _, tc := range []struct {
		name string
		lost string
		acts []act
		want map[string]string
	}{
		{"set aside, then back over the one that took its name", "t3", []act{{"mv", f, z}, {"mv", a, f}, {"mv", z, f}}, map[string]string{f: "film f"}},
		{"the same, the other way", "t3", []act{{"mv", a, z}, {"mv", f, a}, {"mv", z, a}}, map[string]string{a: "film a"}},
		{"deleted, saved, then renamed onto the other", "t3", []act{{"rm", f, ""}, {"save", f, "t3"}, {"mv", f, a}}, map[string]string{a: "film a"}},
		{"deleted, saved on another disk, then renamed", "t1", []act{{"rm", a, ""}, {"save", a, "t1"}, {"mv", a, f}}, map[string]string{f: "film f"}},
		{"a save renamed onto the other and back", "t3", []act{{"save", f, "t3"}, {"mv", f, a}, {"mv", a, f}}, map[string]string{f: "film f", a: "film a"}},
		{"the same on another disk", "t1", []act{{"save", a, "t1"}, {"mv", a, f}, {"mv", f, a}}, map[string]string{f: "film f", a: "film a"}},
		{"renamed onto the other, saved there, then back", "t2", []act{{"mv", f, a}, {"save", a, "t2"}, {"mv", a, f}}, map[string]string{f: "film f"}},
		{"the same, the other way, on another disk", "t1", []act{{"mv", a, f}, {"save", f, "t1"}, {"mv", f, a}}, map[string]string{a: "film a"}},
	} {
		for _, then := range []string{"failed", "retired"} {
			t.Run(tc.name+", "+then, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
				for _, id := range b.ids() {
					b.write(id, "rest.mkv", "the rest")
					b.write(id, "Films/k.mkv", "kept")
					b.write(id, "Shows/k.mkv", "kept too")
				}
				b.write("t3", f, "film f")
				b.write("t3", a, "film a")
				b.scan(true)
				settlesThroughView(t, b)
				at := func(name string) string {
					return b.text("SELECT c.disk_id FROM files f JOIN copies c ON c.file_id = f.id WHERE f.lpath = CAST(? AS BLOB) AND c.disk_id <> 't3'", name)
				}
				if at(f) != "t1" || at(a) != "t2" {
					t.Fatalf("the replica of %s is on %s, of %s on %s, want t1 and t2", f, at(f), a, at(a))
				}

				for _, act := range tc.acts {
					pastTick()
					var err error
					switch act.do {
					case "mv":
						err = b.gatedView().Rename(t.Context(), act.from, act.to, false, viewer)
					case "rm":
						err = b.gatedView().Unlink(t.Context(), act.from, viewer)
					default:
						saveThroughView(t, b, act.to, act.from, "a save")
					}
					if err != nil {
						t.Fatalf("%+v: %v", act, err)
					}
				}
				b.gone = map[string]bool{b.dirs[tc.lost]: true}
				b.passesLater(2)
				b.gone = map[string]bool{}
				b.neverReadAgain(then, tc.lost)
				restsAsTheDaemon(t, b, tc.lost)
				for _, path := range []string{f, a, z} {
					n := 0
					for _, id := range b.ids() {
						if id == tc.lost {
							continue
						}
						switch got := b.readMedia(id, path); got {
						case "absent":
						case tc.want[path]:
							n++
						default:
							t.Errorf("%s holds %q at %s, want %q: %s", id, got, path, tc.want[path], b.filesLine())
						}
					}
					want := 0
					if tc.want[path] != "" {
						want = 2
					}
					if n != want {
						t.Errorf("%d copies at %s, want %d: %s", n, path, want, b.filesLine())
					}
				}
				if n := b.count("SELECT count(*) FROM view_ops WHERE state = ? AND taken_ns IS NULL", catalog.OpDone); n != 0 {
					t.Errorf("%d operations of the view still open", n)
				}
			})
		}
	}
}

func TestAFilmThatADiskLostHeldAloneStaysKnown(t *testing.T) {
	const f, a, z = "Films/h.mkv", "Shows/h.mkv", "Shows/z.mkv"
	for _, last := range []string{f, z} {
		for _, then := range []string{"failed", "retired"} {
			t.Run("renamed over another, then to "+last+", "+then, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n", "t1", "t2", "t3")
				for _, id := range b.ids() {
					b.write(id, "Films/k.mkv", "kept")
					b.write(id, "Shows/k.mkv", "kept too")
					b.write(id, a, "film a")
				}
				b.write("t3", f, "film f")
				b.scan(true)
				settlesThroughView(t, b)
				for _, to := range []string{a, last} {
					from := f
					if to == last {
						from = a
					}
					pastTick()
					if err := b.gatedView().Rename(t.Context(), from, to, false, viewer); err != nil {
						t.Fatal(err)
					}
				}
				b.neverReadAgain(then, "t3")
				restsAsTheDaemon(t, b, "t3")
				if got := b.text("SELECT state FROM files WHERE lpath = CAST(? AS BLOB)", f); got != "unavailable" {
					t.Errorf("the film the disk lost held alone reads %q, want unavailable: %s", got, b.filesLine())
				}
				if b.readMedia("t1", a) != "film a" || b.readMedia("t2", a) != "film a" {
					t.Errorf("the film it had replaced: t1 holds %q, t2 %q", b.readMedia("t1", a), b.readMedia("t2", a))
				}
				if n := b.count("SELECT count(*) FROM view_ops WHERE state = ? AND taken_ns IS NULL", catalog.OpDone); n != 0 {
					t.Errorf("%d operations of the view still open", n)
				}
			})
		}
	}
}

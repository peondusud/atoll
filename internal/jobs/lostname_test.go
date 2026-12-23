package jobs

import (
	"fmt"
	"testing"
)

// The name of a file that only a disk lost for good held, taken since by another file: a new one written there, or one
// renamed there, directly or through the view. The name is the file's that stands there, and the row of the one lost goes
// (specs.md §15.12; flaw 138 and observation 32 of conformance/models/README.md). Before, a file renamed there kept its
// old name in the catalog for good, path-taken at each pass, the view presenting it at neither name, and a new one was
// in conflict with the file nobody can read again.
func TestANameOnlyALostDiskHeldIsTheNextFilesThere(t *testing.T) {
	const name, other = "B/h.mkv", "F/g.mkv"
	for _, how := range []string{"failed", "retired"} {
		for _, act := range []struct {
			name, text string
			moved      bool
			do         func(t *testing.T, b *bench)
		}{
			{"a new file", "another film", false, func(_ *testing.T, b *bench) { b.write("t1", name, "another film") }},
			{"a new file of the same size", "FILM H", false, func(_ *testing.T, b *bench) { b.write("t1", name, "FILM H") }},
			{"a new file through the view", "another film", false, func(t *testing.T, b *bench) { saveThroughView(t, b, "t1", name, "another film") }},
			{"a file renamed on one disk", "film g", true, func(_ *testing.T, b *bench) { b.rename("t1", other, name) }},
			{"a file renamed on each", "film g", true, func(_ *testing.T, b *bench) {
				b.rename("t1", other, name)
				b.rename("t2", other, name)
			}},
			{"a file renamed through the view", "film g", true, func(t *testing.T, b *bench) {
				if err := b.gatedView().Rename(t.Context(), other, name, false, viewer); err != nil {
					t.Fatal(err)
				}
			}},
		} {
			t.Run(fmt.Sprintf("%s, %s", how, act.name), func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
				for _, id := range b.ids() {
					b.write(id, "rest.mkv", "the rest")
				}
				b.write("t3", name, "film h")
				b.write("t1", "B/z.mkv", "film z")
				b.write("t1", other, "film g")
				b.write("t2", other, "film g")
				b.scan(true)
				// Its disk goes before a copy of it is made elsewhere.
				b.gone[b.dirs["t3"]] = true
				b.pass()
				b.gone = map[string]bool{}
				b.neverReadAgain(how, "t3")
				settlesThroughView(t, b)
				pastTick()
				act.do(t, b)
				pastTick()
				restsAsTheDaemon(t, b)
				if got := b.text("SELECT group_concat(state) FROM files WHERE CAST(lpath AS TEXT) = '" + name + "'"); got != "ok" {
					t.Errorf("%s is %s: %s", name, got, b.filesLine())
				}
				for _, id := range []string{"t1", "t2"} {
					if got := b.readMedia(id, name); got != act.text {
						t.Errorf("%s holds %q at %s, want %q", id, got, name, act.text)
					}
					if got, want := b.readMedia(id, other), map[bool]string{true: "absent", false: "film g"}[act.moved]; got != want {
						t.Errorf("%s holds %q at %s, want %q", id, got, other, want)
					}
				}
				if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = 'done'"); n != 0 {
					t.Errorf("%d operations of the view not taken in", n)
				}
			})
		}
	}
}

// A folder or a symbolic link made through the view at the name of a file that only a disk lost for good held: the view's
// operation is taken in, and what the disk took along is still told (flaw 138's third form). Before, a folder made there
// was never taken in, and a folder's rename above that name answered EXDEV for good.
func TestAFolderOrALinkMadeAtANameOnlyALostDiskHeldIsTakenIn(t *testing.T) {
	const name = "B/h.mkv"
	for _, kind := range []string{"folder", "link"} {
		t.Run(kind, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				b.write(id, "rest.mkv", "the rest")
			}
			b.write("t3", name, "film h")
			b.write("t1", "B/z.mkv", "film z")
			b.scan(true)
			b.gone[b.dirs["t3"]] = true
			b.pass()
			b.gone = map[string]bool{}
			b.neverReadAgain("retired", "t3")
			settlesThroughView(t, b)
			pastTick()
			var err error
			if kind == "folder" {
				_, err = b.gatedView().Mkdir(t.Context(), name, 0o755, viewer)
			} else {
				_, err = b.gatedView().Symlink(t.Context(), "nowhere", name, viewer)
			}
			if err != nil {
				t.Fatal(err)
			}
			pastTick()
			restsAsTheDaemon(t, b)
			if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL"); n != 0 {
				t.Errorf("%d operations of the view not taken in", n)
			}
			if got := b.text("SELECT state FROM files WHERE lpath = CAST('" + name + "' AS BLOB)"); got != "unavailable" {
				t.Errorf("the file lost there is %s", got)
			}
		})
	}
}

package jobs

import (
	"fmt"
	"testing"
)

func TestAFilmReplacedThenRenamedIsStillItsFilm(t *testing.T) {
	const f, g = "Films/f.mkv", "Shows/g.mkv"
	view := func(b *bench) {
		b.realClock()
		pastTick()
	}
	replace := func(b *bench, id, name, text string) {
		pastTick()
		b.write(id, name+".new", text)
		b.rename(id, name+".new", name)
	}
	for _, tc := range []struct {
		name   string
		on     []string
		disk   string
		save   func(t *testing.T, b *bench, name, text string)
		rename func(t *testing.T, b *bench)
	}{
		{
			"through Atoll's own view", []string{"t1", "t2"}, "t3",
			func(t *testing.T, b *bench, name, text string) { view(b); saveThroughView(t, b, "t3", name, text) },
			func(t *testing.T, b *bench) { view(b); actThroughView(t, b, viewAct{f, g}) },
		},
		{
			"through its own view, on a disk that held it", []string{"t1", "t2"}, "t1",
			func(t *testing.T, b *bench, name, text string) { view(b); saveThroughView(t, b, "t1", name, text) },
			func(t *testing.T, b *bench) { view(b); actThroughView(t, b, viewAct{f, g}) },
		},
		{
			"through mergerfs", []string{"t1", "t2"}, "t3",
			func(t *testing.T, b *bench, name, text string) {
				replace(b, "t3", name, text)
				for _, id := range []string{"t1", "t2"} {
					if b.exists(id, "media/"+name) {
						b.remove(id, name)
					}
				}
			},
			func(t *testing.T, b *bench) {
				for _, id := range b.ids() {
					if b.exists(id, "media/"+f) {
						b.rename(id, f, g)
					}
				}
			},
		},
		{
			"directly on one disk", []string{"t1", "t2"}, "t2",
			func(t *testing.T, b *bench, name, text string) { replace(b, "t2", name, text) },
			func(t *testing.T, b *bench) { b.rename("t2", f, g) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := filmsBench(t, "replicas = 1", "propagate", map[string][]string{f: tc.on}, f)
			tc.save(t, b, f, "a better version")
			b.passesLater(4)
			b.holdsEverywhere(f, "a better version", 2)
			tc.rename(t, b)
			b.passesLater(4)
			b.holdsEverywhere(g, "a better version", 2)
			if n := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE CAST(f.lpath AS TEXT) = '" + g + "'"); n != 2 {
				t.Errorf("%d copies of the film once renamed, not 2: %s", n, b.filesLine())
			}
			tc.save(t, b, g, "the best version of all")
			b.passesLater(4)
			b.holdsEverywhere(g, "the best version of all", 2)
			if got := b.readMedia(tc.disk, g); got != "the best version of all" {
				t.Errorf("%s holds %q", tc.disk, got)
			}
			if n := b.count("SELECT count(*) FROM files WHERE state <> 'ok'"); n != 0 {
				t.Errorf("%d files not ok: %s", n, b.filesLine())
			}
		})
	}
}

func TestACopyNoReadEverVerifiedStaysSetAsideOnceRenamed(t *testing.T) {
	const f, g = "Films/f.mkv", "Shows/g.mkv"
	b := filmsBench(t, "replicas = 1", "propagate", map[string][]string{f: {"t1", "t2"}}, f)
	pastTick()
	b.write("t3", f, "the older "+f)
	b.passesLater(2)
	b.rename("t3", f, g)
	b.passesLater(4)
	if got := b.text("SELECT COALESCE(verify_began_ns, 'never') FROM copies WHERE disk_id = 't3' AND created_by = 'user' AND file_id = (SELECT id FROM files WHERE lpath = ?)", []byte(g)); got != "never" {
		t.Fatalf("a read verified the copy brought: %s", got)
	}
	b.write("t3", g, "a write into it.")
	b.passesLater(4)
	if got := b.text("SELECT state FROM files WHERE lpath = ?", []byte(g)); got != "conflict" {
		t.Errorf("the film is %s once the copy never read was written into: %s", got, b.filesLine())
	}
}

func TestAFilmReplacedThenRenamedThenDeletedThroughTheViewIsGone(t *testing.T) {
	const f, g = "Films/f.mkv", "Shows/g.mkv"
	for _, before := range []int{0, 1, 4} {
		t.Run(fmt.Sprintf("%d passes before", before), func(t *testing.T) {
			b := filmsBench(t, "settle = \"0s\"\nreplicas = 1", "propagate", map[string][]string{f: {"t1", "t2"}}, f)
			pastTick()
			saveThroughView(t, b, "t3", f, "a better version")
			b.passesLater(4)
			b.realClock()
			pastTick()
			actThroughView(t, b, viewAct{f, g})
			b.passesLater(before)
			b.realClock()
			pastTick()
			actThroughView(t, b, viewAct{g, ""})
			settlesThroughView(t, b, f, g)
			if n := b.count("SELECT count(*) FROM files WHERE CAST(lpath AS TEXT) IN ('" + f + "', '" + g + "')"); n != 0 {
				t.Errorf("%d files still in the catalog: %s", n, b.filesLine())
			}
		})
	}
}

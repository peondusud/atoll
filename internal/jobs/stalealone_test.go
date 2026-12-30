package jobs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAFilmSavedOverItsOlderVersionAloneIsAModification(t *testing.T) {
	for name, save := range map[string]func(b *bench, text string){
		"saved anew": func(b *bench, text string) {
			b.write("t2", "g.mkv.tmp", text)
			b.remove("t1", "g.mkv")
			if err := os.Rename(filepath.Join(b.dirs["t2"], "media", "g.mkv.tmp"), filepath.Join(b.dirs["t2"], "media", "g.mkv")); err != nil {
				b.t.Fatal(err)
			}
		},
		"written in place": func(b *bench, text string) {
			b.remove("t1", "g.mkv")
			b.write("t2", "g.mkv", text)
		},
	} {
		for _, text := range []string{"version three, longer", "version 3"} {
			t.Run(name+", "+text, func(t *testing.T) {
				b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
				b.write("t1", "g.mkv", "version 1")
				b.write("t2", "g.mkv", "version 1")
				b.scan(true)
				b.passesLater(2)
				pastTick()
				b.gone[b.dirs["t2"]] = true
				b.write("t1", "g.mkv", "version 2")
				b.pass()
				if got := b.text("SELECT group_concat(disk_id || ' ' || state, ', ') FROM (SELECT * FROM copies ORDER BY disk_id)"); got != "t1 ok, t2 stale" && got != "t1 ok, t2 stale, t3 ok" {
					t.Fatalf("once version 2 is in: %s", got)
				}
				for _, id := range []string{"t3"} {
					if b.readMedia(id, "g.mkv") != "absent" {
						b.remove(id, "g.mkv")
					}
				}
				delete(b.gone, b.dirs["t2"])
				pastTick()
				save(b, text)
				pastTick()
				b.passesLater(4)
				if got := b.text("SELECT state FROM files"); got != "ok" || b.readMedia("t2", "g.mkv") != text {
					t.Errorf("the film is %s, %q on t2", got, b.readMedia("t2", "g.mkv"))
				}
				if n := b.count("SELECT count(*) FROM copies WHERE state IN ('ok', 'surplus')"); n != 2 {
					t.Errorf("%d copies, want 2: %s", n, b.holders("g.mkv"))
				}
			})
		}
	}
}

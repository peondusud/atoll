package jobs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAFilmKeepsItsNameWhenAPassRenamesTheFolderItLeft(t *testing.T) {
	for _, away := range []string{"t1", "t2", "t3"} {
		t.Run(away, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nreplicas = 2\n", "t1", "t2", "t3")
			for name, text := range map[string]string{"A/h.mkv": "the film h", "B/h.mkv": "the longer film h of B", "B/g.mkv": "g of B", "Z/k.mkv": "k"} {
				b.write("t1", name, text)
			}
			b.scan(true)
			b.passesLater(3)
			b.gone[b.dirs[away]] = true
			b.passesLater(1)
			for _, move := range [][2]string{{"B/h.mkv", "A/h.mkv"}, {"B", "C"}} {
				for _, id := range b.ids() {
					if id != away {
						b.rename(id, move[0], move[1])
					}
				}
				b.passesLater(2)
			}
			delete(b.gone, b.dirs[away])
			b.passesLater(4)
			b.wantOnEach(b.ids(), map[string]string{"A/h.mkv": "the longer film h of B", "B/h.mkv": "absent", "C/h.mkv": "absent", "C/g.mkv": "g of B"})
			for _, id := range b.ids() {
				if _, err := os.Stat(filepath.Join(b.dirs[id], "media", "B")); err == nil {
					t.Errorf("%s holds the folder B again", id)
				}
			}
			if out := b.pass(); len(out.Decisions)+len(out.Operations) > 0 {
				t.Errorf("a pass after them does %v %v", out.Decisions, out.Operations)
			}
		})
	}
}

package jobs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/watch"
)

func TestAPassGivenANameKeepsClearOfACopyLeftThere(t *testing.T) {
	for _, tc := range []struct{ name, left, made, link string }{
		{"at the name", "Films/h.mkv", "Films/h.mkv", "Films/n.mkv"},
		{"above the name", "Films/h", "Films/h/e01.mkv", "Films/n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
			for _, id := range b.ids() {
				b.write(id, "Films/rest.mkv", "the rest")
			}
			b.write("t1", tc.left, "film h")
			b.write("t2", tc.left, "film h")
			b.scan(true)
			b.passesLater(2)
			if err := os.Symlink("elsewhere", filepath.Join(b.dirs["t1"], "media", tc.link)); err != nil {
				t.Fatal(err)
			}
			b.rename("t2", tc.left, tc.link)
			b.realClock()
			pastTick()
			b.passesLater(2)
			if n := b.count("SELECT count(*) FROM copies WHERE disk_id = 't1' AND old_lpath = CAST('" + tc.left + "' AS BLOB)"); n != 1 {
				t.Fatalf("%d copies left at %s on t1: %s", n, tc.left, b.filesLine())
			}

			b.write("t3", tc.made, "a new film")
			pastTick()
			p := newPass(b.db, b.config, b, true, nil, nil)
			p.scope = Scope{}
			p.scope.Add("t3", []watch.Named{{Path: tc.made}})
			out, err := p.run(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for _, o := range out.Operations {
				if o.Kind == "replicate" && (o.Path != tc.made || o.Disk != "t2" || o.Outcome != OutcomeReplicated) {
					t.Errorf("%+v, want its replica on t2", o)
				}
			}
			if got := b.readMedia("t2", tc.made); got != "a new film" {
				t.Errorf("t2 holds %q at %s: %+v", got, tc.made, out.Operations)
			}
		})
	}
}

package jobs

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/solver"
	"github.com/peondusud/atoll/internal/trash"
	"github.com/peondusud/atoll/internal/watch"
)

// What a page takes from the ones before it, whatever brings two files that want one name to two pages: a dry run counts
// a name an earlier page gave as taken, as a pass's rows say, and a file an earlier page decided is not decided again
// for a name this page's want too (specs.md §15.12; conformance/models/README.md, flaws 98 and 100).
func TestAPageTakesWhatAnEarlierOneDecidedAsDone(t *testing.T) {
	const b1, z, c, d = "Films/b.mkv", "Films/z.mkv", "Films/c.mkv", "Films/d.mkv"
	for _, tc := range []struct {
		name    string
		to      string
		earlier func(p *pass, files map[string]*catalog.FileRow)
		want    []Decision
	}{
		{"nothing decided before", c, func(*pass, map[string]*catalog.FileRow) {}, []Decision{{Path: b1, Kind: "deleted"}, {Path: z, Kind: "deleted"}}},
		{"the name given", c, func(p *pass, _ map[string]*catalog.FileRow) { p.landed[c] = true }, []Decision{{Path: b1, Kind: "path-taken", To: c}, {Path: z, Kind: "path-taken", To: c}}},
		{"the other decided", c, func(p *pass, files map[string]*catalog.FileRow) { p.done[files[z].ID] = true }, []Decision{{Path: b1, Kind: "renamed", To: c}}},
		{"the holder not decided, which gives way", d, func(*pass, map[string]*catalog.FileRow) {}, []Decision{{Path: b1, Kind: "deleted"}}},
		{"the holder decided", d, func(p *pass, files map[string]*catalog.FileRow) { p.done[files[d].ID] = true }, []Decision{{Path: b1, Kind: "path-taken", To: d}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range b.ids() {
				b.write(id, b1, "film b")
				b.write(id, z, "film z")
			}
			b.write("t2", d, "film d")
			b.scan(true)
			files := map[string]*catalog.FileRow{}
			for _, path := range []string{b1, z, d} {
				f, err := catalog.FileAt(t.Context(), b.db, path)
				if err != nil {
					t.Fatal(err)
				}
				files[path] = f
			}
			p := newPass(b.db, b.config, b, false, nil, nil)
			session, err := trash.Open(t.Context(), b.db, b.config, b, false)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			p.session = session
			p.walked = map[string]bool{"t1": true, "t2": true}
			p.seen = map[string][]watch.CopySeen{
				"t1": {{FileID: files[b1].ID, Verdict: solver.VerdictMoved, Target: tc.to}},
				"t2": {{FileID: files[z].ID, Verdict: solver.VerdictMoved, Target: c}},
			}
			p.indexMoves()
			p.direct = "propagate"
			positions, err := p.positions(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			tc.earlier(p, files)
			if err := p.decidePage(t.Context(), []catalog.FileRow{*files[b1]}, positions); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(p.out.Decisions, tc.want) {
				t.Errorf("the page decides %+v, want %+v", p.out.Decisions, tc.want)
			}
		})
	}
}

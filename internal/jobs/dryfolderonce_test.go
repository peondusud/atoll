package jobs

import (
	"slices"
	"testing"
)

// A dry run lists the folders' renames a pass makes, and no other (listOn; specs.md §15.12; observation 4 of
// 2026-12-05, the maintainer's remedy, one-per-name). A user renames one folder to two names on two disks: the pass
// renames the third disk's folder once, to the first, and finds no folder there for the second. A user renames two
// folders to one name on two disks: the pass renames the third disk's first folder, by name, and finds the name taken
// for the second, whose copies follow one by one; whichever disk's rename the pass reads first. Each disk renames another folder too, which the pass
// renames, and a dry run lists, past a rename it finds done or a name taken.
func TestADryRunListsTheFoldersRenamesThePassMakes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		t1, t2 [2]string // each disk's rename, from and to below Other/
	}{
		{"one folder to two names", [2]string{"D", "E"}, [2]string{"D", "F"}},
		{"two folders to one name, the first on t1", [2]string{"A", "X"}, [2]string{"B", "X"}},
		{"two folders to one name, the first on t2", [2]string{"B", "X"}, [2]string{"A", "X"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2", "t3")
			for _, id := range []string{"t1", "t2", "t3"} {
				for _, folder := range []string{tc.t1[0], tc.t2[0], "V", "Z"} {
					if !b.exists(id, "media/Other/"+folder+"/"+folder+".mkv") {
						b.write(id, "Other/"+folder+"/"+folder+".mkv", "film "+folder)
					}
				}
			}
			b.scan(true)
			b.now += 60_000_000_000
			b.rename("t1", "Other/"+tc.t1[0], "Other/"+tc.t1[1])
			b.rename("t2", "Other/"+tc.t2[0], "Other/"+tc.t2[1])
			b.rename("t1", "Other/Z", "Other/W")
			b.rename("t2", "Other/V", "Other/U")
			b.pass()
			b.now += 60_000_000_000
			moves := func(out *Outcome) []string {
				var list []string
				for _, op := range out.Operations {
					if (op.Kind == KindFolder || op.Kind == KindRename) && op.Outcome != OutcomeUnavailable {
						list = append(list, op.Disk+" "+op.Kind+" "+op.Path+" > "+op.To)
					}
				}
				slices.Sort(list)
				return list
			}
			dry := moves(b.dryPass())
			real := moves(b.pass())
			if len(real) == 0 || !slices.Equal(dry, real) {
				t.Errorf("the dry run lists %q, the pass makes %q", dry, real)
			}
		})
	}
}

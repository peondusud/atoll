//go:build flaws

package jobs

import (
	"slices"
	"testing"
)

// Flaw 44 of conformance/models/README.md, its cases at the old name, open: a folder's rename back through the view made
// on t1 alone, t2 missing it, then a folder or a file the view makes at the rename back's old name. Shows/D on t1 and t2
// with two files; the view renames Shows/D to Shows/E on both disks, then back, made on t1 alone (renameBackOnT1); then
// the view makes Shows/E, on t1. Flaw 44's remedy of 2026-12-05, "wait then follow", takes a disk that missed a rename
// back, and the later renames that carried it on, to the chain's end (TestALaterRenameOfTheViewCarriesOnARenameBackADiskMissed);
// a folder or a file made at its old name is no rename, and leaves the rename back to no disk: t1, which made it and
// holds a folder at its old name again, reads as a user who undid it there (madeOn, "holder-keys"), and a folder made
// there takes the files back to Shows/E on both disks, against the rename back; a file made there leaves t2's copies at
// Shows/E beside it, and two operations of the view never taken in. Nothing is lost. The model has no folder or file
// the view makes. It fails until the maintainer's remedy is in.
func TestFlawALaterOperationOfTheViewAtTheNamesOfARenameBackADiskMissed(t *testing.T) {
	for _, tc := range []struct {
		name  string
		later func(t *testing.T, b *bench)
		want  []string // the files the catalog holds, and each disk at their names
		extra []string // other paths the catalog holds
	}{
		{"a folder made at its old name", func(t *testing.T, b *bench) {
			t.Helper()
			if _, err := b.viewOf().Mkdir(t.Context(), "Shows/E", 0o755, viewer); err != nil {
				t.Fatal(err)
			}
		}, []string{"Shows/D/e1.mkv", "Shows/D/e2.mkv"}, nil},
		{"a file made at its old name", func(t *testing.T, b *bench) {
			t.Helper()
			f, _, err := b.viewOf().Create(t.Context(), "Shows/E", 0o644, viewer)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.WriteAt([]byte("a file"), 0); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		}, []string{"Shows/D/e1.mkv", "Shows/D/e2.mkv"}, []string{"Shows/E"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/D/e1.mkv", "the episode")
				b.write(id, "Shows/D/e2.mkv", "the second episode")
			}
			b.scan(true)
			b.now += 60_000_000_000
			b.renameBackOnT1(false)
			tc.later(t, b)
			b.passes(8)
			all := slices.Sorted(slices.Values(append(slices.Clone(tc.want), tc.extra...)))
			if got, want := b.filesOf(), joinPaths(all); got != want {
				t.Errorf("the catalog holds %s, not %s", got, want)
			}
			for _, id := range []string{"t1", "t2"} {
				for _, path := range tc.want {
					if !b.exists(id, "media/"+path) {
						t.Errorf("%s does not hold %s", id, path)
					}
				}
				for _, path := range []string{"Shows/D/e1.mkv", "Shows/E/e1.mkv", "Shows/F/e1.mkv", "TV/D/e1.mkv", "TV/E/e1.mkv"} {
					if !slices.Contains(tc.want, path) && b.exists(id, "media/"+path) {
						t.Errorf("%s holds %s too", id, path)
					}
				}
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("operations of the view not taken in: %+v", open)
			}
		})
	}
}

package catalog

import (
	"maps"
	"slices"
	"testing"
)

// TestJournaledLinksNamesOnlyTheLinksThisCatalogMadeOnThatDisk: a link of the guard is its file's, when it does not
// lead to that file's copy, only once this catalog made it there (flaw 84): an operation kind = link of that disk,
// done. One planned, as a reprise has not told yet, or undone, as a link whose name an older catalog's link held, made
// nothing; one of another disk made nothing here; an unlink makes nothing; and a file asked for alone is answered.
func TestJournaledLinksNamesOnlyTheLinksThisCatalogMadeOnThatDisk(t *testing.T) {
	b := openForOps(t)
	b.exec(`INSERT INTO ops(disk_id, kind, path, file_key, started_ns, state, link) VALUES
		('t1', 'link', CAST('a' AS BLOB), '11', 1, 'done', 1),
		('t1', 'link', CAST('b' AS BLOB), '12', 2, 'planned', 2),
		('t1', 'link', CAST('c' AS BLOB), '13', 3, 'undone', 3),
		('t2', 'link', CAST('d' AS BLOB), '24', 4, 'done', 4),
		('t1', 'unlink', CAST('e' AS BLOB), '15', 5, 'done', 5),
		('t1', 'link', CAST('f' AS BLOB), '16', 6, 'undone', 6),
		('t1', 'link', CAST('f' AS BLOB), '16', 7, 'done', 6),
		('t1', 'link', CAST('g' AS BLOB), '17', 8, 'done', 7),
		('t1', 'trash', CAST('h' AS BLOB), '18', 9, 'done', NULL)`)
	got, err := JournaledLinks(t.Context(), b.sql(), "t1", []int64{1, 2, 3, 4, 5, 6, 8})
	if err != nil {
		t.Fatal(err)
	}
	if ids := slices.Sorted(maps.Keys(got)); !slices.Equal(ids, []int64{1, 6}) {
		t.Errorf("JournaledLinks gave %v, want [1 6]: a done link of t1 among the ids asked", ids)
	}
	got, err = JournaledLinks(t.Context(), b.sql(), "t2", []int64{1, 4})
	if err != nil {
		t.Fatal(err)
	}
	if ids := slices.Sorted(maps.Keys(got)); !slices.Equal(ids, []int64{4}) {
		t.Errorf("JournaledLinks of t2 gave %v, want [4]", ids)
	}
	if got, err := JournaledLinks(t.Context(), b.sql(), "t1", nil); err != nil || len(got) != 0 {
		t.Errorf("JournaledLinks of no id gave %v, %v; want nothing", got, err)
	}
}

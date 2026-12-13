package catalog

import (
	"strings"
	"testing"
)

// An operation of the view takes the reads of its paths out of xattr_reads on every disk by a seek of the table's key
// for each disk, the disks being those the catalog holds, as each read's disk is one of them: never by a scan of every
// read of the pool, which each operation of the view ran before.
func TestAnOperationOfTheViewTakesTheReadsOutBySeeks(t *testing.T) {
	b := xattrBench(t)
	for _, q := range dropXattrReadsQueries {
		plan := planOf(t, b.sql(), q, q)
		seek := false
		for _, step := range plan {
			switch {
			case strings.HasPrefix(step, "SCAN xattr_reads"):
				t.Errorf("%s: a scan, %q", q, plan)
			case strings.HasPrefix(step, "SEARCH xattr_reads USING PRIMARY KEY (disk_id=? AND lpath"):
				seek = true
			}
		}
		if !seek {
			t.Errorf("%s: no seek of the key by disk and path in %q", q, plan)
		}
	}
}

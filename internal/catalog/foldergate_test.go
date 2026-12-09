package catalog

import (
	"strings"
	"testing"
)

// The gate's relation of two paths: at, below or above, by whole components (specs.md §21.2).
func TestRelatedToGoesByWholeComponents(t *testing.T) {
	for _, c := range []struct {
		path string
		want bool
	}{
		{"Films", true},
		{"Films/a.mkv", true},
		{"Films/Sub/b.mkv", true},
		{"Movies", true},
		{"Movies/x", true},
		{"Filmsx", false},
		{"Films0", false},
		{"Film", false},
		{"Other/Films", false},
		{"", false},
	} {
		if got := relatedTo(c.path, []string{"Films", "Movies"}); got != c.want {
			t.Errorf("%q: %v", c.path, got)
		}
	}
	if !relatedTo("Shows", []string{"Shows/D"}) || !relatedTo("Shows/D/e1", []string{"Shows/D"}) || relatedTo("Shows/E", []string{"Shows/D"}) {
		t.Error("a folder above, a file below, a sibling")
	}
}

// What the gate reads below a name is a seek in an index, never every copy or every job (specs.md §26).
func TestTheGateReadsOnlyWhatIsBelowAName(t *testing.T) {
	b := openForOps(t)
	lo, hi := folderRange("a")
	for _, q := range []struct {
		name, sql string
		args      []any
	}{
		{"folderWaits", folderWaitsSQL, []any{[]byte("a"), lo, hi}},
		{"folderJobsOpen", folderJobsOpenSQL, nil},
		{"viewOpsOpenNames", viewOpsOpenNamesSQL, nil},
	} {
		plan := queryPlan(t, b, q.sql, q.args...)
		for _, line := range plan {
			scans := strings.HasPrefix(line, "SCAN") && !strings.HasPrefix(line, "SCAN disks") && line != "SCAN CONSTANT ROW" &&
				line != "SCAN jobs USING INDEX jobs_folders" && line != "SCAN view_ops USING INDEX view_ops_open"
			if scans || strings.Contains(line, "copies_by_disk (disk_id=?)") {
				t.Errorf("%s: %q in %q", q.name, line, plan)
			}
		}
	}
}

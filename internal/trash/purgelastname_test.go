package trash

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/watch"
)

// A purge that removes a file's last name looks at no other name: none leads to the file any more. The catalog may
// still give its inode a name, as a hard link a user removed since the last look, and a look there that fails would
// lose the disk for a file that is gone (specs.md §17.2).
func TestAPurgeOfALastNameLooksAtNoOtherName(t *testing.T) {
	b := newBench(t)
	for _, id := range []string{"t1", "t2", "t3"} {
		b.write(id, "c", "y")
	}
	b.write("t1", "d", "y")
	b.write("t2", "d", "y")
	if err := os.Link(filepath.Join(b.dirs["t3"], "media", "c"), filepath.Join(b.dirs["t3"], "media", "d")); err != nil {
		t.Fatal(err)
	}
	if _, err := watch.Scan(t.Context(), b.db, b.config, b, watch.Options{Full: true}); err != nil {
		t.Fatal(err)
	}
	// d stays on t3: its row is the name the catalog still gives the inode.
	b.exec("UPDATE copies SET state = 'ok' WHERE disk_id = 't3' AND file_id = (SELECT id FROM files WHERE lpath = CAST('d' AS BLOB))")
	items, _ := b.prune()
	if len(items) != 2 || items[1].Path != "c" || items[1].Outcome != OutcomeTrashed {
		t.Fatalf("%+v", items)
	}
	// A user removes the other name on the disk: the file in the trash has one name left, its own there.
	if err := os.Remove(filepath.Join(b.dirs["t3"], "media", "d")); err != nil {
		t.Fatal(err)
	}
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't3' AND nlink = 2"); got != 1 {
		t.Fatalf("%d rows of t3 with two links, want d's", got)
	}
	b.fail[b.dirs["t3"]] = func(call, name string) error {
		if call == "stat" && name == "d" {
			return syscall.EIO
		}
		return nil
	}
	outcomes, summary := b.purgedAll()
	if summary.DiskLost || len(outcomes) != 2 || slices.Contains(outcomes, OutcomeIOError) {
		t.Errorf("%v, lost %v, want both entries purged and no look at the name that went", outcomes, summary.DiskLost)
	}
}

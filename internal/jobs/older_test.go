package jobs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/watch"
)

// A pass reads each disk's names against the files the catalog had given as the pass began: the files it finds on one
// disk, given their ids as it looks, do not take the catalog past an old link of the next disk, which a catalog that
// never gave its file tells from no other otherwise (specs.md §9). Nothing is written to that disk, nor recorded of it.
func TestAPassTellsAnOldLinkByTheFilesOfBeforeIt(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\n", "t1", "t2")
	for _, name := range []string{"a", "b", "c"} {
		b.write("t1", name, name)
	}
	b.write("t2", "d", "d")
	// A link the guard of a catalog now gone left on t2, of its file 2.
	link := filepath.Join(b.dirs["t2"], "Atoll", "links", "2")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(link, []byte("another file's"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(t.Context(), b.db, b.config, b, true); !errors.Is(err, watch.ErrCatalogOlder) {
		t.Fatalf("the pass: %v", err)
	}
	if got := b.count("SELECT count(*) FROM files"); got != 3 {
		t.Errorf("%d files, want those of the first disk", got)
	}
	if got := b.count("SELECT count(*) FROM copies WHERE disk_id = 't2'"); got != 0 {
		t.Errorf("%d copies recorded of t2", got)
	}
	if b.exists("t2", "media/a") {
		t.Error("a copy was made on the disk")
	}
	if got, err := os.ReadFile(link); err != nil || string(got) != "another file's" {
		t.Errorf("the link: %q, %v", got, err)
	}
	// A pass that may not write reads none of those names.
	if _, err := Run(t.Context(), b.db, b.config, b, false); err != nil {
		t.Errorf("a dry run: %v", err)
	}
}

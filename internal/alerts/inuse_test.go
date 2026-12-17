package alerts

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/jobs"
)

// The names a disk's journal and its own tree disagree on, and the links of the guard no row names, are said of a disk
// in use that has some, never of one with none, nor of a disk retired whatever it had (specs.md §17, §23).
func TestGatherSaysNamesAndLinksOfADiskInUseAlone(t *testing.T) {
	db := newCatalog(t, nil)
	disk := func(id string, position int) catalog.Disk {
		return catalog.Disk{ID: id, UUID: "u-" + id, FS: "ext4", Mount: "/mnt/" + id, Root: "media", Workdir: "Atoll", Role: "data",
			Position: position, State: "online", Seen: true, Capacity: 100, Free: 50}
	}
	if err := catalog.SyncDisks(t.Context(), db, []catalog.Disk{disk("a", 0), disk("b", 1), disk("c", 2)}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "c"} {
		if err := catalog.SetNamesDisagree(t.Context(), db, id, 2); err != nil {
			t.Fatal(err)
		}
		if err := catalog.SetLinksUnnamed(t.Context(), db, id, 3); err != nil {
			t.Fatal(err)
		}
	}
	// c retired, its counts left as they were.
	if err := catalog.SyncDisks(t.Context(), db, []catalog.Disk{disk("a", 0), disk("b", 1)}); err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse([]byte("pool_id = \"p\"\ncatalog = \"/srv/catalog.db\"\n[view]\nmount = \"/srv/pool\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := Gather(t.Context(), db, c, 0, &jobs.Outcome{}, &Refused{})
	if err != nil {
		t.Fatal(err)
	}
	if want := []NamesDisagree{{ID: "a", Ops: 2}}; !slices.Equal(f.Disagree, want) {
		t.Errorf("names disagree: %+v, want %+v", f.Disagree, want)
	}
	if want := []UnnamedLinks{{ID: "a", Links: 3}}; !slices.Equal(f.Unnamed, want) {
		t.Errorf("links unnamed: %+v, want %+v", f.Unnamed, want)
	}
}

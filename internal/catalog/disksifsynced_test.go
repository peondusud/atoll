package catalog

import (
	"reflect"
	"testing"
)

// DisksIfSynced gives every disk's row as a sync of the list would leave it, and leaves the catalog as it was: a disk
// the check found missing, which keeps what was last seen of it, a disk asleep found online, which stays asleep, a
// disk new to the list, one the list has no more, retired, and a list SyncDisks refuses, refused. atoll scrub
// --dry-run, which takes no lock, reads its disks from it (specs.md §25).
func TestDisksIfSynced(t *testing.T) {
	db, _ := newPool(t)
	a := oneDisk("a", "ua", 0)
	a.Seen, a.Capacity, a.Free, a.LastSeenNS, a.TimePrecisionNS = true, 10, 5, 7, 100
	if err := SyncDisks(t.Context(), db, []Disk{a, oneDisk("b", "ub", 1), oneDisk("c", "uc", 2)}); err != nil {
		t.Fatal(err)
	}
	exec(t, db, "UPDATE disks SET state = 'standby' WHERE id = 'c'")
	exec(t, db, `INSERT INTO entries(lpath, disk_id, kind, created_by) VALUES (?, 'c', 'dir', 'user')`, []byte("x"))
	before := snapshot(t, db)

	missing := oneDisk("a", "ua", 0)
	missing.State = "missing"
	d := oneDisk("d", "ud", 1)
	d.Seen, d.Capacity, d.Free, d.LastSeenNS = true, 20, 9, 8
	list := []Disk{missing, d, oneDisk("c", "uc", 2)}
	got, err := DisksIfSynced(t.Context(), db, list)
	if err != nil {
		t.Fatal(err)
	}
	if after := snapshot(t, db); after != before {
		t.Errorf("the catalog changed:\n%s\nthen\n%s", before, after)
	}
	if len(got) != 4 {
		t.Fatalf("%+v", got)
	}
	for i, want := range []Disk{
		{ID: "a", State: "missing", Seen: true, LastSeenNS: 7, TimePrecisionNS: 100},
		{ID: "d", State: "online", Seen: true, LastSeenNS: 8},
		{ID: "c", State: "standby"},
		{ID: "b", State: "retired"},
	} {
		if g := got[i]; g.ID != want.ID || g.State != want.State || g.Seen != want.Seen || g.LastSeenNS != want.LastSeenNS || g.TimePrecisionNS != want.TimePrecisionNS {
			t.Errorf("row %d: %+v, want %+v", i, g, want)
		}
	}
	// A list SyncDisks refuses is refused, with no row to read the disks from.
	if rows, err := DisksIfSynced(t.Context(), db, []Disk{oneDisk("c", "other", 0)}); err == nil || rows != nil {
		t.Errorf("an id with entries took another uuid: %+v, %v", rows, err)
	}
	if after := snapshot(t, db); after != before {
		t.Errorf("a list refused changed the catalog:\n%s\nthen\n%s", before, after)
	}
	// The rows are those the sync then leaves.
	if err := SyncDisks(t.Context(), db, list); err != nil {
		t.Fatal(err)
	}
	synced, err := Disks(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, synced) {
		t.Errorf("as synced: %+v\nonce synced: %+v", got, synced)
	}
}

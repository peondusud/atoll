package ops

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/names"
)

// What a look found in tmp/ at a swap's name, another file than the copy, is named too only where a name leads to it
// by its inode: another file at either name of the rename is not it, and the file in tmp/, which has no other name,
// stays, as removing that name would lose it (specs.md §14.2, §17.2).
func TestNamedTooKnowsTheParkedFileByItsInode(t *testing.T) {
	mount := newMount(t)
	put(t, mount, "Atoll/tmp/5.part", "a file saved at the name")
	put(t, mount, "media/Films/a", "the copy")
	d := openAs(t, mount, names.Ext4)
	park := d.parkOf(&Op{ID: 5})
	parked, there, err := d.stat(park)
	if err != nil || !there {
		t.Fatalf("the parked file: %v, %v", there, err)
	}
	src, dst := d.rootPlace("Films/a"), d.rootPlace("Films/b")
	if other, err := d.namedToo(&parked, src, dst); err != nil || other != nil {
		t.Errorf("named too at %v, %v, want no name", other, err)
	}
	link(t, mount, "Atoll/tmp/5.part", "media/Films/b")
	if other, err := d.namedToo(&parked, src, dst); err != nil || !slices.Equal(other, dst) {
		t.Errorf("named too at %v, %v, want the rename's new name", other, err)
	}
}

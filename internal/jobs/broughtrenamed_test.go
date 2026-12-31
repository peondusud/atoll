package jobs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAFilmADiskAddedBroughtTooIsRenamedAsOne(t *testing.T) {
	for _, tc := range []struct {
		name  string
		order []string
		apart bool
	}{
		{"on both disks at once", []string{"t1", "t2"}, false},
		{"on the disk added first", []string{"t2", "t1"}, false},
		{"the pool's disk looked at first", []string{"t1", "t2"}, true},
		{"the disk added looked at first", []string{"t2", "t1"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := broughtOnADiskAdded(t, "version 2")
			for _, id := range tc.order {
				if err := os.Rename(filepath.Join(b.dirs[id], "media", "a"), filepath.Join(b.dirs[id], "media", "b")); err != nil {
					t.Fatal(err)
				}
				pastTick()
				if tc.apart {
					b.pass()
				}
			}
			b.passesLater(4)
			if got := b.text("SELECT group_concat(CAST(lpath AS TEXT) || ' ' || (state = 'conflict'), ', ') FROM files"); got != "b 0" {
				t.Errorf("files %s, want b alone, in no conflict: copies %s", got, copiesOf(b))
			}
			for _, id := range tc.order {
				if got := b.readMedia(id, "b"); got != "version 2" {
					t.Errorf("%s holds %q at b", id, got)
				}
			}
		})
	}
}

package ops

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/watch"
)

// listedIn is a folder that gives its names in the order a test says, as a disk may give them in any (fsx.Dir.Names).
type listedIn struct {
	fsx.Dir
	order func([]string)
}

func (d listedIn) Names() ([]string, error) {
	names, err := d.Dir.Names()
	if err == nil {
		d.order(names)
	}
	return names, err
}

// The entries below one date of the trash come in one order whatever order the disk lists their names in: by id, then
// by name, so that of an operation's folder and a repair's chunks of one id, the folder comes first. A rebuild lists
// the first entry of an id and leaves any other out (catalog.ListTrashAgain; specs.md §9; the review of 2026-12-09 of
// scrutineer's fixes, its finding 6): which one it lists may not hang on the filesystem.
func TestTheTrashOfADateIsFoundInOneOrder(t *testing.T) {
	day := t.TempDir()
	for _, file := range []string{"8/films/c.mkv", "8.chunks/c.mkv/00000000", "7/b.mkv"} {
		path := filepath.Join(day, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	when := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, order := range []struct {
		name string
		sort func([]string)
	}{
		{"as sorted", func(names []string) { slices.Sort(names) }},
		{"backwards", func(names []string) { slices.Sort(names); slices.Reverse(names) }},
	} {
		t.Run(order.name, func(t *testing.T) {
			dir, err := fsx.OpenDir(day)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = dir.Close() }()
			found, err := foundOn(listedIn{dir, order.sort}, "2026-01-01", when, func(place, why string) { t.Errorf("%s: %s", place, why) }, watch.Unbounded)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for i := range found {
				got = append(got, found[i].TrashPath)
			}
			if want := []string{"2026-01-01/7/b.mkv", "2026-01-01/8/films/c.mkv", "2026-01-01/8.chunks/c.mkv"}; !slices.Equal(got, want) {
				t.Errorf("%q, want %q", got, want)
			}
		})
	}
}

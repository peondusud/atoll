package jobs

import (
	"fmt"
	"testing"
)

// A file saved through the view over one the pool holds, by a temporary file renamed onto its name, made on a disk that
// holds no copy of it, as placement picks where a new file goes: the pass reads the version the view's journal put at
// that name as a change of the file, as on one disk, whatever its size (specs.md §15.10, §21.2; flaw 133 of
// conformance/models/README.md, the maintainer's remedy of 2026-12-19, "as on one disk"). The same once the view deleted
// the file there, whatever it then put at the name. Every copy holds the version saved, which the view presents, the
// versions before are in the trash, and the view's operations are taken in. Before, the walk took that file for a copy
// not yet in the catalog: of another size, a conflict the user had to resolve; of the same size, a copy of the version
// before, from which Atoll made the others, and which the view presented again in place of what was saved.
func TestAFileSavedThroughTheViewOnADiskThatHeldNoCopyIsItsNewVersion(t *testing.T) {
	const name = "A/g.mkv"
	for _, direct := range []string{"propagate", "restore"} {
		for _, c := range []struct {
			what     string
			held     []string // the disks that hold the file
			replicas int
			made     bool // Atoll makes its other copies first
			text     string
			how      string
		}{
			{what: "another size", held: []string{"t1", "t2"}, replicas: 1, text: "the version saved", how: "rename"},
			{what: "the same size", held: []string{"t1", "t2"}, replicas: 1, text: "FILM A/G", how: "rename"},
			{what: "on one disk", held: []string{"t1"}, replicas: 1, text: "FILM A/G", how: "rename"},
			{what: "with no replica", held: []string{"t1"}, text: "the version saved", how: "rename"},
			{what: "beside Atoll's copies", held: []string{"t1"}, replicas: 1, made: true, text: "FILM A/G", how: "rename"},
			{what: "saved twice", held: []string{"t1", "t2"}, replicas: 1, text: "FILM A/G", how: "twice"},
			{what: "deleted, then renamed there", held: []string{"t1", "t2"}, replicas: 1, text: "FILM A/G", how: "deleted"},
			{what: "deleted, then linked there", held: []string{"t1", "t2"}, replicas: 1, text: "the version saved", how: "linked"},
		} {
			t.Run(direct+"/"+c.what, func(t *testing.T) {
				b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = %d\n[deletes]\ndirect = %q\n", c.replicas, direct), "t1", "t2", "t3", "t4")
				for _, id := range c.held {
					b.write(id, name, "film A/g")
				}
				b.scan(true)
				if c.made {
					settlesThroughView(t, b)
				}
				pastTick()
				on := "t4"
				if b.exists(on, "media/"+name) {
					on = "t3"
				}
				before := 0
				for _, id := range b.ids() {
					if b.exists(id, "media/"+name) {
						before++
					}
				}
				switch c.how {
				case "twice":
					saveThroughView(t, b, "t3", name, "a first version")
					saveThroughView(t, b, on, name, c.text)
				case "deleted", "linked":
					if err := b.gatedView().Unlink(t.Context(), name, viewer); err != nil {
						t.Fatal(err)
					}
					if c.how == "deleted" {
						saveThroughView(t, b, on, name, c.text)
						break
					}
					saveThroughView(t, b, on, "A/other.mkv", c.text)
					if _, err := b.gatedView().Link(t.Context(), "A/other.mkv", name, viewer); err != nil {
						t.Fatal(err)
					}
					if err := b.gatedView().Unlink(t.Context(), "A/other.mkv", viewer); err != nil {
						t.Fatal(err)
					}
				default:
					saveThroughView(t, b, on, name, c.text)
				}
				settlesThroughView(t, b)
				if got := b.text("SELECT group_concat(CAST(lpath AS TEXT) || ' ' || state) FROM files"); got != name+" ok" && (c.replicas != 0 || got != name+" unprotected") {
					t.Errorf("the catalog holds %q, want %s at its level, in no conflict", got, name)
				}
				holds := 0
				for _, id := range b.ids() {
					switch got := b.readMedia(id, name); got {
					case "absent":
					case c.text:
						holds++
					default:
						t.Errorf("%s holds %q, want the version saved, %q", id, got, c.text)
					}
				}
				if holds != c.replicas+1 {
					t.Errorf("%d disks hold the version saved, want %d", holds, c.replicas+1)
				}
				if got := b.presented(name); got == "" || b.readMedia(got, name) != c.text {
					t.Errorf("the view presents %s from %q, want the version saved", name, got)
				}
				// The version saved first, and the other name of the one linked.
				if c.how == "twice" || c.how == "linked" {
					before++
				}
				if got := b.count("SELECT count(*) FROM trash"); got != before {
					t.Errorf("%d versions in the trash, want each of the %d there were before the save", got, before)
				}
			})
		}
	}
}

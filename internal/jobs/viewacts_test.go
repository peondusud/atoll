package jobs

import (
	"slices"
	"testing"
)

// viewAct is an act of a user through the view, its gate in place (specs.md §21.2): to "" deletes the file from names.
type viewAct struct{ from, to string }

// actThroughView makes the acts one after the other, with no pass in between.
func actThroughView(t *testing.T, b *bench, acts ...viewAct) {
	t.Helper()
	w := b.gatedView()
	for _, a := range acts {
		var err error
		if a.to == "" {
			err = w.Unlink(t.Context(), a.from, viewer)
		} else {
			err = w.Rename(t.Context(), a.from, a.to, false, viewer)
		}
		if err != nil {
			t.Fatalf("%+v through the view: %v", a, err)
		}
	}
}

// settlesThroughView runs passes until the disks and the catalog should agree: the last decides and does nothing, and
// no operation of the view waits. It also checks that no disk holds a name the user left, by a rename, a replacement
// or a deletion.
func settlesThroughView(t *testing.T, b *bench, left ...string) {
	t.Helper()
	var last *Outcome
	for range 6 {
		b.realClock()
		b.now += settleNS + 60_000_000_000
		last = b.pass()
	}
	if n := len(last.Decisions) + len(last.Operations); n != 0 {
		t.Errorf("the sixth pass still decides %+v and does %+v", last.Decisions, last.Operations)
	}
	if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state <> 'undone'"); n != 0 {
		t.Errorf("%d operations of the view no pass took in", n)
	}
	for _, id := range b.ids() {
		for _, name := range left {
			if b.exists(id, "media/"+name) {
				t.Errorf("%s holds %s, which the user left, and the view presents it from %q", id, name, b.presented(name))
			}
		}
	}
}

// actsBench gives three disks, replicated twice, that hold A/g.mkv, B/g.mkv and B/h.mkv, in sync.
func actsBench(t *testing.T, direct string) *bench {
	t.Helper()
	ids := []string{"t1", "t2", "t3"}
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \""+direct+"\"\n", ids...)
	for _, id := range ids {
		b.write(id, "A/g.mkv", "film A/g")
		b.write(id, "B/g.mkv", "the film B/g")
		b.write(id, "B/h.mkv", "the long film B/h")
	}
	b.scan(true)
	pastTick()
	return b
}

func (b *bench) ids() []string {
	ids := make([]string, 0, len(b.config.Disks))
	for i := range b.config.Disks {
		ids = append(ids, b.config.Disks[i].ID)
	}
	slices.Sort(ids)
	return ids
}

// A file renamed through the view onto another, then renamed again before a pass, as a program does that saves beside,
// replaces, then renames: the file replaced is deleted on every disk, and the other is at its last name on each (specs.md
// §21.2; conformance/models/README.md, flaw 113, the maintainer's remedy of 2026-12-19, "trashed claims no name").
// Before, the copy of the file replaced, in the trash, read as moved by the later rename too: two files claimed the last
// name, neither followed, and both were made again at their old names on every disk, which the view hid.
func TestAFileReplacedThenRenamedThroughTheViewIsAtItsLastName(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		for _, saved := range []bool{false, true} {
			name := direct
			if saved {
				name += ", the file replaced saved directly before"
			}
			t.Run(name, func(t *testing.T) {
				b := actsBench(t, direct)
				if saved {
					// Another inode at that name than its row's, which no pass recorded: the view sends that one to the trash.
					disk := b.presented("B/g.mkv")
					b.write(disk, "B/g.mkv.part", "the film B/g, saved again")
					b.rename(disk, "B/g.mkv.part", "B/g.mkv")
				}
				actThroughView(t, b, viewAct{"A/g.mkv", "B/g.mkv"}, viewAct{"B/g.mkv", "B/x.mkv"})
				settlesThroughView(t, b, "A/g.mkv", "B/g.mkv")
				for _, id := range b.ids() {
					if got := b.readMedia(id, "B/x.mkv"); got != "film A/g" {
						t.Errorf("%s holds at B/x.mkv %q", id, got)
					}
				}
			})
		}
	}
}

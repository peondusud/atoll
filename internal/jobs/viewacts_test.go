package jobs

import (
	"cmp"
	"fmt"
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

// atollsBench gives the same pool, whose copies on t2 and t3 Atoll made from those of t1, a user's, in a later pass than
// the one that found them, as once a file has settled: they were first seen after it.
func atollsBench(t *testing.T, direct string) *bench {
	t.Helper()
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n[deletes]\ndirect = \""+direct+"\"\n", "t1", "t2", "t3")
	b.write("t1", "A/g.mkv", "film A/g")
	b.write("t1", "B/g.mkv", "the film B/g")
	b.write("t1", "B/h.mkv", "the long film B/h")
	b.scan(true)
	settlesThroughView(t, b)
	if n := b.count("SELECT count(*) FROM copies WHERE state = 'ok' AND created_by = 'atoll'"); n != 6 {
		t.Fatalf("Atoll made %d copies, want 6", n)
	}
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

// A file renamed through the view, alone or onto another, then deleted or replaced there before a pass, is deleted on
// every disk whatever deletes.direct says, as its user deleted the file, not one copy of it (specs.md §21.2;
// conformance/models/README.md, flaw 114, the maintainer's remedy of 2026-12-19, "deleted at the name it had").
// Before, with "restore", the trash jobs of its other copies asked the view's journal by the old name of the file,
// which the deletion does not name: they were canceled, and the file was made again there on every disk, the view
// hiding it.
func TestAFileRenamedThenDeletedThroughTheViewIsDeleted(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		for _, tc := range []struct {
			name string
			acts []viewAct
			left []string
			held map[string]string
		}{
			{"renamed, then deleted", []viewAct{{"A/g.mkv", "A/x.mkv"}, {"A/x.mkv", ""}}, []string{"A/g.mkv", "A/x.mkv"}, nil},
			{"renamed twice, then deleted", []viewAct{{"A/g.mkv", "A/x.mkv"}, {"A/x.mkv", "B/x.mkv"}, {"B/x.mkv", ""}}, []string{"A/g.mkv", "A/x.mkv", "B/x.mkv"}, nil},
			{"renamed onto another, then deleted", []viewAct{{"A/g.mkv", "B/g.mkv"}, {"B/g.mkv", ""}}, []string{"A/g.mkv", "B/g.mkv"}, nil},
			{"renamed, then replaced", []viewAct{{"A/g.mkv", "A/x.mkv"}, {"B/g.mkv", "A/x.mkv"}}, []string{"A/g.mkv", "B/g.mkv"}, map[string]string{"A/x.mkv": "the film B/g"}},
		} {
			t.Run(direct+", "+tc.name, func(t *testing.T) {
				b := actsBench(t, direct)
				actThroughView(t, b, tc.acts...)
				settlesThroughView(t, b, tc.left...)
				for _, id := range b.ids() {
					for name, want := range tc.held {
						if got := b.readMedia(id, name); got != want {
							t.Errorf("%s holds at %s %q, want %q", id, name, got, want)
						}
					}
				}
			})
		}
	}
}

// A file deleted or replaced through the view in a folder renamed through it before, no pass in between, is deleted on
// every disk, from where its folder took its copies (specs.md §15.12, §21.2; conformance/models/README.md, flaw 112, the
// maintainer's remedy of 2026-12-19, "the view's deletion stands"): a pass takes it to its folder's new name, its copy
// the view sent to the trash still gone, and asks for the next at once, which decides its deletion there. Before, the
// copies that moved with the folder made it a rename alone: it was made again on every disk, the view hiding it, and a
// file replaced stayed beside the one that took its name, each waiting for the other.
func TestAFileDeletedInAFolderTheViewRenamedIsDeleted(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		for _, tc := range []struct {
			name string
			acts []viewAct
			left []string
			held map[string]string
		}{
			{"deleted", []viewAct{{"B", "C"}, {"C/g.mkv", ""}}, []string{"B", "C/g.mkv"}, map[string]string{"C/h.mkv": "the long film B/h"}},
			{"replaced", []viewAct{{"B", "C"}, {"C/g.mkv", "C/h.mkv"}}, []string{"B", "C/g.mkv"}, map[string]string{"C/h.mkv": "the film B/g"}},
			{"renamed, then deleted", []viewAct{{"B", "C"}, {"C/g.mkv", "C/x.mkv"}, {"C/x.mkv", ""}}, []string{"B", "C/g.mkv", "C/x.mkv"}, map[string]string{"C/h.mkv": "the long film B/h"}},
			{"each in turn", []viewAct{{"B", "C"}, {"C/g.mkv", ""}, {"C/h.mkv", ""}}, []string{"B", "C/g.mkv", "C/h.mkv"}, nil},
			{"replaced, then deleted", []viewAct{{"B", "C"}, {"C/g.mkv", "C/h.mkv"}, {"C/h.mkv", ""}}, []string{"B", "C/g.mkv", "C/h.mkv"}, nil},
		} {
			for copies, bench := range map[string]func(*testing.T, string) *bench{"a user's copies": actsBench, "Atoll's copies": atollsBench} {
				t.Run(direct+", "+tc.name+", "+copies, func(t *testing.T) {
					b := bench(t, direct)
					actThroughView(t, b, tc.acts...)
					settlesThroughView(t, b, tc.left...)
					for _, id := range b.ids() {
						for name, want := range tc.held {
							if got := b.readMedia(id, name); got != want {
								t.Errorf("%s holds at %s %q, want %q", id, name, got, want)
							}
						}
					}
				})
			}
		}
	}
}

// The pass that takes such a file to its folder's new name asks for the next at once, as Atoll's own operations bring
// none and nothing else may: without it, its other copies stayed until the next event or rescan.
func TestThePassThatRenamesAFileTheViewDeletedAsksForTheNext(t *testing.T) {
	b := actsBench(t, "propagate")
	actThroughView(t, b, viewAct{"B", "C"}, viewAct{"C/g.mkv", ""})
	b.realClock()
	b.now += settleNS + 60_000_000_000
	b.pass()
	b.now += 31_000_000_000
	out := b.pass()
	if !slices.Contains(out.Decisions, Decision{Path: "B/g.mkv", Kind: "renamed", To: "C/g.mkv"}) {
		t.Fatalf("the second pass decides %+v", out.Decisions)
	}
	if !out.NextDue.Valid || out.NextDue.Int64 > b.now {
		t.Errorf("the next pass is due %+v, want now, %d", out.NextDue, b.now)
	}
	if out = b.pass(); !slices.Contains(out.Decisions, Decision{Path: "C/g.mkv", Kind: "deleted"}) || out.NextDue.Valid {
		t.Errorf("the third pass decides %+v, and the next is due %+v; want C/g.mkv deleted, and none", out.Decisions, out.NextDue)
	}
}

// A name the view emptied, given since to another file directly on a disk, before a pass: that file is recorded there,
// the view's operation is taken in, and the view presents the name (specs.md §21.2; conformance/models/README.md, flaw
// 111, the maintainer's remedy of 2026-12-19, "refilled"). Before, the operation was never taken in, as it leaves
// nothing at that name where the catalog holds that file: the view hid it, and refused a folder's rename above it, for
// good.
func TestANameTheViewEmptiedGivenDirectlyToAnotherIsPresented(t *testing.T) {
	for _, tc := range []struct {
		name string
		acts []viewAct
		then func(b *bench, disk string)
		want string
	}{
		{"renamed, then another file renamed there", []viewAct{{"A/g.mkv", "A/x.mkv"}}, func(b *bench, disk string) { b.rename(disk, "B/h.mkv", "A/g.mkv") }, "the long film B/h"},
		{"renamed, then a file written there", []viewAct{{"A/g.mkv", "A/x.mkv"}}, func(b *bench, disk string) { b.write(disk, "A/g.mkv", "another film, longer") }, "another film, longer"},
		{"deleted, then a file written there", []viewAct{{"A/g.mkv", ""}}, func(b *bench, disk string) { b.write(disk, "A/g.mkv", "another film, longer") }, "another film, longer"},
		{"renamed onto another, then a file written there", []viewAct{{"A/g.mkv", "B/g.mkv"}}, func(b *bench, disk string) { b.write(disk, "A/g.mkv", "another film, longer") }, "another film, longer"},
	} {
		for _, pool := range []struct {
			name     string
			ids      []string
			replicas int
			at       string
		}{
			{"one disk", []string{"t1"}, 0, "t1"},
			{"on the disk of the copy the view took, the others holding one", []string{"t1", "t2", "t3"}, 2, ""},
			{"on a disk that held none", []string{"t1", "t2"}, 0, "t2"},
		} {
			t.Run(tc.name+", "+pool.name, func(t *testing.T) {
				b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = %d\n", pool.replicas), pool.ids...)
				for _, id := range pool.ids[:1+pool.replicas] {
					b.write(id, "A/g.mkv", "film A/g")
					b.write(id, "B/g.mkv", "the film B/g")
				}
				disk := cmp.Or(pool.at, "t1")
				b.write(disk, "B/h.mkv", "the long film B/h")
				b.mkdir(disk, "A")
				b.scan(true)
				pastTick()
				if pool.at == "" {
					disk = b.presented("A/g.mkv")
				}
				actThroughView(t, b, tc.acts...)
				pastTick()
				tc.then(b, disk)
				settlesThroughView(t, b)
				for _, id := range b.ids() {
					if got := b.readMedia(id, "A/g.mkv"); got != tc.want && (id == disk || pool.replicas > 0) {
						t.Errorf("%s holds at A/g.mkv %q, want %q", id, got, tc.want)
					}
				}
				if got := b.presented("A/g.mkv"); got == "" {
					t.Error("the view presents nothing at A/g.mkv")
				}
				if err := b.gatedView().Rename(t.Context(), "A", "Z", false, viewer); err != nil {
					t.Errorf("the folder above it, renamed through the view: %v", err)
				}
			})
		}
	}
}

package jobs

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/trash"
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
					b.lookedOnItsClock()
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
	b.lookedOnItsClock()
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

// The pass that frees a name another file waits for asks for the next at once (specs.md §15.12; conformance/models/README.md,
// observation 26, the maintainer's choice of 2026-12-19, "next pass at once"): the one that sends the other copies of a
// file the view replaced to the trash leaves the file that took its name path-taken, and the next gives it that name on
// every disk. Before, its other copies kept their old name until the next event or rescan. One that takes nothing
// further asks for none, so that they end: while the disk of a copy of the file replaced is away, that file keeps the
// name.
func TestThePassThatFreesANameAnotherFileWaitsForAsksForTheNext(t *testing.T) {
	for _, away := range []bool{false, true} {
		b := actsBench(t, "propagate")
		b.lookedOnItsClock()
		actThroughView(t, b, viewAct{"A/g.mkv", "B/g.mkv"})
		if away {
			b.gone[b.dirs["t3"]] = true
		}
		b.realClock()
		b.now += settleNS + 60_000_000_000
		b.pass()
		b.now += 31_000_000_000
		out := b.pass()
		if !slices.Contains(out.Decisions, Decision{Path: "B/g.mkv", Kind: "deleted"}) || !slices.Contains(out.Decisions, Decision{Path: "A/g.mkv", Kind: "path-taken", To: "B/g.mkv"}) {
			t.Fatalf("t3 away %v: the second pass decides %+v", away, out.Decisions)
		}
		if !out.NextDue.Valid || out.NextDue.Int64 > b.now {
			t.Errorf("t3 away %v: the next pass is due %+v, at %d", away, out.NextDue, b.now)
		}
		if away {
			if out = b.pass(); out.NextDue.Valid || !slices.Contains(out.Decisions, Decision{Path: "A/g.mkv", Kind: "path-taken", To: "B/g.mkv"}) {
				t.Errorf("t3 still away: the pass decides %+v, runs %+v, and the next is due %+v", out.Decisions, out.Operations, out.NextDue)
			}
			// Back, t3 gives its copy up in its turn, and the pass that takes it asks for the next.
			delete(b.gone, b.dirs["t3"])
			if out = b.pass(); !slices.Contains(out.Decisions, Decision{Path: "A/g.mkv", Kind: "path-taken", To: "B/g.mkv"}) {
				t.Fatalf("t3 back: the pass decides %+v", out.Decisions)
			}
			if !out.NextDue.Valid || out.NextDue.Int64 > b.now {
				t.Errorf("t3 back: the next pass is due %+v, at %d", out.NextDue, b.now)
			}
		}
		if out = b.pass(); !slices.Contains(out.Decisions, Decision{Path: "A/g.mkv", Kind: "renamed", To: "B/g.mkv"}) {
			t.Errorf("the third pass decides %+v, want A/g.mkv renamed", out.Decisions)
		}
		for _, id := range b.ids() {
			if got := b.readMedia(id, "B/g.mkv"); got != "film A/g" {
				t.Errorf("%s holds at B/g.mkv %q", id, got)
			}
		}
		if out = b.pass(); out.NextDue.Valid {
			t.Errorf("a pass with nothing left to do asks for the next, due %+v", out.NextDue)
		}
	}
}

// So does one whose trash frees, on a disk, the place a copy's rename found taken there: a copy at a name its disk refuses
// a corrected name for goes to the trash after the renames of its disk, and the copy that waits for its place takes it in
// the pass that follows.
func TestThePassWhoseTrashFreesAPlaceARenameWaitsForAsksForTheNext(t *testing.T) {
	b := ntfsPool(t)
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "z", "another file")
	}
	b.scan(true)
	id := b.count("SELECT id FROM files WHERE CAST(lpath AS TEXT) = 'a:b'")
	// Not verified, the copy whose new name t2 refuses waits: it goes only once the copy at that name is known to hold it.
	b.exec(fmt.Sprintf("UPDATE copies SET verified_ns = NULL WHERE file_id = %d AND disk_id = 't2'", id))
	b.rename("t1", "z", "a")
	b.pass()
	b.exec(fmt.Sprintf("UPDATE copies SET verified_ns = 1 WHERE file_id = %d", id))
	if err := catalog.QueueRenamedJob(t.Context(), b.db, int64(id), "t2"); err != nil {
		t.Fatal(err)
	}
	b.now += settleNS
	out := b.pass()
	if taken, sent := outcomeOf(out, KindRename, "z"), outcomeOf(out, KindTrash, "a"); taken != trash.OutcomePathTaken || sent != trash.OutcomeTrashed {
		t.Fatalf("z ended %q and a %q: %+v", taken, sent, out)
	}
	if !out.NextDue.Valid || out.NextDue.Int64 > b.now {
		t.Errorf("the next pass is due %+v, want now, %d", out.NextDue, b.now)
	}
	if out = b.pass(); outcomeOf(out, KindRename, "z") != trash.OutcomeRenamed || b.readMedia("t2", "a") != "another file" {
		t.Errorf("the next pass left z on t2: %+v", out.Operations)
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

// A file deleted through the view, then versions of it put back directly at its name on several disks, each its own: a
// conflict, which the view presents, as any other, and whose folder it renames (specs.md §15.7, §21.2;
// conformance/models/README.md, flaw 111, its form found by the random scenarios on 2026-12-19). Before flaw 125's
// remedy, the rows of a file in conflict kept the inodes found before it, and the deletion was never taken in: the view
// hid both versions until the user resolved a conflict that only the command line showed.
func TestAConflictAtANameTheViewDeletedIsPresented(t *testing.T) {
	for _, direct := range []string{"propagate", "restore"} {
		for _, replicas := range []int{0, 2} {
			for _, on := range [][]string{{"t1", "t2"}, {"t1", "t3"}, {"t2", "t3"}, {"t1", "t2", "t3"}} {
				t.Run(fmt.Sprintf("%s, replicas %d, on %v", direct, replicas, on), func(t *testing.T) {
					b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = %d\n[deletes]\ndirect = %q\n", replicas, direct), "t1", "t2", "t3")
					for _, id := range b.ids() {
						b.write(id, "A/g.mkv", "film A/g")
					}
					b.scan(true)
					b.settle()
					b.realClock()
					pastTick()
					actThroughView(t, b, viewAct{"A/g.mkv", ""})
					for _, id := range b.ids() {
						if b.exists(id, "media/A/g.mkv") {
							b.remove(id, "A/g.mkv")
						}
					}
					for _, id := range on {
						b.write(id, "A/g.mkv", "made on "+id)
					}
					for range 5 {
						b.realClock()
						b.now += settleNS + 60_000_000_000
						b.pass()
					}
					for _, id := range on {
						if got := b.readMedia(id, "A/g.mkv"); got != "made on "+id {
							t.Errorf("%s holds %q", id, got)
						}
					}
					if got := b.text("SELECT state FROM files"); got != "conflict" {
						t.Errorf("the file is %q, want a conflict", got)
					}
					if got := b.presented("A/g.mkv"); !slices.Contains(on, got) {
						t.Errorf("the view presents the copy on %q, want one of %v", got, on)
					}
					if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL"); n != 0 {
						t.Errorf("%d operations of the view no pass took in", n)
					}
				})
			}
		}
	}
}

// A file deleted through the view, then a folder made, or a symbolic link, at its name through it, before a pass: it is
// deleted on every disk, as any file deleted through the view, and what was made there since stays (specs.md §15.4,
// §21.2; conformance/models/README.md, flaw 116, the maintainer's remedy of 2026-12-19, "deleted, then replaced").
// Before, the copy read as replaced, which is only reported: the deletion was never decided, and no operation of the
// view at that name taken in.
func TestAFileTheViewDeletedIsDeletedWhateverItPutsAtItsNameSince(t *testing.T) {
	for _, link := range []bool{false, true} {
		t.Run(fmt.Sprintf("a link: %v", link), func(t *testing.T) {
			b := actsBench(t, "propagate")
			actThroughView(t, b, viewAct{"A/g.mkv", ""})
			var err error
			if link {
				_, err = b.gatedView().Symlink(t.Context(), "A/g.mkv", "../B/g.mkv", viewer)
			} else {
				_, err = b.gatedView().Mkdir(t.Context(), "A/g.mkv", 0o755, viewer)
			}
			if err != nil {
				t.Fatal(err)
			}
			settlesThroughView(t, b)
			if n := b.count("SELECT count(*) FROM files WHERE lpath = CAST('A/g.mkv' AS BLOB)"); n != 0 {
				t.Error("the catalog still holds the file deleted")
			}
			if n := b.count("SELECT count(*) FROM trash WHERE reason = 'deleted'"); n != 3 {
				t.Errorf("%d copies of the file are in a trash, want 3", n)
			}
			if n := b.count("SELECT count(*) FROM entries WHERE lpath = CAST('A/g.mkv' AS BLOB)"); n != 1 {
				t.Errorf("%d disks hold what was made at the name since, want 1", n)
			}
		})
	}
}

// A symbolic link renamed through the view, as `ln -sfT` does with a temporary name, or `mv`: it is at its new name, a
// file it replaced is deleted on every disk, a link it replaced is gone, and the passes take it all in (specs.md §21.2;
// conformance/models/README.md, flaw 118, the maintainer's remedy of 2026-12-19, "links renamed as files are").
func TestASymbolicLinkRenamedThroughTheViewIsTakenIn(t *testing.T) {
	for _, tc := range []struct{ name, to string }{
		{"to a free name", "A/new"},
		{"onto a file", "A/g.mkv"},
		{"onto another link", "A/link"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := actsBench(t, "propagate")
			w := b.gatedView()
			for name, target := range map[string]string{"A/link": "../B/g.mkv", "A/tmp": "../B/h.mkv"} {
				if _, err := w.Symlink(t.Context(), name, target, viewer); err != nil {
					t.Fatal(err)
				}
			}
			pastTick()
			if err := w.Rename(t.Context(), "A/tmp", tc.to, false, viewer); err != nil {
				t.Errorf("the link is not renamed: %v", err)
			}
			if n := b.count("SELECT count(*) FROM trash"); tc.to != "A/g.mkv" && n != 0 {
				t.Errorf("%d copies are in the trash", n)
			}
			settlesThroughView(t, b, "A/tmp")
			if got := b.readMedia("t1", tc.to); got != "the long film B/h" {
				t.Errorf("the new name leads to %q", got)
			}
		})
	}
}

// A file deleted through the view, a symbolic link made at its name, then renamed: the copies of the file on the other
// disks are the deletion's, and none follows the link to its new name (specs.md §15.12, §21.2; flaws 113, 116 and 118).
func TestNoCopyOfAFileDeletedFollowsALinkRenamedFromItsName(t *testing.T) {
	for _, to := range []string{"A/new", "B/g.mkv"} {
		t.Run("to "+to, func(t *testing.T) {
			b := actsBench(t, "propagate")
			w := b.gatedView()
			actThroughView(t, b, viewAct{"A/g.mkv", ""})
			if _, err := w.Symlink(t.Context(), "A/g.mkv", "nowhere", viewer); err != nil {
				t.Fatal(err)
			}
			actThroughView(t, b, viewAct{"A/g.mkv", to})
			settlesThroughView(t, b, "A/g.mkv")
			held := 0
			for _, id := range b.ids() {
				if at, err := os.Readlink(filepath.Join(b.dirs[id], "media", filepath.FromSlash(to))); err == nil && at == "nowhere" {
					held++
				} else if b.exists(id, "media/"+to) {
					t.Errorf("%s holds a file at %s", id, to)
				}
			}
			if held != 1 {
				t.Errorf("%d disks hold the link at its new name, want 1", held)
			}
		})
	}
}

// A file deleted through the view, or renamed, then deleted, while another disk that holds it is away, with
// deletes.direct = "restore": once that disk is back, its copy goes to the trash there too, the job saying that the
// deletion was made through the view, whose operation a pass took in meanwhile (specs.md §9, §21.2;
// conformance/models/README.md, flaw 115, the maintainer's remedy of 2026-12-19, "the job says it"). Before, the job
// asked the journal, which said nothing any more: it went, and the file was made again from that copy on every disk.
func TestADeletionThroughTheViewReachesADiskThatWasAway(t *testing.T) {
	for _, tc := range []struct {
		name string
		acts []viewAct
	}{
		{"deleted", []viewAct{{"A/g.mkv", ""}}},
		{"renamed, then deleted", []viewAct{{"A/g.mkv", "A/x.mkv"}, {"A/x.mkv", ""}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := actsBench(t, "restore")
			b.lookedOnItsClock()
			b.gone[b.dirs["t3"]] = true
			actThroughView(t, b, tc.acts...)
			for range 3 {
				b.realClock()
				b.now += settleNS + 60_000_000_000
				b.pass()
			}
			if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL"); n != 0 {
				t.Fatalf("%d operations of the view wait for a disk away", n)
			}
			if n := b.count(`SELECT count(*) FROM jobs WHERE kind = 'trash' AND payload = '{"through_view":true}'`); n != 1 {
				t.Errorf("%d trash jobs say that the view made their deletion, want 1", n)
			}
			delete(b.gone, b.dirs["t3"])
			settlesThroughView(t, b, "A/g.mkv", "A/x.mkv")
			if n := b.count("SELECT count(*) FROM files WHERE CAST(lpath AS TEXT) LIKE 'A/%'"); n != 0 {
				t.Errorf("the catalog still holds %d files of A", n)
			}
		})
	}
}

// A file renamed through the view, which a pass takes in, then deleted through it before a scrub reads its copies again:
// deleted on every disk, whoever made its copies, as the journal says that its user deleted that very file (specs.md
// §15.12, §21.2; conformance/models/README.md, observation 28, the maintainer's choice of 2026-12-19, "the view's
// deletion needs no peer"). Before, it was kept, as after a deletion made directly on a disk, and made again.
func TestAFileRenamedThenDeletedThroughTheViewAfterAPassIsDeleted(t *testing.T) {
	t.Run("a user's copies, the file renamed", func(t *testing.T) {
		b := actsBench(t, "propagate")
		actThroughView(t, b, viewAct{"A/g.mkv", "A/x.mkv"})
		settlesThroughView(t, b, "A/g.mkv")
		pastTick()
		actThroughView(t, b, viewAct{"A/x.mkv", ""})
		settlesThroughView(t, b, "A/x.mkv")
	})
	t.Run("Atoll's copies, the folder renamed, a disk away for a pass", func(t *testing.T) {
		b := atollsBench(t, "propagate")
		actThroughView(t, b, viewAct{"B", "C"})
		b.gone[b.dirs["t1"]] = true
		for range 2 {
			b.realClock()
			b.now += settleNS + 60_000_000_000
			b.pass()
		}
		delete(b.gone, b.dirs["t1"])
		settlesThroughView(t, b, "B")
		pastTick()
		actThroughView(t, b, viewAct{"C/g.mkv", ""})
		settlesThroughView(t, b, "C/g.mkv")
	})
}

// A copy a disk brought, which no read took for the file's yet, keeps the file the view deleted: it may hold another
// version, which nothing else would (specs.md §7, §15.12; observation 28). Once a read took it for the file's, it goes
// with it.
func TestACopySetAsideKeepsAFileTheViewDeleted(t *testing.T) {
	for _, read := range []bool{false, true} {
		t.Run(fmt.Sprint("read: ", read), func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
			b.write("t1", "A/g.mkv", "film A/g")
			b.write("t2", "A/g.mkv", "film A/g")
			b.scan(true)
			b.now += 60_000_000_000
			b.write("t3", "A/g.mkv", "film B/g")
			if read {
				b.write("t3", "A/g.mkv", "film A/g")
			}
			b.scan(read)
			if n := b.count("SELECT count(*) FROM copies WHERE disk_id = 't3' AND verified_ns IS NULL"); (n == 1) == read {
				t.Fatalf("t3's copy read: %v, want %v", n == 0, read)
			}
			pastTick()
			actThroughView(t, b, viewAct{"A/g.mkv", ""})
			for range 4 {
				b.realClock()
				b.now += settleNS + 60_000_000_000
				b.pass()
			}
			if read == b.exists("t3", "media/A/g.mkv") {
				t.Errorf("t3 still holds its copy: %v", !read)
			}
			if n := b.count("SELECT count(*) FROM events WHERE kind = 'copy-kept'"); (n > 0) == read {
				t.Errorf("%d events say that a copy was kept", n)
			}
		})
	}
}

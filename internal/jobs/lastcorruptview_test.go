package jobs

import (
	"slices"
	"testing"

	"github.com/peondusud/atoll/internal/trash"
)

// Flaw 108 of conformance/models/README.md, the maintainer's remedy of 2026-12-18, "journaled write taken again": a
// file's last copy, corrupt, that Atoll's own view presents and a program wrote into through it, is taken again by the
// next scrub of its disk, as the view journaled an operation at its path that no pass has taken in, and settled as
// §16.1 settles a corrupt copy that changed: verified when it holds its file's content again, another version
// otherwise, its file a conflict. The next pass then takes the view's write in (specs.md §16, §16.1, §21.2). Before,
// no scrub took it again, as its file has no other copy, the view's write waited for good, and so did a rename through
// the view of any folder above it, until atoll repair by hand. So for a program that saves the file whole again
// through the view, a file of its own renamed over it: the replacement the view journaled at its name waited for good
// too, the copy replaced in the trash, as the view put it (flaw 108's second form, the maintainer's remedy of
// 2026-12-18, "replacement taken again").
func TestAWriteThroughTheViewIntoAFilesLastCopyCorruptIsTakenAgain(t *testing.T) {
	const another = "another cut, of its length"
	for _, tc := range []struct {
		name, write, kept, conflict, states string
		// whole saves the file as a program saves it whole: a new file through the view, renamed over it.
		whole bool
	}{
		{name: "put right", write: healthyFilm, kept: "Films/a.mkv", states: "ok unprotected 1"},
		{name: "another version", write: another, conflict: "Films/a.mkv", states: "ok conflict 0"},
		{name: "saved whole again", write: healthyFilm, kept: "Films/a.mkv", states: "ok unprotected 1", whole: true},
		{name: "another version saved whole", write: another, conflict: "Films/a.mkv", states: "ok conflict 0", whole: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nreplicas = 0\nsettle = \"0s\"\n", "t1", "t2")
			b.write("t1", "Films/a.mkv", healthyFilm)
			b.scan(true)
			b.now += int64(month)
			b.rot("t1", "Films/a.mkv", rottenFilm)
			if t1 := diskOf(b.scrub(ScrubOptions{Apply: true, Quarantine: true}), "t1"); !slices.Equal(t1.Corrupt, []string{"Films/a.mkv"}) ||
				!slices.Equal(t1.Kept, []string{"Films/a.mkv"}) {
				t.Fatalf("the first scrub: %+v", *t1)
			}
			states := func() string {
				return b.text("SELECT c.state || ' ' || f.state || ' ' || (c.verified_ns IS NOT NULL) FROM copies c JOIN files f ON f.id = c.file_id")
			}
			// What the view writes has the times of the wall clock.
			b.realClock()
			w, tree := b.viewOf(), b.treeOf()
			n, err := tree.Lookup(t.Context(), "Films/a.mkv")
			if err != nil || n == nil || n.Disk != "t1" {
				t.Fatalf("the view presents %+v (%v), want the last copy, corrupt", n, err)
			}
			if tc.whole {
				f, _, err := w.Create(t.Context(), "Films/.a.mkv.part", 0o644, viewer)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.WriteAt([]byte(tc.write), 0); err != nil {
					t.Fatal(err)
				}
				_ = f.Close()
				if err := w.Rename(t.Context(), "Films/.a.mkv.part", "Films/a.mkv", false, viewer); err != nil {
					t.Fatalf("the save renamed over it: %v", err)
				}
			} else {
				f, err := w.Open(t.Context(), "Films/a.mkv", n, viewer)
				if err != nil {
					t.Fatalf("open to write: %v", err)
				}
				if _, err := f.WriteAt([]byte(tc.write), 0); err != nil {
					t.Fatal(err)
				}
				_ = f.Close()
			}
			// The copy replaced goes to the trash, as the view puts it; one written into stays.
			trashed := 0
			if tc.whole {
				trashed = 1
			}
			if got := b.read("t1", "Films/a.mkv"); got != tc.write {
				t.Fatalf("the copy holds %q", got)
			}
			// A pass decides nothing of a corrupt file (specs.md §15.4): the view's write waits.
			b.pass()
			if got := states(); got != "corrupt corrupt 0" {
				t.Errorf("after a pass: %s", got)
			}
			if open := b.openViewOps(); len(open) != 1 {
				t.Errorf("the view's operations waiting: %+v, want its write or its replacement", open)
			}

			b.now += int64(month)
			t1 := diskOf(b.scrub(ScrubOptions{Apply: true, Quarantine: true}), "t1")
			if !slices.Equal(t1.Again, []string{"Films/a.mkv"}) || len(t1.Corrupt)+len(t1.Repaired)+len(t1.Quarantined) != 0 ||
				!slices.Equal(t1.Kept, nonEmpty(tc.kept)) || !slices.Equal(t1.Conflict, nonEmpty(tc.conflict)) {
				t.Fatalf("the scrub that takes it again: %+v", *t1)
			}
			if got := states(); got != tc.states {
				t.Errorf("after the scrub that takes it again: %s, want %s", got, tc.states)
			}
			if b.count("SELECT count(*) FROM trash") != trashed || b.read("t1", "Films/a.mkv") != tc.write {
				t.Errorf("the version written through the view went, or another: %d in the trash", b.count("SELECT count(*) FROM trash"))
			}
			b.pass()
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("not taken in: %+v", open)
			}
			if got := b.presented("Films/a.mkv"); got != "t1" {
				t.Errorf("the view presents Films/a.mkv from %q", got)
			}
		})
	}
}

// A file's last copy, corrupt, at whose path the view journaled nothing, or only what a pass took in, stays as it is,
// as §16 says: no later scrub takes it, and its disk is not opened for it.
func TestAFilesLastCopyCorruptWithNothingOfTheViewWaitingIsNotTakenAgain(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\nsettle = \"0s\"\n", "t1", "t2")
	b.write("t1", "Films/a.mkv", healthyFilm)
	b.write("t1", "Films/b.mkv", healthyFilm)
	b.scan(true)
	b.now += int64(month)
	b.rot("t1", "Films/a.mkv", rottenFilm)
	b.rot("t1", "Films/b.mkv", rottenFilm)
	b.scrub(ScrubOptions{Apply: true, Quarantine: true})
	// A write through the view at another file's path, b.mkv's, that a pass took in: nothing waits there.
	b.exec("INSERT INTO view_ops (kind, state, disk_id, lpath, folder, at_ns, taken_ns) VALUES ('write', 'done', 't1', CAST('Films/b.mkv' AS BLOB), 0, 1, 2)")
	b.now += int64(month)
	if t1 := diskOf(b.scrub(ScrubOptions{Apply: true, Quarantine: true}), "t1"); len(t1.Again)+len(t1.Kept)+len(t1.Conflict) != 0 {
		t.Errorf("the next scrub: %+v", *t1)
	}
	if got := b.text("SELECT group_concat(c.state || ' ' || f.state, ', ') FROM copies c JOIN files f ON f.id = c.file_id"); got != "corrupt corrupt, corrupt corrupt" {
		t.Errorf("the copies and their files: %s", got)
	}
}

// A file's last copy, corrupt, that a program saves whole through the view from another disk, what it saves made where
// the view makes new files and renamed over it: the view sends the copy replaced to the trash, and the passes take the
// replacement in as any, the file then the version saved on the other disk, its corrupt copy's row gone, with no scrub
// (specs.md §21.2; flaw 108's second form, where the file saved is made on the copy's own disk). A scrub between the
// two passes takes the corrupt copy again, as its file has a copy ok now, and finds it gone: it lists it as taken
// again, and not as kept where it is, which it is not (the maintainer, 2026-12-18); the next pass drops its row.
func TestAFilesLastCopyCorruptSavedWholeFromAnotherDiskIsTakenIn(t *testing.T) {
	for _, scrub := range []bool{false, true} {
		t.Run(map[bool]string{false: "passes alone", true: "a scrub between"}[scrub], func(t *testing.T) {
			savedFromAnotherDisk(t, scrub)
		})
	}
}

func savedFromAnotherDisk(t *testing.T, scrub bool) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\nsettle = \"0s\"\n[placement]\nnew_files = \"most-free\"\n", "t1", "t2")
	b.spaces = map[string][2]int64{b.dirs["t1"]: {1 << 30, 1 << 28}}
	b.write("t1", "a.mkv", healthyFilm)
	b.scan(true)
	b.now += int64(month)
	b.rot("t1", "a.mkv", rottenFilm)
	b.scrub(ScrubOptions{Apply: true, Quarantine: true})
	b.realClock()
	w := b.viewOf()
	f, _, err := w.Create(t.Context(), ".a.mkv.part", 0o644, viewer)
	if err != nil {
		t.Fatal(err)
	}
	if f.OnDisk() != "t2" {
		t.Fatalf("the file saved is made on %s, want the most free disk", f.OnDisk())
	}
	if _, err := f.WriteAt([]byte(healthyFilm), 0); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if err := w.Rename(t.Context(), ".a.mkv.part", "a.mkv", false, viewer); err != nil {
		t.Fatalf("the save renamed over it: %v", err)
	}
	if b.exists("t1", "media/a.mkv") || b.read("t2", "a.mkv") != healthyFilm {
		t.Fatalf("t1 still holds it: %v", b.exists("t1", "media/a.mkv"))
	}
	b.pass()
	if scrub {
		b.now += int64(month)
		if t1 := diskOf(b.scrub(ScrubOptions{Apply: true, Quarantine: true}), "t1"); !slices.Equal(t1.Again, []string{"a.mkv"}) ||
			len(t1.Kept)+len(t1.Corrupt)+len(t1.Repaired)+len(t1.Quarantined)+len(t1.Conflict)+len(t1.Changed) != 0 {
			t.Errorf("the scrub between: %+v", *t1)
		}
	}
	b.now += settleNS + 60_000_000_000
	b.pass()
	if got := b.text("SELECT group_concat(c.disk_id || ' ' || c.state || ' ' || f.state, ', ') FROM copies c JOIN files f ON f.id = c.file_id"); got != "t2 ok unprotected" {
		t.Errorf("the copies and their file: %s", got)
	}
	if got := b.text("SELECT group_concat(disk_id || ' ' || reason, ', ') FROM trash"); got != "t1 overwritten" {
		t.Errorf("the trash holds %s, want the copy replaced", got)
	}
	if open := b.openViewOps(); len(open) != 0 {
		t.Errorf("not taken in: %+v", open)
	}
	if got := b.presented("a.mkv"); got != "t2" {
		t.Errorf("the view presents a.mkv from %q", got)
	}
}

// A repair by hand of a corrupt copy whose name holds no file any more says that it changed, for the next pass, as its
// outcomes always said (api/schemas/repair.schema.json), though the scrub now tells such a copy gone (the maintainer,
// 2026-12-18).
func TestARepairOfACorruptCopyGoneSaysItChanged(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\nsettle = \"0s\"\n", "t1", "t2")
	b.write("t1", "a.mkv", healthyFilm)
	b.scan(true)
	b.now += int64(month)
	b.rot("t1", "a.mkv", rottenFilm)
	b.scrub(ScrubOptions{Apply: true, Quarantine: true})
	b.remove("t1", "a.mkv")
	if out := b.repair(RepairOptions{Apply: true}); len(out.Items) != 1 || out.Items[0].Outcome != trash.OutcomeChanged {
		t.Errorf("the repair: %+v", out.Items)
	}
}

// nonEmpty gives a list of the one path given, or none for "".
func nonEmpty(path string) []string {
	if path == "" {
		return nil
	}
	return []string{path}
}

package jobs

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/trash"
)

// versionsBench gives two disks, or three, that hold Films/x.mkv in sync, hashed, the clock a moment later.
func versionsBench(t *testing.T, ids ...string) *bench {
	t.Helper()
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", ids...)
	for _, id := range ids {
		b.write(id, "Films/x.mkv", "the film")
	}
	b.scan(true)
	b.settle()
	b.realClock()
	pastTick()
	return b
}

// duePasses runs passes, each once everything is due, and gives what the last did.
func (b *bench) duePasses(n int) *Outcome {
	b.t.Helper()
	var out *Outcome
	for range n {
		b.realClock()
		b.now += settleNS + 60_000_000_000
		out = b.pass()
	}
	return out
}

// recorded checks that the row of each copy says what its disk holds, and that Atoll's own view presents the copy on
// want at its size and time.
func (b *bench) recorded(want string) {
	b.t.Helper()
	for _, id := range b.ids() {
		info, err := os.Lstat(filepath.Join(b.dirs[id], "media", "Films/x.mkv"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			b.t.Fatal(err)
		}
		if n := b.count("SELECT count(*) FROM copies WHERE disk_id = ? AND size = ? AND mtime_ns = ?", id, info.Size(), info.ModTime().UnixNano()); n != 1 {
			b.t.Errorf("the row on %s is %s, and its disk holds %d bytes of %d", id,
				b.text("SELECT size || ' bytes of ' || mtime_ns FROM copies WHERE disk_id = ?", id), info.Size(), info.ModTime().UnixNano())
		}
		if id != want {
			continue
		}
		n, err := b.treeOf().Lookup(b.t.Context(), "Films/x.mkv")
		if err != nil || n == nil || n.Disk != id || n.Size != info.Size() || n.MtimeNS != info.ModTime().UnixNano() {
			b.t.Errorf("the view presents %+v (%v), want the copy on %s, %d bytes of %d", n, err, id, info.Size(), info.ModTime().UnixNano())
		}
	}
}

// Two copies of a file edited directly, each its own way: a conflict, whose rows say the size and time of each version,
// as the view presents them, and so does each change made to a version since, whatever way it is made. Nothing is
// decided of it, and nothing is written to a disk (specs.md §15.4, §15.7; conformance/models/README.md, flaw 125, the
// maintainer's remedy of 2026-12-19). Before, the rows kept the size and times from before the edits: a program that
// read the file through the view got it cut short, until the user resolved the conflict.
func TestTheRowsOfAConflictSayWhatTheirDisksHold(t *testing.T) {
	b := versionsBench(t, "t1", "t2")
	for _, id := range b.ids() {
		b.write(id, "Films/x.mkv", "the film, another and longer cut made on "+id)
	}
	out := b.duePasses(1)
	if !slices.Equal(out.Decisions, []Decision{{Path: "Films/x.mkv", Kind: "conflict"}}) {
		t.Fatalf("%+v", out.Decisions)
	}
	b.recorded("t1")
	changes := []struct {
		name string
		make func()
	}{
		{"written into", func() { b.write("t1", "Films/x.mkv", "shorter") }},
		{"replaced", func() {
			b.write("t1", "Films/new.part", "the film, saved again by another program")
			b.rename("t1", "Films/new.part", "Films/x.mkv")
		}},
		{"touched", func() {
			when := time.Unix(1_500_000_000, 0)
			if err := os.Chtimes(filepath.Join(b.dirs["t1"], "media", "Films/x.mkv"), when, when); err != nil {
				t.Fatal(err)
			}
		}},
		{"both at once", func() {
			b.write("t1", "Films/x.mkv", "one more on t1")
			b.write("t2", "Films/x.mkv", "and one on t2")
		}},
	}
	for _, c := range changes {
		pastTick()
		c.make()
		out := b.duePasses(1)
		if len(out.Decisions)+len(out.Operations) != 0 || out.Waiting != 0 || len(out.WaitDisks) != 0 {
			t.Errorf("%s: the pass decides %+v, does %+v, and leaves %d waiting on %v", c.name, out.Decisions, out.Operations, out.Waiting, out.WaitDisks)
		}
		b.recorded("t1")
	}
	if got := b.text("SELECT state FROM files"); got != "conflict" {
		t.Errorf("the file is %q, want a conflict", got)
	}
	if n := b.count("SELECT count(*) FROM copies WHERE verified_ns IS NOT NULL"); n != 0 {
		t.Errorf("%d versions say they were verified", n)
	}
}

// A change to a version of a file in conflict makes it no version of today: who made the copy, and when it was first
// seen, stay, so that nothing but its user's choice decides which version counts (specs.md §7, §15.7).
func TestAChangeToAVersionKeepsWhoseItIs(t *testing.T) {
	b := versionsBench(t, "t1", "t2")
	for _, id := range b.ids() {
		b.write(id, "Films/x.mkv", "a cut made on "+id+" alone")
	}
	b.duePasses(1)
	b.exec("UPDATE copies SET created_by = 'atoll' WHERE disk_id = 't2'")
	said := "SELECT group_concat(disk_id || ' ' || created_by || ' ' || first_seen_ns, ', ') FROM copies"
	before := b.text(said)
	pastTick()
	b.write("t2", "Films/new.part", "another file on t2")
	b.rename("t2", "Films/new.part", "Films/x.mkv")
	b.duePasses(1)
	b.recorded("t1")
	if got := b.text(said); got != before {
		t.Errorf("the rows say %s, want %s", got, before)
	}
}

// A dry run records nothing of a version that changed, and a job of the file left running, which a reprise could not
// conclude, leaves every version as its row says (specs.md §15.4, §17.2).
func TestAVersionThatChangedIsNotRecordedYet(t *testing.T) {
	for _, dry := range []bool{true, false} {
		b := versionsBench(t, "t1", "t2")
		for _, id := range b.ids() {
			b.write(id, "Films/x.mkv", "a cut made on "+id+" alone")
		}
		b.duePasses(1)
		if !dry {
			b.exec("INSERT INTO jobs(kind, file_id, src_disk, dst_disk, state) SELECT 'replicate', id, 't1', 't2', 'running' FROM files")
		}
		size := b.text("SELECT size FROM copies WHERE disk_id = 't1'")
		pastTick()
		b.write("t1", "Films/x.mkv", "a longer cut made on t1 since")
		b.realClock()
		b.now += settleNS + 60_000_000_000
		if dry {
			b.dryPass()
		} else {
			b.pass()
		}
		if got := b.text("SELECT size FROM copies WHERE disk_id = 't1'"); got != size {
			t.Errorf("dry %v: the row says %s bytes, want the %s it had", dry, got, size)
		}
	}
}

// A copy of a corrupt file that its user edits, directly, is presented at the size it has, while a repair has yet to
// say what the file is: the repair still sees that it changed, and makes the file a conflict, no other copy being
// healthy (specs.md §15.4, §16.1; conformance/models/README.md, flaw 125, its second form, the maintainer's remedy of
// 2026-12-19, "the real size"). Before, it was read cut short until then.
func TestACopyOfACorruptFileThatChangedIsPresentedAtItsSize(t *testing.T) {
	b := versionsBench(t, "t1", "t2")
	b.exec("UPDATE copies SET state = 'corrupt', verified_ns = NULL WHERE disk_id = 't1'")
	b.exec("UPDATE files SET state = 'corrupt'")
	said := "SELECT mtime_ns || ' ' || ctime_ns || ' ' || file_key || ' ' || verified_ns FROM copies WHERE disk_id = 't2'"
	before := b.text(said)
	b.write("t2", "Films/x.mkv", "the film, t2's own and longer cut")
	out := b.duePasses(2)
	if len(out.Decisions)+len(out.Operations) != 0 {
		t.Errorf("the pass decides %+v, does %+v", out.Decisions, out.Operations)
	}
	n, err := b.treeOf().Lookup(t.Context(), "Films/x.mkv")
	if err != nil || n == nil || n.Disk != "t2" || n.Size != int64(len("the film, t2's own and longer cut")) {
		t.Errorf("the view presents %+v (%v), want the copy on t2 at its size", n, err)
	}
	if got := b.text(said); got != before {
		t.Errorf("its row says %s, want %s: a repair must see that it changed", got, before)
	}
	if got := b.text("SELECT state FROM files"); got != "corrupt" {
		t.Errorf("the file is %q, want it corrupt until a repair", got)
	}
}

// A stale copy its user edits before it goes to the trash is a version of its file, in conflict, like the others: once
// it is the one kept, by atoll conflicts resolve or as the others went, the view presents it and it is copied again
// (specs.md §15.4, §15.7; conformance/models/README.md, flaw 126, the maintainer's remedy of 2026-12-19, "a version like
// the others"). Before, it stayed stale: the view presented nothing at the path, and nothing copied the file again, for
// good.
func TestAStaleCopyEditedIsAVersionLikeTheOthers(t *testing.T) {
	for _, resolve := range []bool{true, false} {
		b := versionsBench(t, "t1", "t2")
		b.gone[b.dirs["t2"]] = true
		pastTick()
		b.write("t1", "Films/x.mkv", "the film, longer")
		b.duePasses(1)
		if got := b.text("SELECT state FROM copies WHERE disk_id = 't2'"); got != "stale" {
			t.Fatalf("the copy on t2 is %q, want it stale", got)
		}
		delete(b.gone, b.dirs["t2"])
		b.write("t2", "Films/x.mkv", "the film, t2's own cut")
		if out := b.duePasses(1); !slices.Contains(out.Decisions, Decision{Path: "Films/x.mkv", Kind: "conflict"}) {
			t.Fatalf("%+v", out.Decisions)
		}
		if resolve {
			session, err := trash.Open(t.Context(), b.db, b.config, b, true)
			if err != nil {
				t.Fatal(err)
			}
			sum, err := session.Resolve(t.Context(), "Films/x.mkv", "t2", func(*trash.ResolveItem) error { return nil })
			session.Close()
			if err != nil || !sum.Resolved {
				t.Fatalf("%+v, %v", sum, err)
			}
		} else {
			b.remove("t1", "Films/x.mkv")
		}
		b.duePasses(4)
		n, err := b.treeOf().Lookup(t.Context(), "Films/x.mkv")
		if err != nil || n == nil || n.Size != int64(len("the film, t2's own cut")) {
			t.Errorf("resolve %v: the view presents %+v (%v), want the version kept", resolve, n, err)
		}
		if n := b.count("SELECT count(*) FROM copies WHERE state = 'ok' AND size = ?", len("the film, t2's own cut")); n != 2 {
			t.Errorf("resolve %v: %d copies in sync of the version kept, want 2: %s", resolve, n,
				b.text("SELECT group_concat(disk_id || ' ' || state, ', ') FROM copies"))
		}
	}
}

// A stale copy nobody changed, of a file in conflict, is the version its user keeps as any other: kept, by atoll
// conflicts resolve or as the only one left, it is the file's current version, in sync, presented, and copied again
// (specs.md §15.7, §15.12; conformance/models/README.md, flaw 126, its third form, the maintainer's remedy of
// 2026-12-19, "the copy kept is in sync"). Before, it stayed stale: the view presented nothing at the path, and nothing
// copied the file again, for good.
func TestAStaleCopyKeptIsInSync(t *testing.T) {
	for _, how := range []string{"resolved", "the others deleted at once", "the others deleted one by one"} {
		t.Run(how, func(t *testing.T) {
			b := versionsBench(t, "t1", "t2", "t3")
			b.gone[b.dirs["t3"]] = true
			pastTick()
			b.write("t1", "Films/x.mkv", "the film, longer")
			b.duePasses(2)
			if got := b.text("SELECT state FROM copies WHERE disk_id = 't3'"); got != "stale" {
				t.Fatalf("the copy on t3 is %q, want it stale", got)
			}
			pastTick()
			b.write("t1", "Films/x.mkv", "the film, t1's own cut")
			b.write("t2", "Films/x.mkv", "the film, t2's own and longer cut")
			if out := b.duePasses(1); !slices.Contains(out.Decisions, Decision{Path: "Films/x.mkv", Kind: "conflict"}) {
				t.Fatalf("%+v", out.Decisions)
			}
			delete(b.gone, b.dirs["t3"])
			b.duePasses(2)
			if got := b.text("SELECT state FROM files") + " " + b.readMedia("t3", "Films/x.mkv"); got != "conflict the film" {
				t.Fatalf("with t3 back: %q", got)
			}
			switch how {
			case "resolved":
				session, err := trash.Open(t.Context(), b.db, b.config, b, true)
				if err != nil {
					t.Fatal(err)
				}
				sum, err := session.Resolve(t.Context(), "Films/x.mkv", "t3", func(*trash.ResolveItem) error { return nil })
				session.Close()
				if err != nil || !sum.Resolved {
					t.Fatalf("%+v, %v", sum, err)
				}
			case "the others deleted at once":
				b.remove("t1", "Films/x.mkv")
				b.remove("t2", "Films/x.mkv")
			default:
				b.remove("t1", "Films/x.mkv")
				b.duePasses(2)
				b.remove("t2", "Films/x.mkv")
			}
			b.duePasses(4)
			n, err := b.treeOf().Lookup(t.Context(), "Films/x.mkv")
			if err != nil || n == nil || n.Size != int64(len("the film")) {
				t.Errorf("the view presents %+v (%v), want the version kept", n, err)
			}
			if n := b.count("SELECT count(*) FROM copies WHERE state = 'ok' AND size = ?", len("the film")); n != 2 {
				t.Errorf("%d copies in sync of the version kept, want 2: %s; the file is %s", n,
					b.text("SELECT group_concat(disk_id || ' ' || state, ', ') FROM copies"), b.text("SELECT group_concat(state) FROM files"))
			}
		})
	}
}

// A copy still to make of a file in conflict, stopped once its part held the version its source had then, is made again
// from nothing once that source changed: the row of a version says what its disk holds (flaw 125), so that a resume,
// which trusts the chunks recorded, made a copy of both versions, recorded in sync and verified, and gave the file its
// hash (found by TLC in AsideRewrite's trace, on 2026-12-19, in the build of that remedy).
func TestACopyOfAConflictMakesNoMixOfTwoVersions(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nmode = \"manual\"\nsettle = \"0s\"\n", "t1", "t2", "t3")
	before := bytes.Repeat([]byte("0123456789abcdef"), (2*4<<20)/16)
	if err := os.WriteFile(filepath.Join(b.dirs["t1"], "media", "a"), before, 0o644); err != nil {
		t.Fatal(err)
	}
	b.scan(false)
	b.replicateStopping("a", "copied")
	if n := b.count("SELECT count(*) FROM job_chunks"); n != 2 {
		t.Fatalf("%d chunks are recorded, want the two of the part", n)
	}
	after := slices.Concat(bytes.Repeat([]byte("fedcba9876543210"), (2*4<<20)/16), []byte("and more"))
	b.changeAgain("t1", "a", string(after))
	b.write("t3", "a", "another version")
	pastTick()
	for range 3 {
		b.realClock()
		b.now += int64(time.Minute)
		b.passPowered(always(false))
	}
	if got := b.text("SELECT state FROM files"); got != "conflict" {
		t.Fatalf("the file is %s, want in conflict", got)
	}
	data, err := os.ReadFile(filepath.Join(b.dirs["t2"], "media", "a"))
	if err != nil || !bytes.Equal(data, after) {
		t.Errorf("t2 holds %d bytes, %v: neither what t1 holds now nor what it held", len(data), err)
	}
}

// So does atoll conflicts resolve, which records what each copy holds now: one that stays unfinished, a disk away, left
// the job of a copy stopped on that disk with the chunks of the version before its source's edit, and the copy made of
// both was recorded in sync and verified (flaw 130 of conformance/models/README.md, the maintainer's remedy of
// 2026-12-19). At copied and at verified the part is left in tmp/, its copy made again from the version there now; at
// placed the copy is at its place, of the version before, whole: it gives neither its file nor its source a hash.
func TestACopyAResolveLeftMakesNoMixOfTwoVersions(t *testing.T) {
	for point, whole := range map[string]string{"copied": "after", "verified": "after", "placed": "before"} {
		t.Run(point, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nmode = \"manual\"\nsettle = \"0s\"\n", "t1", "t2", "t3")
			before := bytes.Repeat([]byte("0123456789abcdef"), (2*4<<20)/16)
			if err := os.WriteFile(filepath.Join(b.dirs["t1"], "media", "a"), before, 0o644); err != nil {
				t.Fatal(err)
			}
			b.scan(false)
			b.replicateStopping("a", point)
			b.gone[b.dirs["t2"]] = true
			b.write("t3", "a", "another version")
			pastTick()
			b.realClock()
			b.now += int64(time.Minute)
			b.passPowered(always(false))
			if got := b.text("SELECT state FROM files"); got != "conflict" {
				t.Fatalf("the file is %s, want in conflict", got)
			}
			after := slices.Concat(bytes.Repeat([]byte("fedcba9876543210"), (2*4<<20)/16), []byte("and more"))
			b.changeAgain("t1", "a", string(after))
			b.gone[b.dirs["t3"]] = true
			if sum, _ := b.resolve("a", "t1"); sum.Resolved {
				t.Fatal("the resolve ended the conflict, two disks away")
			}
			delete(b.gone, b.dirs["t2"])
			for range 3 {
				b.realClock()
				b.now += int64(time.Minute)
				b.passPowered(always(false))
			}
			want := map[string][]byte{"before": before, "after": after}[whole]
			data, err := os.ReadFile(filepath.Join(b.dirs["t2"], "media", "a"))
			if err != nil || !bytes.Equal(data, want) {
				t.Errorf("t2 holds %d bytes, %v, which are not those of the version %s the edit", len(data), err, whole)
			}
			if whole == "before" {
				if got := b.text("SELECT coalesce(hex(f.blake3), '') || ' ' || (c.verified_ns IS NOT NULL) FROM files f JOIN copies c ON c.file_id = f.id AND c.disk_id = 't1'"); got != " 0" {
					t.Errorf("the file's hash and whether its source is verified: %q, want neither, as that hash is of the version before", got)
				}
			}
		})
	}
}

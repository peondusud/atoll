package jobs

import (
	"slices"
	"syscall"
	"testing"
	"time"
)

// A dry run decides of the files below a folder renamed on a disk what the real pass after it decides: here a file
// whose copy on that disk waits elsewhere, pending, as its rename found its name taken, which reads moved and stays at
// its path, decided on what that copy does (followers, hasMoved; specs.md §15.12). On t2, s.mkv moves out to
// Other/s.mkv, which t1's own file holds, while t1 renames it to s2.mkv: t2's copy waits at Other/s.mkv. Then t2's
// Shows/D goes to Shows/E; a first pass finds it, and the next decides it. Other/s.mkv is corrupt, its one copy found
// so, so that it cannot give way to the copy that waits at its name (flaw 99; one in conflict gives way since flaw
// 157).
func TestADryRunMatchesThePassAfterItBelowAFolderRenamedPastAPendingCopy(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "Shows/D/e1.mkv", "the episode")
	b.write("t2", "Shows/D/e1.mkv", "the episode")
	b.write("t1", "Shows/D/s.mkv", "s")
	b.write("t2", "Shows/D/s.mkv", "s")
	b.write("t1", "Other/s.mkv", "another s, longer")
	b.scan(true)
	b.corruptAll("Other/s.mkv")
	b.now += 60_000_000_000
	b.mkdir("t2", "Other")
	b.rename("t2", "Shows/D/s.mkv", "Other/s.mkv")
	b.rename("t1", "Shows/D/s.mkv", "Shows/D/s2.mkv")
	b.passes(3)
	if got, want := b.filesOf(), "Other/s.mkv, Shows/D/e1.mkv, Shows/D/s2.mkv"; got != want {
		t.Fatalf("before t2's folder is renamed, the catalog holds %s, not %s", got, want)
	}
	b.rename("t2", "Shows/D", "Shows/E")
	b.passes(1)
	b.now += 600_000_000_000
	dry, err := Run(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	after, err := Run(t.Context(), b.db, b.config, b, true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(after.Decisions, Decision{Path: "Shows/D/e1.mkv", Kind: "renamed", To: "Shows/E/e1.mkv"}) ||
		slices.Contains(after.Decisions, Decision{Path: "Shows/D/s2.mkv", Kind: "renamed", To: "Shows/E/s2.mkv"}) {
		t.Errorf("the real pass decides %+v", after.Decisions)
	}
	if !slices.Equal(dry.Decisions, after.Decisions) {
		t.Errorf("the dry run decides %+v, the real pass %+v", dry.Decisions, after.Decisions)
	}
}

// The same with a copy on the renamed disk below a folder its walk cannot open: unknown, its file is decided on nothing
// until it is read, in a dry run as in a real pass (followers; specs.md §15.12). t2's Shows/D goes to Shows/E, whose
// sub t2's walks cannot open.
func TestADryRunMatchesThePassAfterItBelowAFolderRenamedOverOneItCannotOpen(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/D/e1.mkv", "the episode")
		b.write(id, "Shows/D/sub/x.mkv", "x")
	}
	b.scan(true)
	b.now += 60_000_000_000
	b.rename("t2", "Shows/D", "Shows/E")
	b.walkFail[b.dirs["t2"]] = func(call, name string) error {
		if call == "opendir" && name == "sub" {
			return syscall.EACCES
		}
		return nil
	}
	b.passes(1)
	b.now += 600_000_000_000
	dry, err := Run(t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	after, err := Run(t.Context(), b.db, b.config, b, true)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(after.Decisions, func(d Decision) bool { return d.Path == "Shows/D/sub/x.mkv" }) {
		t.Errorf("the real pass decides %+v", after.Decisions)
	}
	if !slices.Equal(dry.Decisions, after.Decisions) {
		t.Errorf("the dry run decides %+v, the real pass %+v", dry.Decisions, after.Decisions)
	}
}

// The same with a copy on the renamed disk found back below the old name, by the user's hand after the rename: moved
// back there, moved back and edited, or made anew there with the first gone. That copy decides its file, which follows
// nothing of the folder's rename, in a dry run as in a real pass (followers, held; specs.md §15.12): a dry run that took
// it for a follower would list its rename to the new name, which the real pass never makes. t2's Shows/D goes to
// Shows/E, then x.mkv comes back to Shows/D on t2.
func TestADryRunMatchesThePassAfterItBelowAFolderRenamedOverACopyFoundBackAtTheOldName(t *testing.T) {
	for _, tc := range []struct {
		name string
		back func(b *bench)
	}{
		{"moved back", func(b *bench) { b.rename("t2", "Shows/E/x.mkv", "Shows/D/x.mkv") }},
		{"moved back and edited", func(b *bench) {
			b.rename("t2", "Shows/E/x.mkv", "Shows/D/x.mkv")
			b.write("t2", "Shows/D/x.mkv", "x, edited at its old place")
		}},
		{"made anew", func(b *bench) {
			b.remove("t2", "Shows/E/x.mkv")
			b.write("t2", "Shows/D/x.mkv", "x, made anew")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nreplicas = 0\n", "t1", "t2")
			// The change times are the machine's: the clock goes past them, so that a change settles.
			b.now = time.Now().UnixNano()
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/D/e1.mkv", "the episode")
				b.write(id, "Shows/D/x.mkv", "x")
			}
			b.scan(true)
			b.now += 60_000_000_000
			b.rename("t2", "Shows/D", "Shows/E")
			tc.back(b)
			b.pass()
			b.now += 600_000_000_000
			dry, err := Run(t.Context(), b.db, b.config, b, false)
			if err != nil {
				t.Fatal(err)
			}
			after, err := Run(t.Context(), b.db, b.config, b, true)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(after.Decisions, Decision{Path: "Shows/D/e1.mkv", Kind: "renamed", To: "Shows/E/e1.mkv"}) ||
				slices.ContainsFunc(after.Decisions, func(d Decision) bool { return d.Path == "Shows/D/x.mkv" && d.Kind == "renamed" }) {
				t.Errorf("the real pass decides %+v", after.Decisions)
			}
			if !slices.Equal(dry.Decisions, after.Decisions) {
				t.Errorf("the dry run decides %+v, the real pass %+v", dry.Decisions, after.Decisions)
			}
		})
	}
}

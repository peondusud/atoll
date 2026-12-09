package jobs

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/trash"
)

// planted is a file another account put in a target's <workdir>/tmp/, an account that can write there, as one that
// owns the disk's work folder can: its descriptor stays open, as that account would keep it to read what Atoll writes
// into the file, and to write into the replica once verified.
type planted struct {
	f   *os.File
	ino uint64
}

const plantedBytes = "someone else's"

func plant(t *testing.T, path string) *planted {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if _, err := f.WriteString(plantedBytes); err != nil {
		t.Fatal(err)
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(int(f.Fd()), &st); err != nil {
		t.Fatal(err)
	}
	return &planted{f: f, ino: st.Ino}
}

// untouched says that Atoll wrote nothing into the planted file, and that the replica of a on t2 is a file of its own,
// never the planted one.
func (p *planted) untouched(t *testing.T, b *bench) {
	t.Helper()
	data := make([]byte, 64)
	n, _ := p.f.ReadAt(data, 0)
	if got := string(data[:n]); got != plantedBytes {
		t.Errorf("the planted file holds %q, want %q", got, plantedBytes)
	}
	var st syscall.Stat_t
	if err := syscall.Stat(filepath.Join(b.dirs["t2"], "media", "a"), &st); err != nil {
		t.Fatalf("no replica: %v", err)
	}
	if st.Ino == p.ino {
		t.Error("the replica is the planted file")
	}
	if got := b.read("t2", "a"); got != "content" {
		t.Errorf("the replica holds %q", got)
	}
}

// jobPart gives the part the replicate job names, "" for none.
func (b *bench) jobPart() string {
	return b.text("SELECT COALESCE(json_extract(payload, '$.part'), '') FROM jobs WHERE kind = 'replicate'")
}

// A file another account puts in tmp/ at the name of the part a copy is about to make, between the operation's journal
// and its part: the part's name is taken, so the copy does not happen, and the reprise of its operation drops the name
// from the job, as the file is not the operation's. The failure keeps it dropped, so the next run makes a part of its
// own and never opens the planted file (specs.md §14.2; scrutineer's finding 10, 2026-12-09).
func TestAFilePlantedAtAPartsNameIsNeverResumed(t *testing.T) {
	b := replicatePool(t)
	tmp := filepath.Join(b.dirs["t2"], "Atoll", "tmp")
	var p *planted
	b.at["journaled"] = func() {
		if err := os.MkdirAll(tmp, 0o700); err != nil {
			t.Fatal(err)
		}
		p = plant(t, filepath.Join(tmp, b.text("SELECT CAST(path2 AS TEXT) FROM ops WHERE kind = 'create' ORDER BY id DESC LIMIT 1")))
	}
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, trash.OutcomeIOError)
	if p == nil {
		t.Fatal("nothing planted")
	}
	if part := b.jobPart(); part != "" {
		t.Errorf("the job names the part %q, the planted file", part)
	}
	items, _ = b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, OutcomeReplicated)
	p.untouched(t, b)
}

// A part of the copy's own, kept for its job to resume, replaced at its name before the resume opens it, by a file
// another account put there: the resume refuses the file and writes nothing to it, frees its name, and makes the part
// again there from nothing, in the same run (specs.md §14.2; scrutineer's finding 10, 2026-12-09). In a tmp/ that
// others can write in, the file may even be the part's own inode, freed: the folder alone refuses it. In one closed to
// them, the inode Atoll recorded of the part does.
func TestAResumeOpensOnlyThePartItself(t *testing.T) {
	for _, tc := range []struct {
		what string
		// replace puts a file of another account at the part's name, once the operation that resumes it is journaled.
		replace func(t *testing.T, tmp, name string) *planted
	}{
		{"in a tmp/ open to the others", func(t *testing.T, tmp, name string) *planted {
			if err := os.Chmod(tmp, 0o777); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(tmp, name)); err != nil {
				t.Fatal(err)
			}
			return plant(t, filepath.Join(tmp, name))
		}},
		{"in a tmp/ closed to them, the part kept at another name", func(t *testing.T, tmp, name string) *planted {
			if err := os.Rename(filepath.Join(tmp, name), filepath.Join(tmp, "kept")); err != nil {
				t.Fatal(err)
			}
			return plant(t, filepath.Join(tmp, name))
		}},
	} {
		t.Run(tc.what, func(t *testing.T) {
			b := replicatePool(t)
			b.replicateStopping("a", "copied")
			tmp := filepath.Join(b.dirs["t2"], "Atoll", "tmp")
			var p *planted
			b.at["journaled"] = func() {
				name := b.jobPart()
				if name == "" {
					t.Fatal("the job resumes no part")
				}
				p = tc.replace(t, tmp, name)
			}
			items, _ := b.replicate("a", ReplicateOptions{Now: true})
			if p == nil {
				t.Fatal("nothing planted")
			}
			only(t, items, OutcomeReplicated)
			p.untouched(t, b)
			if got := b.parts("t2"); len(got) > 1 || len(got) == 1 && got[0] != "kept" {
				t.Errorf("tmp/ holds %q", got)
			}
		})
	}
}

// A part made again at its name, once the one there was gone, is resumed as made then: Atoll takes the part to be the
// inode it last recorded at that name, never the one the first operation recorded (specs.md §14.2).
func TestAPartMadeAgainIsResumedAsMadeAgain(t *testing.T) {
	b := replicatePool(t)
	b.replicateStopping("a", "copied")
	tmp := filepath.Join(b.dirs["t2"], "Atoll", "tmp")
	name := b.jobPart()
	b.at["journaled"] = func() {
		if err := os.Remove(filepath.Join(tmp, name)); err != nil {
			t.Fatal(err)
		}
	}
	b.replicateStopping("a", "copied")
	if got := b.jobPart(); got != name {
		t.Fatalf("the job names the part %q, want %q", got, name)
	}
	// The part made again, held open so that no part made after it can have its inode.
	held, err := os.Open(filepath.Join(tmp, name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	var made syscall.Stat_t
	if err := syscall.Fstat(int(held.Fd()), &made); err != nil {
		t.Fatal(err)
	}
	items, _ := b.replicate("a", ReplicateOptions{Now: true})
	only(t, items, OutcomeReplicated)
	var st syscall.Stat_t
	if err := syscall.Stat(filepath.Join(b.dirs["t2"], "media", "a"), &st); err != nil {
		t.Fatal(err)
	}
	if st.Ino != made.Ino {
		t.Error("the part made again was not resumed")
	}
}

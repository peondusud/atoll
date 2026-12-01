package jobs

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/internal/trash"
)

// The swap of two names on an NTFS disk, whose drivers refuse RENAME_EXCHANGE, through <workdir>/tmp/: the copy at
// the first one's target parked there, the first one moved to its target, then the parked one to the first one's
// place, each step looked at before and after, synced, and both renames journaled before anything moves (specs.md
// §6.1, §15.12, A cycle, §17.2; the maintainer, 2026-12-01).

// ntfsSwapPool is swapPool with t2 an NTFS disk: a at "the file at a" and b at "the file at b, longer" on both disks,
// scanned, the user's swap of a and b on t1 decided, so that the next pass finds both copies of t2 path-taken at each
// other's name. hook, when given, is t2's fault layer from the start of that pass, and counts the exchanges asked for,
// which no NTFS driver gives.
func ntfsSwapPool(t *testing.T) *bench {
	t.Helper()
	b := newBench(t, "t1", "t2")
	b.config.Disks[1].FS = names.NTFS
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "a", "the file at a")
		b.write(id, "b", "the file at b, longer")
	}
	b.scan(true)
	b.rename("t1", "a", "c")
	b.rename("t1", "b", "a")
	b.rename("t1", "c", "b")
	b.pass()
	b.now += 30_000_000_000
	return b
}

const (
	fileAtA = "the file at a"
	fileAtB = "the file at b, longer"
)

// inodeOf gives the inode a name of a disk's media/ leads to, 0 when there is none.
func (b *bench) inodeOf(id, path string) uint64 {
	b.t.Helper()
	info, err := os.Lstat(filepath.Join(b.dirs[id], "media", path))
	if err != nil {
		return 0
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		b.t.Fatal("no inode")
	}
	return st.Ino
}

// tmpNames gives what a disk's <workdir>/tmp/ holds, nothing when it is not there.
func (b *bench) tmpNames(id string) []string {
	b.t.Helper()
	entries, err := os.ReadDir(filepath.Join(b.dirs[id], "Atoll", "tmp"))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// swapped checks that t2 holds each copy at its file's name, each the inode it had, nothing left in tmp/ or planned,
// both renames done, and the rows at their files' paths.
func (b *bench) swapped(inodeA, inodeB uint64) {
	b.t.Helper()
	if got := b.readMedia("t2", "a"); got != fileAtB {
		b.t.Errorf("a on t2 holds %q, want %q", got, fileAtB)
	}
	if got := b.readMedia("t2", "b"); got != fileAtA {
		b.t.Errorf("b on t2 holds %q, want %q", got, fileAtA)
	}
	if got := b.inodeOf("t2", "b"); got != inodeA {
		b.t.Errorf("the copy at b on t2 is inode %d, the copy of a was %d: copied again rather than renamed", got, inodeA)
	}
	if got := b.inodeOf("t2", "a"); got != inodeB {
		b.t.Errorf("the copy at a on t2 is inode %d, the copy of b was %d: copied again rather than renamed", got, inodeB)
	}
	if left := b.tmpNames("t2"); len(left) != 0 {
		b.t.Errorf("t2's tmp/ still holds %q", left)
	}
	if n := b.count("SELECT count(*) FROM ops WHERE state = 'planned'"); n != 0 {
		b.t.Errorf("%d operations left planned", n)
	}
	if n := b.count("SELECT count(*) FROM copies WHERE old_lpath IS NOT NULL OR gone_ns IS NOT NULL"); n != 0 {
		b.t.Errorf("%d rows behind or with a clock running", n)
	}
	if n := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE c.disk_id = 't2' AND c.state = 'ok'"); n != 2 {
		b.t.Errorf("%d copies ok on t2, want 2", n)
	}
}

// A swap of two names on one disk, whose copies on an NTFS disk each wait for the other's name: today they wait as
// path-taken for good, a limit, as no NTFS driver exchanges two names. Through tmp/ they reach their names, each the
// inode it was, with no copy made again and no exchange asked of the driver, both renames journaled and done; on a
// driver without RENAME_NOREPLACE too, as ntfs-3g and lowntfs-3g, which link then unlink at each step; and a pass
// after it has nothing left to do (specs.md §15.12, A cycle).
func TestASwapOnNTFSGoesThroughTmp(t *testing.T) {
	for _, tc := range []struct {
		name   string
		rename error
	}{{"ntfs3", nil}, {"without RENAME_NOREPLACE", syscall.EINVAL}} {
		t.Run(tc.name, func(t *testing.T) {
			b := ntfsSwapPool(t)
			inodeA, inodeB := b.inodeOf("t2", "a"), b.inodeOf("t2", "b")
			exchanges, links := 0, 0
			b.fail[b.dirs["t2"]] = func(call, _ string) error {
				switch call {
				case "exchange":
					exchanges++
					return syscall.EINVAL
				case "link":
					links++
				case "rename":
					return tc.rename
				}
				return nil
			}
			out := b.pass()
			b.fail[b.dirs["t2"]] = nil
			if exchanges != 0 {
				t.Errorf("%d exchanges asked of an NTFS disk", exchanges)
			}
			if tc.rename != nil && links != 3 {
				t.Errorf("%d links, want one for each of the three steps", links)
			}
			if got := outcomeOf(out, KindRename, "a"); got != trash.OutcomeRenamed {
				t.Errorf("the rename of a: %q, want %q (%+v)", got, trash.OutcomeRenamed, out.Operations)
			}
			if got := outcomeOf(out, KindRename, "b"); got != trash.OutcomeRenamed {
				t.Errorf("the rename of b: %q, want %q (%+v)", got, trash.OutcomeRenamed, out.Operations)
			}
			if out.Partial {
				t.Errorf("partial: %+v", out)
			}
			b.swapped(inodeA, inodeB)
			if n := b.count("SELECT count(*) FROM ops WHERE kind = 'rename' AND disk_id = 't2' AND state = 'done'"); n != 2 {
				t.Errorf("%d renames done on t2, want 2", n)
			}
			if n := b.count("SELECT count(*) FROM events WHERE kind = 'op-undone'"); n != 0 {
				t.Errorf("%d op-undone events", n)
			}
			if n := b.count("SELECT count(*) FROM jobs"); n != 0 {
				t.Errorf("%d jobs: the copies were to be renamed, not made again", n)
			}
			next := b.pass()
			if len(next.Operations)+len(next.Decisions) != 0 {
				t.Errorf("another pass did more: %+v", next)
			}
		})
	}
}

// A cycle of three names on one disk reaches an NTFS disk too: two swaps through tmp/, each copy at its name.
func TestACycleOfThreeOnNTFSGoesThroughTmp(t *testing.T) {
	b := newBench(t, "t1", "t2")
	b.config.Disks[1].FS = names.NTFS
	texts := map[string]string{"a": "one", "b": "two, longer", "c": "three, longer still"}
	for _, id := range []string{"t1", "t2"} {
		for name, text := range texts {
			b.write(id, name, text)
		}
	}
	b.scan(true)
	// a to b, b to c, c to a.
	b.rename("t1", "c", "t")
	b.rename("t1", "b", "c")
	b.rename("t1", "a", "b")
	b.rename("t1", "t", "a")
	b.pass()
	b.now += 30_000_000_000
	b.pass()
	for name, want := range map[string]string{"a": "three, longer still", "b": "one", "c": "two, longer"} {
		if got := b.readMedia("t2", name); got != want {
			t.Errorf("%s on t2 holds %q, want %q", name, got, want)
		}
	}
	if left := b.tmpNames("t2"); len(left) != 0 {
		t.Errorf("t2's tmp/ still holds %q", left)
	}
	if n := b.count("SELECT count(*) FROM ops WHERE kind = 'rename' AND state = 'done'"); n != 4 {
		t.Errorf("%d renames done, want two for each of the two swaps", n)
	}
	if n := b.count("SELECT count(*) FROM copies WHERE old_lpath IS NOT NULL OR gone_ns IS NOT NULL"); n != 0 {
		t.Errorf("%d rows behind or with a clock running", n)
	}
}

// A dry run lists a swap on an NTFS disk as a real pass makes it: both renames, to-rename.
func TestADryRunListsASwapOnNTFS(t *testing.T) {
	b := ntfsSwapPool(t)
	out, err := Run(b.t.Context(), b.db, b.config, b, false)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, op := range out.Operations {
		if op.Disk == "t2" && op.Kind == KindRename {
			got = append(got, op.Path+">"+op.To+":"+op.Outcome)
		}
	}
	if want := []string{"a>b:" + OutcomeToRename, "b>a:" + OutcomeToRename}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
	if got := b.readMedia("t2", "a"); got != fileAtA {
		t.Errorf("a dry run moved a: %q", got)
	}
}

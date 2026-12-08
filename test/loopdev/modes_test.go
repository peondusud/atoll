//go:build loopdev

package loopdev

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/peondusud/atoll/internal/names"
	"github.com/peondusud/atoll/internal/view"
)

// TestBranchModes: mergerfs takes at runtime the modes a draining and a failed disk get, NC and RO, and keeps them:
// a file created through the view lands on neither, and a file only on the RO branch is still read (specs.md
// §18, §21.1). A deletion and a rename through the view pass the RO branch over, as mergerfs's action policies leave
// RO branches out: the failed disk's copy stays at its name, and the view presents it there, which is why the daemon
// keeps a failed disk's branch only while a file there has no other copy to read (flaw 63 of
// conformance/models/README.md, failed-branch-alone; specs.md §15.13, §18).
func TestBranchModes(t *testing.T) {
	needRoot(t)
	needMergerfs(t)
	v := newVolume(t, names.Ext4)
	at := mountPoint(t)
	mountVolume(t, v, "", at)
	b := newPassBench(t, v, at)
	pool := viewOf(t, b)
	keep, other := filepath.Join(b.keep, "media"), filepath.Join(at, "media")
	mustDo(t, os.WriteFile(filepath.Join(other, "only-there.mkv"), []byte("x"), 0o644))
	// A third branch, RW, so that a create has somewhere to go: with a minfreespace of its own, as mergerfs's
	// default of 4G leaves out a branch on the guest's memory.
	third := filepath.Join(t.TempDir(), "third")
	mustDo(t, os.MkdirAll(third, 0o755))
	want := keep + "=NC:" + third + "=RW,1M:" + other + "=RO"
	mustDo(t, view.WriteBranches(pool, want))
	got, err := view.ReadBranches(pool)
	mustDo(t, err)
	if got != want {
		t.Errorf("branches %q, want %q", got, want)
	}
	mustDo(t, os.WriteFile(filepath.Join(pool, "new.mkv"), []byte("y"), 0o644))
	if _, err := os.Stat(filepath.Join(third, "new.mkv")); err != nil {
		t.Errorf("a new file did not land on the RW branch: %v", err)
	}
	for _, branch := range []string{keep, other} {
		if _, err := os.Stat(filepath.Join(branch, "new.mkv")); err == nil {
			t.Errorf("a new file landed on %s", branch)
		}
	}
	if data, err := os.ReadFile(filepath.Join(pool, "only-there.mkv")); err != nil || string(data) != "x" {
		t.Errorf("a file only on the RO branch: %q, %v", data, err)
	}

	for _, name := range []string{"deleted.mkv", "renamed.mkv"} {
		for _, branch := range []string{third, other} {
			mustDo(t, os.WriteFile(filepath.Join(branch, name), []byte("z"), 0o644))
		}
	}
	mustDo(t, os.Remove(filepath.Join(pool, "deleted.mkv")))
	mustDo(t, os.Rename(filepath.Join(pool, "renamed.mkv"), filepath.Join(pool, "renamed-new.mkv")))
	for _, c := range []struct {
		what, path string
		there      bool
	}{
		{"deleted, on the RW branch", filepath.Join(third, "deleted.mkv"), false},
		{"deleted, on the RO branch", filepath.Join(other, "deleted.mkv"), true},
		{"deleted, in the view", filepath.Join(pool, "deleted.mkv"), true},
		{"renamed, on the RW branch at the new name", filepath.Join(third, "renamed-new.mkv"), true},
		{"renamed, on the RW branch at the old name", filepath.Join(third, "renamed.mkv"), false},
		{"renamed, on the RO branch at the old name", filepath.Join(other, "renamed.mkv"), true},
		{"renamed, on the RO branch at the new name", filepath.Join(other, "renamed-new.mkv"), false},
		{"renamed, in the view at the old name", filepath.Join(pool, "renamed.mkv"), true},
	} {
		if _, err := os.Stat(c.path); (err == nil) != c.there {
			t.Errorf("a file %s: there %v, want %v (%v)", c.what, err == nil, c.there, err)
		}
	}
}

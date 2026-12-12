//go:build flaws

package jobs

import (
	"strings"
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/view"
	"github.com/peondusud/atoll/internal/view/writer"
)

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 79 (conformance/models/README.md): a replacement through the view onto a name it presents from another disk
// than its source's (the maintainer's decision 8 of 2026-12-09), its copy replaced sent to the trash of that other
// disk, which is then failed, or taken out of the pool, before any pass. jobs.carriedOut reads the view's operations
// done on the copy's disk, the rename's, and never the trash's: the copy of the file replaced on that disk reads
// unknown, which holds nothing back and decides nothing, the file renamed waits for a name the catalog says is taken
// (path-taken) at every pass, and the operation stays open for good. Nothing is lost.
func TestFlaw79AViewReplacementAcrossDisksWhoseTrashDiskIsThenTakenOutSettles(t *testing.T) {
	for _, how := range []string{"failed", "retired"} {
		t.Run(how, func(t *testing.T) {
			b := acrossPool(t, "propagate", "t1", []string{"t2"})
			if got := b.presented("Films/b.mkv"); got != "t2" {
				t.Fatalf("b.mkv presented from %q", got)
			}
			if err := b.viewOf().Rename(t.Context(), "Films/a.mkv", "Films/b.mkv", false, viewer); err != nil {
				t.Fatal(err)
			}
			b.takeOut("t2", how)
			for range 4 {
				b.settle()
				b.now += settleNS + 60_000_000_000
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
			}
			if got := b.readMedia("t1", "Films/b.mkv"); got != "the film at a" {
				t.Errorf("t1 holds at b.mkv %q", got)
			}
			if got := b.text("SELECT group_concat(CAST(lpath AS TEXT), ' ') FROM files"); got != "Films/b.mkv" {
				t.Errorf("the catalog holds %s", got)
			}
			if got := b.text("SELECT group_concat(state, ' ') FROM files"); got != "ok" {
				t.Errorf("the file's states: %s", got)
			}
			if got := b.presented("Films/b.mkv"); got != "t1" {
				t.Errorf("the view presents b.mkv from %q, want t1", got)
			}
			if out := b.pass(); len(out.Decisions) != 0 || len(out.Operations) != 0 {
				t.Errorf("one more pass still decides %+v and runs %+v", out.Decisions, out.Operations)
			}
		})
	}
}

// Flaw 80 (conformance/models/README.md): a new file Atoll's own view moved to another disk once a write ran out of
// space (view.move_on_enospc, specs.md §21.2), the disk it went to, which holds its only copy, then failed or taken out
// of the pool before any pass recorded it. The file went with that disk; the view's creation of it and its move are
// to be taken in all the same, as nothing will ever show them. Before, both stayed open for good, the view presenting
// the file from a disk never read again and closing the folders' gate at its name. The disk it left failed instead
// settles (no flaw).
func TestFlaw80AViewMoveWhoseDiskIsThenTakenOutSettles(t *testing.T) {
	for _, which := range []string{"went to"} {
		for _, how := range []string{"failed", "retired"} {
			t.Run(which+", "+how, func(t *testing.T) {
				b := newBench(t, "t1", "t2")
				b.write("t1", "Films/a.mkv", "x")
				b.write("t2", "Films/a.mkv", "x")
				b.scan(true)
				c, err := config.Parse([]byte(strings.Replace(b.base, "[view]\n", "[view]\nmove_on_enospc = true\n", 1)))
				if err != nil {
					t.Fatal(err)
				}
				saved := b.config
				b.config = c
				w := b.viewOf()
				b.config = saved
				f, _, err := w.Create(t.Context(), "Films/new.mkv", 0o644, viewer)
				if err != nil {
					t.Fatal(err)
				}
				full := f.OnDisk()
				other := map[string]string{"t1": "t2", "t2": "t1"}[full]
				if _, err := f.WriteAt([]byte("first part "), 0); err != nil {
					t.Fatal(err)
				}
				b.fail[b.dirs[full]] = func(call, name string) error {
					if call == "write" && name == "new.mkv" {
						return syscall.ENOSPC
					}
					return nil
				}
				if _, err := f.WriteAt([]byte("second part"), 11); err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
				delete(b.fail, b.dirs[full])
				gone := other
				if which == "left" {
					gone = full
				}
				b.takeOut(gone, how)
				for range 4 {
					b.settle()
					b.now += settleNS + 60_000_000_000
				}
				if open := b.openViewOps(); len(open) != 0 {
					t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
				}
				if got := b.presented("Films/new.mkv"); got != "" {
					t.Errorf("the view presents Films/new.mkv from %s", got)
				}
			})
		}
	}
}

// Flaw 81 (conformance/models/README.md): a folder's rename or removal through the view, done on every disk that
// holds it, then one of those disks failed before any pass: the failed disk's entries stay at the old names, each
// pass queues a folder's job and a rename for that disk, which end disk-unavailable, and the operation is never taken
// in (taking the disk out settles it).
func TestFlaw81AViewFolderOperationWhoseDiskIsThenTakenOutSettles(t *testing.T) {
	cases := []struct{ op, gone, how string }{
		{"rename", "t1", "failed"}, {"rename", "t2", "failed"},
		{"rmdir", "t1", "failed"}, {"rmdir", "t2", "failed"},
	}
	for _, c := range cases {
		t.Run(c.op+", "+c.gone+", "+c.how, func(t *testing.T) {
			b := newBench(t, "t1", "t2")
			for _, id := range []string{"t1", "t2"} {
				b.write(id, "Shows/D/x.mkv", "x")
				b.mkdir(id, "Shows/E")
			}
			b.scan(true)
			var err error
			switch c.op {
			case "rename":
				err = b.viewOf().Rename(t.Context(), "Shows/D", "Shows/F", false, viewer)
			case "rmdir":
				err = b.viewOf().Rmdir(t.Context(), "Shows/E", viewer)
			}
			if err != nil {
				t.Fatal(err)
			}
			b.takeOut(c.gone, c.how)
			for range 4 {
				b.settle()
				b.now += settleNS + 60_000_000_000
			}
			if open := b.openViewOps(); len(open) != 0 {
				t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
			}
			if out := b.pass(); len(out.Decisions) != 0 || len(out.Operations) != 0 {
				t.Errorf("one more pass still decides %+v and runs %+v", out.Decisions, out.Operations)
			}
		})
	}
}

// Flaw 80 (conformance/models/README.md), its other kinds: what the view made or wrote on the disk it presents from, a
// file made, a symbolic link, a hard link, a write, an extended attribute, a folder made, then that disk failed or
// taken out of the pool before any pass. No walk will ever show it, and the operation stays open for good, holding
// back the later ones at its paths.
func TestFlaw80AViewOperationWhoseDiskIsThenTakenOutSettles(t *testing.T) {
	for _, op := range []string{"create", "symlink", "link", "write", "xattr", "mkdir"} {
		for _, how := range []string{"failed", "retired"} {
			t.Run(op+", "+how, func(t *testing.T) {
				b := newBench(t, "t1", "t2")
				b.write("t1", "Films/a.mkv", "x")
				b.write("t2", "Films/a.mkv", "x")
				b.scan(true)
				gone := b.presented("Films/a.mkv")
				w := b.viewOf()
				var err error
				switch op {
				case "create":
					var f *writer.File
					if f, _, err = w.Create(t.Context(), "Films/new.mkv", 0o644, viewer); err == nil {
						gone = f.OnDisk()
						if _, err = f.WriteAt([]byte("new"), 0); err == nil {
							err = f.Close()
						}
					}
				case "symlink":
					_, err = w.Symlink(t.Context(), "Films/s", "a.mkv", viewer)
				case "link":
					_, err = w.Link(t.Context(), "Films/a.mkv", "Films/b.mkv", viewer)
				case "mkdir":
					var n *view.Node
					if n, err = w.Mkdir(t.Context(), "Films/G", 0o755, viewer); err == nil {
						gone = n.Disk
					}
				case "write", "xattr":
					n, lerr := w.Tree().Lookup(t.Context(), "Films/a.mkv")
					if lerr != nil {
						t.Fatal(lerr)
					}
					if op == "xattr" {
						err = w.SetXattr(t.Context(), "Films/a.mkv", n, "user.probe", []byte("v"), 0, viewer)
						break
					}
					var f *writer.File
					if f, err = w.Open(t.Context(), "Films/a.mkv", n, viewer); err == nil {
						if _, err = f.WriteAt([]byte("y"), 0); err == nil {
							err = f.Close()
						}
					}
				}
				if err != nil {
					t.Fatal(err)
				}
				b.takeOut(gone, how)
				for range 4 {
					b.settle()
					b.now += settleNS + 60_000_000_000
				}
				if open := b.openViewOps(); len(open) != 0 {
					t.Errorf("%d operations of the view no pass takes in: %+v", len(open), open)
				}
				if out := b.pass(); len(out.Decisions) != 0 || len(out.Operations) != 0 {
					t.Errorf("one more pass still decides %+v and runs %+v", out.Decisions, out.Operations)
				}
			})
		}
	}
}

package ops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peondusud/atoll/internal/catalog"
)

// A reprise that finds the copy at neither of its operation's names syncs the folder of neither (specs.md §17.2;
// conformance/models/README.md, flaw 119, the maintainer's remedy of 2026-12-19, "nothing moved, nothing synced"):
// another process of Atoll's may be moving that very copy, whose name in the library would go from the disk for good
// before its name in the trash is there.
func TestARepriseThatFindsTheCopyAtNeitherNameSyncsNoFolder(t *testing.T) {
	const elsewhere = "Atoll/trash/2026-01-01/9/Films/a"
	trash := func(p *pool) *Op { return p.beginTrash("Films/a", p.copyRow("Films/a")) }
	rename := func(p *pool) *Op {
		return &Op{ID: 7, Disk: "t1", Kind: catalog.OpRename, Path: "Films/a", Path2: "Films/b", FileKey: p.copyRow("Films/a").FileKey.String}
	}
	for _, tc := range []struct {
		name    string
		begin   func(p *pool) *Op
		resolve func(p *pool, d *Disk, op *Op) error
	}{
		{"a deletion of the view", trash, func(p *pool, d *Disk, op *Op) error {
			done, _, err := d.ResolveViewTrash(p.t.Context(), p.db, op, nil)
			if done {
				p.t.Error("the deletion is done")
			}
			return err
		}},
		{"a rename of the view", rename, func(p *pool, d *Disk, op *Op) error {
			done, err := d.ResolveViewRename(op)
			if done {
				p.t.Error("the rename is done")
			}
			return err
		}},
		{"a deletion of a pass", trash, func(p *pool, d *Disk, op *Op) error {
			return d.recoverTrash(p.t.Context(), p.db, op, nil, repriseNow, retention, &Recovered{})
		}},
	} {
		// taken says that another file took the copy's name since.
		for _, taken := range []bool{false, true} {
			name := tc.name
			if taken {
				name += ", another file at the copy's name since"
			}
			t.Run(name, func(t *testing.T) {
				p := newPool(t, func(mount string) {
					put(t, mount, "media/Films/a", "film")
					put(t, mount, "media/Films/other", "x")
				})
				p.t = t
				op := tc.begin(p)
				to := filepath.Join(p.mount, filepath.FromSlash(elsewhere))
				if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Join(p.mount, "media", "Films", "a"), to); err != nil {
					t.Fatal(err)
				}
				if taken {
					put(t, p.mount, "media/Films/a", "another")
				}
				var syncs []string
				d := p.disk(func(call, name string) error {
					if strings.HasPrefix(call, "sync") {
						syncs = append(syncs, call+" "+name)
					}
					return nil
				})
				before := len(syncs)
				if err := tc.resolve(p, d, op); err != nil {
					t.Fatal(err)
				}
				// The way to the target is synced first, before any look: the library's folder is on it for a rename alone.
				want := 0
				if op.Kind == catalog.OpRename {
					want = 1
				}
				got := 0
				for _, s := range syncs[before:] {
					if strings.HasSuffix(s, " Films") || strings.HasSuffix(s, " a") {
						got++
					}
				}
				if got != want {
					t.Errorf("the syncs: %q; want %d of the library's folder", syncs[before:], want)
				}
				if !holding(p.mount, elsewhere, "film") || taken != holding(p.mount, "media/Films/a", "another") {
					t.Error("something moved")
				}
			})
		}
	}
}

package fusefs

import (
	"context"
	"slices"
	"sync"
	"syscall"

	"github.com/hanwen/go-fuse/v2/fs"

	"github.com/peondusud/atoll/internal/view"
)

type opened interface {
	look() (*view.Node, error)
}

func (f *file) look() (*view.Node, error) {
	disk, st, err := f.f.Info()
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller answers for it
	}
	return view.NodeOfStat(disk, &st, ""), nil
}

func (f *wfile) look() (*view.Node, error) {
	st, err := f.f.Info()
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller answers for it
	}
	return view.NodeOfStat(f.f.OnDisk(), &st, ""), nil
}

func sameCopy(a, b *view.Node) bool {
	return b.Kind == view.NodeFile && (b.FileKey == "" || a.Disk == b.Disk && a.FileKey == b.FileKey)
}

func readsAnother(fh fs.FileHandle, v *view.Node) *view.Node {
	o, ok := fh.(opened)
	if !ok {
		return nil
	}
	own, err := o.look()
	if err != nil || v != nil && sameCopy(own, v) {
		return nil
	}
	return own
}

type writers struct {
	mu   sync.Mutex
	open []*wfile
}

func (w *writers) add(f *wfile) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.open = append(w.open, f)
}

func (w *writers) drop(f *wfile) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.open = slices.DeleteFunc(w.open, func(g *wfile) bool { return g == f })
}

func (w *writers) anyHolds(v *view.Node) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.ContainsFunc(w.open, func(f *wfile) bool {
		own, err := f.look()
		return err == nil && sameCopy(own, v)
	})
}

func (w *writers) one() *wfile {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.open) == 0 {
		return nil
	}
	return w.open[0]
}

func (n *node) changesAnother(fh fs.FileHandle, v *view.Node) *wfile {
	f, ok := fh.(*wfile)
	if !ok && v == nil {
		f = n.writers.one()
	}
	if f == nil {
		return nil
	}
	if own, err := f.look(); err == nil && v != nil && sameCopy(own, v) {
		return nil
	}
	return f
}

func (n *node) isNoMore(v *view.Node) bool {
	return n.copy != 0 && copyOf(n.numbers, v) != n.copy && !n.writers.anyHolds(v)
}

func copyOf(numbers *view.Numbers, v *view.Node) uint64 {
	if v.Kind != view.NodeFile || v.FileKey == "" {
		return 0
	}
	return numbers.Link(v.Disk, v.FileKey)
}

func (n *node) presents(ctx context.Context) (*view.Node, syscall.Errno) {
	if _, parent := n.Parent(); parent == nil && !n.IsRoot() {
		return nil, syscall.ENOENT
	}
	return n.lookup(ctx, n.logical())
}

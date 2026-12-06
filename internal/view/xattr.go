package view

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"github.com/peondusud/atoll/internal/catalog"
	"github.com/peondusud/atoll/internal/fsx"
	"github.com/peondusud/atoll/internal/integrity"
	"github.com/peondusud/atoll/internal/solver"
)

// WithXattrsFromCatalog says whether the view gives the user. attributes of a file or a folder from a look's read that
// the catalog vouches for, rather than from its disk, view.xattrs_from_catalog (specs.md §21.2), and gives the tree.
func (t *Tree) WithXattrsFromCatalog(on bool) *Tree {
	t.xattrsFromCatalog = on
	return t
}

// Xattrs gives the extended attributes a path presents, those of the user. namespace, from the copy or the entry it
// presents, on its disk alone, which a read wakes as a read of the file's data does: never from another copy, whose
// set may lag behind the one the view changes (specs.md §21.2). With view.xattrs_from_catalog, a file's or a folder's
// come from what a look read of that copy or that folder, without waking its disk, while the catalog vouches for that
// read: the inode and the change time the catalog holds there now are those it was read at, it began far enough past
// that change for a change in the same tick of the disk's clock to have moved it since, and no operation of the view
// touched that path since, as each takes the reads of its paths out when it is journaled. Anything else is read on
// the disk. The root and what has no disk present none. ErrUnreadable says that its disk cannot be read now.
func (t *Tree) Xattrs(ctx context.Context, path string, n *Node) (map[string][]byte, error) {
	if path == "" || n.Disk == "" {
		return map[string][]byte{}, nil
	}
	if out := t.xattrsRead(ctx, path, n); out != nil {
		return out, nil
	}
	var out map[string][]byte
	err := t.roots.Root(n.Disk, func(root fsx.Dir) error {
		return walk(root, path, func(dir fsx.Dir, name string) error {
			attrs, err := dir.Xattrs(name, fsx.UserNamespace)
			if err != nil {
				return fmt.Errorf("%w", err)
			}
			out = attrs
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	maps.DeleteFunc(out, func(name string, _ []byte) bool { return !solver.KeptXattr(name) })
	return out, nil
}

// xattrsRead gives the attributes of a file or a folder from the catalog, nil when it vouches for no read of them.
func (t *Tree) xattrsRead(ctx context.Context, path string, n *Node) map[string][]byte {
	if !t.xattrsFromCatalog || (n.Kind != NodeFile && n.Kind != NodeDir) {
		return nil
	}
	read, err := catalog.ViewXattrs(ctx, t.db, n.Disk, path, n.Kind == NodeDir)
	switch {
	case err != nil:
		slog.Debug("the catalog's read of the attributes cannot be read: the disk is", "disk", n.Disk, "path", path, "error", err)
		return nil
	case read == nil || !integrity.TimesVouch(&read.ReadNS, read.CtimeNS, read.PrecisionNS):
		return nil
	}
	maps.DeleteFunc(read.Attrs, func(name string, _ []byte) bool { return !solver.KeptXattr(name) })
	return read.Attrs
}

// XattrNames gives the names of what Xattrs gives, in byte order.
func XattrNames(attrs map[string][]byte) []string {
	return slices.Sorted(maps.Keys(attrs))
}

package jobs

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/config"
	"github.com/peondusud/atoll/internal/view"
	"github.com/peondusud/atoll/internal/watch"
)

// withXattrsFromCatalog gives a bench view.xattrs_from_catalog, as its configuration says from then on.
func (b *bench) withXattrsFromCatalog(more string) {
	b.t.Helper()
	c, err := config.Parse([]byte(strings.Replace(b.base, "[view]\n", "[view]\nxattrs_from_catalog = true\n", 1) + more))
	if err != nil {
		b.t.Fatal(err)
	}
	b.config = c
}

// catalogOnly gives the tree of a view that reaches no disk, every read of one failing as a disk lost does, with
// view.xattrs_from_catalog or not.
func (b *bench) catalogOnly(on bool) *view.Tree {
	b.t.Helper()
	roots := view.NewDiskRoots()
	b.t.Cleanup(roots.Close)
	return view.NewTree(b.db, roots, view.Owner{}, b.now).WithXattrsFromCatalog(on)
}

// attrsGiven gives what a tree gives of a path's attributes, as text, or the error.
func attrsGiven(b *bench, tree *view.Tree, path string) (map[string]string, error) {
	b.t.Helper()
	n, err := tree.Lookup(b.t.Context(), path)
	if err != nil || n == nil {
		b.t.Fatalf("%s presents %+v, %v", path, n, err)
	}
	attrs, err := tree.Xattrs(b.t.Context(), path, n)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for name, v := range attrs {
		out[name] = string(v)
	}
	return out, nil
}

// later moves the bench's clock a few seconds past the real one: a look's read then begins well past every change the
// test made, as a pass's would some time after them.
func (b *bench) later() {
	b.now = time.Now().UnixNano() + 5_000_000_000
}

// With view.xattrs_from_catalog, a look reads the user. attributes of each file and each folder it finds, and Atoll's own
// view gives them from there without reaching the disk, while the catalog holds the copy or the folder the look read as
// it is (specs.md §21.2): a change made directly on a disk is given once a look read it and the pass took the copy's
// change in, its disk read meanwhile; one made through the view takes the read out when it is journaled, and the next
// look reads it again. With the key off, a look reads none, and every read is the disk's.
func TestTheViewGivesAttributesFromWhatALookRead(t *testing.T) {
	b, w, disk, other := xattrPool(t, "")
	b.withXattrsFromCatalog("[defaults]\nsettle = \"0s\"\n")
	b.setXattr(disk, "media/Films/a.mkv", "user.DOSATTRIB", "0x10")
	b.setXattr(disk, "media/Films", "user.DOSATTRIB", "0x11")
	b.later()
	b.scan(true)
	if got := b.text("SELECT group_concat(disk_id || ':' || CAST(lpath AS TEXT) || '=' || CAST(value AS TEXT), ' ') FROM (SELECT * FROM xattr_values ORDER BY disk_id, lpath, name)"); got != disk+":Films=0x11 "+disk+":Films/a.mkv=0x10" {
		t.Errorf("the catalog holds %s", got)
	}
	if got := b.count("SELECT count(*) FROM xattr_reads WHERE disk_id = ? AND CAST(lpath AS TEXT) IN ('Films', 'Films/a.mkv')", other); got != 2 {
		t.Errorf("the other disk has %d reads of the file and its folder, not 2: an empty set is one", got)
	}
	tree := b.catalogOnly(true)
	// The look found the copy's change time moved, which the pass takes in: until then the catalog holds the copy as it
	// was, and the read is of another change time.
	if _, err := attrsGiven(b, tree, "Films/a.mkv"); !errors.Is(err, view.ErrUnreadable) {
		t.Errorf("the catalog gives the file's before the copy's change was taken in: %v", err)
	}
	b.later()
	b.pass()
	if got, err := attrsGiven(b, tree, "Films/a.mkv"); err != nil || got["user.DOSATTRIB"] != "0x10" || len(got) != 1 {
		t.Errorf("the file gives %v, %v, without its disk", got, err)
	}
	// A read that began less than a second and the disk's precision past the change it was read at does not vouch for
	// what followed in the same tick: the disk gives it, and the next look reads it again.
	b.exec("UPDATE xattr_reads SET read_ns = ctime_ns + 500000000 WHERE disk_id = ? AND CAST(lpath AS TEXT) = 'Films/a.mkv'", disk)
	if _, err := attrsGiven(b, tree, "Films/a.mkv"); !errors.Is(err, view.ErrUnreadable) {
		t.Errorf("a read too close to its change is given: %v", err)
	}
	b.later()
	b.scan(true)
	if got, err := attrsGiven(b, tree, "Films/a.mkv"); err != nil || got["user.DOSATTRIB"] != "0x10" {
		t.Errorf("once read again, the file gives %v, %v", got, err)
	}
	if got, err := attrsGiven(b, tree, "Films"); err != nil || len(got) != 1 {
		t.Errorf("the folder gives %v, %v, without its disk", got, err)
	}
	if _, err := attrsGiven(b, b.catalogOnly(false), "Films/a.mkv"); !errors.Is(err, view.ErrUnreadable) {
		t.Errorf("with the key off, the view gives the file's without its disk: %v", err)
	}

	// Changed directly on the disk: the next look reads it, and once the pass took the change in, the view gives it.
	b.setXattr(disk, "media/Films/a.mkv", "user.DOSATTRIB", "0x20")
	b.later()
	b.pass()
	b.later()
	b.pass()
	if got, err := attrsGiven(b, tree, "Films/a.mkv"); err != nil || got["user.DOSATTRIB"] != "0x20" {
		t.Errorf("after a change on the disk, the file gives %v, %v", got, err)
	}

	// Through the view: the read goes at once, and the disk gives it until a look read it again.
	setThroughView(b, w, "Films/a.mkv", "user.DOSATTRIB", "0x30")
	n, err := w.Tree().Lookup(t.Context(), "Films/a.mkv")
	if err != nil || n == nil {
		t.Fatalf("the file presents %+v, %v", n, err)
	}
	if got, err := tree.Xattrs(t.Context(), "Films/a.mkv", n); !errors.Is(err, view.ErrUnreadable) {
		t.Errorf("right after a change through the view, the catalog gives the file's: %q, %v", got, err)
	}
	if got, err := attrsGiven(b, b.viewOf().Tree().WithXattrsFromCatalog(true), "Films/a.mkv"); err != nil || got["user.DOSATTRIB"] != "0x30" {
		t.Errorf("a view that reaches the disk gives %v, %v", got, err)
	}
	b.later()
	b.pass()
	b.later()
	b.pass()
	if got, err := attrsGiven(b, tree, "Films/a.mkv"); err != nil || got["user.DOSATTRIB"] != "0x30" {
		t.Errorf("once a look read it again, the file gives %v, %v", got, err)
	}

	// A look at the names the watcher gave reads those, and leaves the rest as they are.
	b.setXattr(disk, "media/Films/a.mkv", "user.DOSATTRIB", "0x40")
	before := b.text("SELECT read_ns FROM xattr_reads WHERE disk_id = ? AND CAST(lpath AS TEXT) = 'Films'", disk)
	b.later()
	b.passNames(disk, watch.Named{Path: "Films/a.mkv"})
	b.later()
	b.passNames(disk, watch.Named{Path: "Films/a.mkv"})
	if got := b.text("SELECT CAST(value AS TEXT) FROM xattr_values WHERE disk_id = ? AND CAST(lpath AS TEXT) = 'Films/a.mkv'", disk); got != "0x40" {
		t.Errorf("a look at the file's name read %q", got)
	}
	b.later()
	b.pass()
	if got, err := attrsGiven(b, tree, "Films/a.mkv"); err != nil || got["user.DOSATTRIB"] != "0x40" {
		t.Errorf("after a look at its name, and the pass that took the copy's change in, the file gives %v, %v", got, err)
	}
	if got := b.text("SELECT read_ns FROM xattr_reads WHERE disk_id = ? AND CAST(lpath AS TEXT) = 'Films'", disk); got != before {
		t.Errorf("a look at the file's name read its folder again: %s, before %s", got, before)
	}

	// Off: the next walk of the whole disk takes every read out.
	c, err := config.Parse([]byte(b.base + "[defaults]\nsettle = \"0s\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	b.config = c
	b.later()
	b.scan(true)
	if got := b.count("SELECT count(*) FROM xattr_reads"); got != 0 {
		t.Errorf("with the key off, the catalog keeps %d reads", got)
	}
}

package jobs

import (
	"slices"
	"testing"
)

// What an attribute set through the view reaches while one of the file's other copies waits for what it becomes, its
// clock running (giveXattrsOf; specs.md §21.2): the copies after it all the same, and the view's operation is not done
// with, for the copy that waits.
func TestAnAttributeReachesTheCopiesPastOneThatWaits(t *testing.T) {
	b, w, _, other := xattrPool3(t, "")
	setThroughView(b, w, "Films/a.mkv", "user.DOSATTRIB", "0x20")
	b.exec("UPDATE copies SET gone_ns = ?, gone_kind = 'gone' WHERE disk_id = ?", b.now, other)
	p := unitPass(t, b, nil)
	if err := p.readViewOps(t.Context()); err != nil {
		t.Fatal(err)
	}
	waiting, err := p.giveXattrs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(waiting) != 1 {
		t.Errorf("waiting: %v", waiting)
	}
	if got := xattrOutcomes(p.out.Operations); !slices.Equal(got, []string{"t3:applied"}) {
		t.Errorf("operations xattr %q", got)
	}
	if got := b.xattrsOf("t3", "media/Films/a.mkv"); got["user.DOSATTRIB"] != "0x20" {
		t.Errorf("t3 holds %v", got)
	}
}

// An attribute set through the view waits while the pass looked at nothing of the disk of the copy changed, neither
// walked nor spared (giveXattrsOf; specs.md §21.2): what the session can still read there is not what this pass saw,
// and nothing of it goes to the file's other copy.
func TestAnAttributeWaitsForALookAtItsDisk(t *testing.T) {
	b, w, disk, other := xattrPool(t, "")
	setThroughView(b, w, "Films/a.mkv", "user.DOSATTRIB", "0x20")
	p := unitPass(t, b, nil)
	p.walked[disk] = false
	if err := p.readViewOps(t.Context()); err != nil {
		t.Fatal(err)
	}
	waiting, err := p.giveXattrs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(waiting) != 1 {
		t.Errorf("waiting: %v", waiting)
	}
	if got := xattrOutcomes(p.out.Operations); len(got) != 0 {
		t.Errorf("operations xattr %q", got)
	}
	if got := b.xattrsOf(other, "media/Films/a.mkv"); got["user.DOSATTRIB"] != "" {
		t.Errorf("%s holds %v", other, got)
	}
}

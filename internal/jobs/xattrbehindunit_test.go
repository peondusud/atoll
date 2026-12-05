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

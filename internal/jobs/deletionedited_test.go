package jobs

import (
	"syscall"
	"testing"

	"github.com/peondusud/atoll/internal/trash"
)

func TestACopyEditedBeforeItsDeletionReachesItIsTakenInAtOnce(t *testing.T) {
	const film, renamed = "B/g.mkv", "A/g.mkv"
	b := benchOnTheKernelsClock(t, "propagate", 0, map[string][]string{film: {"t1", "t2", "t3"}})
	b.fail = map[string]func(call, name string) error{b.dirs["t2"]: func(call, _ string) error {
		if call == "rename" {
			return syscall.EIO
		}
		return nil
	}}
	if err := b.gatedView().Rename(t.Context(), "B", "A", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail = map[string]func(call, name string) error{}
	b.actsOfForm(t, "save A/g.mkv t3; edit t1 A/g.mkv; pass; away t1")
	b.gone = map[string]bool{}
	changed := false
	for _, out := range b.asTheDaemon(t) {
		for _, op := range out.Operations {
			changed = changed || op.Kind == KindTrash && op.Outcome == trash.OutcomeChanged
		}
	}
	if !changed {
		t.Error("no job of a deletion found the copy edited")
	}
	if state := b.text("SELECT state FROM files WHERE lpath = CAST(? AS BLOB)", renamed); state != "conflict" {
		t.Errorf("%s is %s: %s", renamed, state, b.filesLine())
	}
	if got := b.readMedia("t1", renamed); got != "edited on t1 at "+renamed {
		t.Errorf("t1 holds %q", got)
	}
	if out := b.pass(); len(out.Decisions)+len(out.Operations) > 0 {
		t.Errorf("a whole pass after the daemon's does %v %v", out.Decisions, out.Operations)
	}
}

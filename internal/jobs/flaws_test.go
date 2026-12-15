//go:build flaws

package jobs

import "testing"

// The code's tests of the flaws of conformance/models/README.md still open go here, behind the build tag flaws, each
// failing until the maintainer's remedy is in.

// Flaw 97 (conformance/models/README.md): the view removes an empty folder at Shows/D that t2 alone holds, with no
// handle on t2, which keeps its folder there for a pass (writer.Rmdir: done, t2 skipped), keyed from t2's entry. t2 is
// missing at the passes that follow: they cannot take the folder away, and take the removal in all the same. Once t2 is
// back, no pass takes the folder away, and the view presents Shows/D again, for good: the user's removal undone.
func TestFlaw97AFolderTheViewRemovedComesBackWithADiskAwayAtTheTakeIn(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Shows/E/x.mkv", "the episode")
	}
	b.mkdir("t2", "Shows/D")
	b.scan(true)
	b.now += 60_000_000_000
	w, handles := b.viewAndHandles()
	handles.Drop("t2")
	if err := w.Rmdir(t.Context(), "Shows/D", viewer); err != nil {
		t.Fatal(err)
	}
	b.gone[b.dirs["t2"]] = true
	b.passes(2)
	delete(b.gone, b.dirs["t2"])
	b.passes(3)
	if b.exists("t2", "media/Shows/D") {
		t.Error("t2 still holds the folder the view removed")
	}
	if got := b.presented("Shows/D"); got != "" {
		t.Errorf("the view presents Shows/D again, from %s", got)
	}
	if got := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL"); got != 0 {
		t.Errorf("%d operations of the view not taken in", got)
	}
}

// Flaw 98 (conformance/models/README.md): two files renamed to one new name, each on its own disk, g.mkv to h.mkv on t1
// and zz.mkv to h.mkv on t2, as renames directly on each disk, or through mergerfs with the other disk away, leave them. The pass renames g.mkv
// to h.mkv, the first copy moved by position, and zz.mkv waits for that name, path-taken; t2's job of g.mkv's rename
// finds zz.mkv's copy at h.mkv, path-taken too. Neither name is ever free: every pass decides both again, for good.
// Nothing is lost.
func TestFlaw98TwoFilesRenamedToOneNameOnTwoDisksNeverSettle(t *testing.T) {
	b := newBench(t, "t1", "t2")
	for _, id := range []string{"t1", "t2"} {
		b.write(id, "Films/g.mkv", "film g")
		b.write(id, "Films/zz.mkv", "film zz")
	}
	b.scan(true)
	b.rename("t1", "Films/g.mkv", "Films/h.mkv")
	b.rename("t2", "Films/zz.mkv", "Films/h.mkv")
	var out *Outcome
	for range 6 {
		out = b.pass()
		b.now += settleNS + 60_000_000_000
	}
	if len(out.Decisions) != 0 || len(out.Operations) != 0 {
		t.Errorf("the sixth pass decides %+v and runs %+v, want a pool settled", out.Decisions, out.Operations)
	}
	for _, want := range []string{"film g", "film zz"} {
		held := false
		for _, id := range []string{"t1", "t2"} {
			for _, p := range []string{"Films/g.mkv", "Films/h.mkv", "Films/zz.mkv"} {
				held = held || b.readMedia(id, p) == want
			}
		}
		if !held {
			t.Errorf("%q is on no disk", want)
		}
	}
}

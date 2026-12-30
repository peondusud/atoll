package jobs

import (
	"fmt"
	"slices"
	"syscall"
	"testing"
)

func threeFlawsBench(t *testing.T, direct string, replicas int, held map[string][]string) *bench {
	t.Helper()
	b := newBenchWith(t, fmt.Sprintf("[defaults]\nsettle = \"0s\"\nreplicas = %d\n[deletes]\ndirect = %q\n", replicas, direct), "t1", "t2", "t3")
	besideTheRest(b)
	for path, ids := range held {
		for _, id := range ids {
			b.write(id, path, "film "+path)
		}
	}
	b.scan(true)
	b.passesLater(2)
	pastTick()
	b.realClock()
	return b
}

func theDaemonThenNothing(t *testing.T, b *bench) {
	t.Helper()
	b.realClock()
	b.now += settleNS + 60_000_000_000
	passes := 0
	for scope := Scope(nil); passes <= lastOfTheDaemon; passes++ {
		p := newPass(b.db, b.config, b, true, &linesSink{}, nil)
		p.scope = scope
		out, err := p.run(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !out.NextDue.Valid {
			break
		}
		scope = Scope{}
		for id, names := range out.Again {
			scope.AddLeft(id, names)
		}
		for _, id := range slices.Concat(out.WaitDisks, out.Whole) {
			scope[id] = Whole
		}
		b.now = max(b.now, out.NextDue.Int64) + 1
	}
	if passes > lastOfTheDaemon {
		t.Fatal("the daemon's passes do not come to rest")
	}
	if out := b.passesLater(1); len(out.Decisions) != 0 || len(out.Operations) != 0 {
		t.Errorf("a whole pass after the daemon's still decides %+v and runs %+v", out.Decisions, out.Operations)
	}
}

func TestAFolderRenamedThroughTheViewStaysWholeOnceADiskMissedItAndAnotherIsLost(t *testing.T) {
	const bg, bh, cg, ch = "B/g.mkv", "B/h.mkv", "C/g.mkv", "C/h.mkv"
	for _, how := range []string{"failed", "retired"} {
		for _, deleted := range []bool{false, true} {
			for _, passed := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/deleted=%v/passed=%v", how, deleted, passed), func(t *testing.T) {
					b := threeFlawsBench(t, "propagate", 1, map[string][]string{bg: {"t1", "t2"}, bh: {"t2", "t3"}})
					b.fail = map[string]func(call, name string) error{b.dirs["t3"]: func(call, _ string) error {
						if call == "rename" {
							return syscall.EIO
						}
						return nil
					}}
					if err := b.gatedView().Rename(t.Context(), "B", "C", false, viewer); err != nil {
						t.Fatal(err)
					}
					b.fail = map[string]func(call, name string) error{}
					if !b.exists("t3", "media/"+bh) || b.exists("t3", "media/"+ch) {
						t.Fatal("t3 did not miss the rename")
					}
					pastTick()
					if passed {
						b.passesLater(1)
					}
					if deleted {
						if err := b.gatedView().Unlink(t.Context(), cg, viewer); err != nil {
							t.Fatal(err)
						}
						pastTick()
					}
					b.neverReadAgain(how, "t2")
					theDaemonThenNothing(t, b)
					for _, id := range []string{"t1", "t3"} {
						if got := b.readMedia(id, ch); got != "film "+bh {
							t.Errorf("%s: %s = %q, want the film: %s", id, ch, got, b.filesLine())
						}
						if b.exists(id, "media/"+bh) || b.exists(id, "media/"+bg) {
							t.Errorf("%s still holds a film below B: %s", id, b.filesLine())
						}
						if got := b.exists(id, "media/"+cg); got == deleted {
							t.Errorf("%s: %s there is %v: %s", id, cg, got, b.filesLine())
						}
					}
				})
			}
		}
	}
}

func TestAVersionTheViewReplacedGoesToTheTrashWithTheDaemonsPasses(t *testing.T) {
	const fg, sbh, edited = "F/g.mkv", "S/B/h.mkv", "edited directly, a longer text"
	for _, c := range []struct {
		replicas int
		held     map[string][]string
		state    string
		versions []string
	}{
		{replicas: 1, held: map[string][]string{fg: {"t1", "t2"}, sbh: {"t1", "t2"}}, state: "ok", versions: []string{"saved", "saved"}},
		{replicas: 2, held: map[string][]string{fg: {"t2", "t3"}, sbh: {"t1"}}, state: "conflict", versions: []string{"film " + sbh, "saved"}},
	} {
		t.Run(c.state, func(t *testing.T) {
			b := threeFlawsBench(t, "restore", c.replicas, c.held)
			if err := b.gatedView().Rename(t.Context(), sbh, fg, false, viewer); err != nil {
				t.Fatal(err)
			}
			pastTick()
			b.write("t1", fg, edited)
			pastTick()
			saveThroughView(t, b, "t2", fg, "saved")
			pastTick()
			b.rename("t2", fg, sbh)
			pastTick()
			theDaemonThenNothing(t, b)
			var versions []string
			for _, id := range b.ids() {
				if b.exists(id, "media/"+fg) {
					versions = append(versions, b.readMedia(id, fg))
				}
			}
			if slices.Sort(versions); !slices.Equal(versions, c.versions) {
				t.Errorf("%s holds %q, want %q: %s", fg, versions, c.versions, b.filesLine())
			}
			if got := b.text("SELECT state FROM files WHERE lpath = CAST('" + fg + "' AS BLOB)"); got != c.state {
				t.Errorf("%s is %s, want %s", fg, got, c.state)
			}
			if n := b.count("SELECT count(*) FROM trash WHERE size = ? AND reason = 'overwritten'", len(edited)); n != 1 {
				t.Errorf("the version the save replaced is %d times in the trash, want once", n)
			}
		})
	}
}

func TestASaveOverAFilmGoneElsewhereIsCopiedWithTheDaemonsPasses(t *testing.T) {
	const ag, ah, sbg, sbh = "S/A/g.mkv", "S/A/h.mkv", "S/B/g.mkv", "S/B/h.mkv"
	b := threeFlawsBench(t, "restore", 1, map[string][]string{ag: {"t1", "t2", "t3"}, ah: {"t1", "t2", "t3"}, sbh: {"t2", "t3"}})
	b.rename("t2", sbh, ag)
	pastTick()
	b.passesLater(1)
	b.realClock()
	if err := b.gatedView().Rename(t.Context(), ag, ah, false, viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
	saveThroughView(t, b, "t1", ah, "saved")
	pastTick()
	b.rename("t2", ah, sbg)
	pastTick()
	b.gone = map[string]bool{b.dirs["t2"]: true}
	b.passesLater(1)
	b.gone = map[string]bool{}
	theDaemonThenNothing(t, b)
	saved := 0
	for _, id := range b.ids() {
		if b.readMedia(id, ah) == "saved" {
			saved++
		}
	}
	if saved != 2 {
		t.Errorf("the save is on %d disks, want 2: %s", saved, b.filesLine())
	}
}

func TestAFolderSplitByALostDiskHasItsReplicasInTheSamePass(t *testing.T) {
	const before, after = "S/B/g.mkv", "S/C/g.mkv"
	b := threeFlawsBench(t, "propagate", 1, map[string][]string{before: {"t3"}, "S/A/h.mkv": {"t1", "t2", "t3"}})
	b.fail = map[string]func(call, name string) error{b.dirs["t1"]: func(call, _ string) error {
		if call == "rename" {
			return syscall.EIO
		}
		return nil
	}}
	if err := b.gatedView().Rename(t.Context(), "S/B", "S/C", false, viewer); err != nil {
		t.Fatal(err)
	}
	b.fail = map[string]func(call, name string) error{}
	pastTick()
	b.passesLater(1)
	b.neverReadAgain("retired", "t3")
	theDaemonThenNothing(t, b)
	for _, id := range []string{"t1", "t2"} {
		if got := b.readMedia(id, after); got != "film "+before {
			t.Errorf("%s holds %q at %s: %s", id, got, after, b.filesLine())
		}
	}
}

func TestACopySetApartWhereAnotherFileComesIsLookedAtByTheNextPass(t *testing.T) {
	const fg, fh, sbg = "F/g.mkv", "F/h.mkv", "S/B/g.mkv"
	b := threeFlawsBench(t, "propagate", 1, map[string][]string{fg: {"t1", "t2", "t3"}, fh: {"t1", "t2", "t3"}, sbg: {"t2"}})
	b.remove("t1", fg)
	b.rename("t3", fg, sbg)
	pastTick()
	b.passesLater(2)
	b.realClock()
	b.rename("t1", fh, fg)
	pastTick()
	if err := b.gatedView().Unlink(t.Context(), sbg, viewer); err != nil {
		t.Fatal(err)
	}
	pastTick()
	saveThroughView(t, b, "t2", fg, "saved")
	pastTick()
	theDaemonThenNothing(t, b)
	if got := b.text("SELECT state FROM files WHERE lpath = CAST('" + fg + "' AS BLOB)"); got != "conflict" {
		t.Errorf("%s is %s, want conflict: %s", fg, got, b.filesLine())
	}
	if b.exists("t2", "media/"+fh) {
		t.Errorf("t2 still holds %s: %s", fh, b.filesLine())
	}
}

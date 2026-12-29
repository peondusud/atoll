package jobs

import (
	"strconv"
	"testing"
)

func TestASaveRenamedOntoAnotherFilmIsCopiedOnceItsDiskIsBack(t *testing.T) {
	const saved = "saved on t2"
	all := []string{"t1", "t2", "t3"}
	for _, direct := range []string{"propagate", "restore"} {
		for _, replicas := range []int{1, 2} {
			t.Run(direct+" "+strconv.Itoa(replicas), func(t *testing.T) {
				b := benchOnTheKernelsClock(t, direct, replicas, map[string][]string{"A/g.mkv": all, "A/h.mkv": all})
				if err := b.gatedView().Rename(t.Context(), "A", "B", false, viewer); err != nil {
					t.Fatal(err)
				}
				saveThroughView(t, b, "t2", "B/g.mkv", saved)
				if err := b.gatedView().Rename(t.Context(), "B/g.mkv", "B/h.mkv", false, viewer); err != nil {
					t.Fatal(err)
				}
				b.gone = map[string]bool{b.dirs["t2"]: true}
				b.passesLater(3)
				b.gone = map[string]bool{}
				b.passesLater(6)
				held := 0
				for _, id := range all {
					switch got := b.readMedia(id, "B/h.mkv"); got {
					case saved:
						held++
					case "absent":
					default:
						t.Errorf("%s holds %q at B/h.mkv", id, got)
					}
					if got := b.readMedia(id, "B/g.mkv"); got != "absent" {
						t.Errorf("%s holds %q at B/g.mkv, want nothing", id, got)
					}
				}
				if held != replicas+1 {
					t.Errorf("%d disks hold the save, want %d", held, replicas+1)
				}
				if out := b.pass(); len(out.Decisions)+len(out.Operations) > 0 {
					t.Errorf("a pass after them does %v %v", out.Decisions, out.Operations)
				}
			})
		}
	}
}

func TestTheFilmsStayWhereTheyWereOnceTheDiskOfTheSaveIsLost(t *testing.T) {
	all := []string{"t1", "t2", "t3"}
	for _, how := range []string{"failed", "retired"} {
		for _, direct := range []string{"propagate", "restore"} {
			t.Run(how+" "+direct, func(t *testing.T) {
				b := benchOnTheKernelsClock(t, direct, 2, map[string][]string{"A/g.mkv": all, "A/h.mkv": all})
				if err := b.gatedView().Rename(t.Context(), "A", "B", false, viewer); err != nil {
					t.Fatal(err)
				}
				saveThroughView(t, b, "t2", "B/g.mkv", "saved on t2")
				if err := b.gatedView().Rename(t.Context(), "B/g.mkv", "B/h.mkv", false, viewer); err != nil {
					t.Fatal(err)
				}
				b.gone = map[string]bool{b.dirs["t2"]: true}
				b.passesLater(3)
				b.gone = map[string]bool{}
				b.neverReadAgain(how, "t2")
				b.passesLater(6)
				for _, name := range []string{"B/g.mkv", "B/h.mkv"} {
					want := "film A" + name[1:]
					for _, id := range []string{"t1", "t3"} {
						if got := b.readMedia(id, name); got != want {
							t.Errorf("%s holds %q at %s, want %q", id, got, name, want)
						}
					}
					if n, err := b.treeOf().Lookup(t.Context(), name); err != nil || n == nil {
						t.Errorf("the view shows nothing at %s: %v", name, err)
					}
				}
				if out := b.pass(); len(out.Decisions)+len(out.Operations) > 0 {
					t.Errorf("a pass after them does %v %v", out.Decisions, out.Operations)
				}
			})
		}
	}
}

func TestAFilmDeletedThenReplacedByASaveStaysGoneOnceADiskIsBack(t *testing.T) {
	const saved = "saved on t2"
	all := []string{"t1", "t2", "t3"}
	for _, direct := range []string{"propagate", "restore"} {
		for _, lost := range []bool{false, true} {
			t.Run(direct+" "+strconv.FormatBool(lost), func(t *testing.T) {
				b := benchOnTheKernelsClock(t, direct, 2, map[string][]string{"A/g.mkv": all, "A/h.mkv": all})
				if err := b.gatedView().Rename(t.Context(), "A", "B", false, viewer); err != nil {
					t.Fatal(err)
				}
				if err := b.gatedView().Unlink(t.Context(), "B/h.mkv", viewer); err != nil {
					t.Fatal(err)
				}
				if err := b.gatedView().Rename(t.Context(), "B/g.mkv", "B/h.mkv", false, viewer); err != nil {
					t.Fatal(err)
				}
				saveThroughView(t, b, "t2", "B/h.mkv", saved)
				b.gone = map[string]bool{b.dirs["t1"]: true}
				b.passesLater(3)
				b.gone = map[string]bool{}
				ids := all
				if lost {
					b.neverReadAgain("failed", "t1")
					ids = all[1:]
				}
				b.passesLater(6)
				for _, id := range ids {
					if got := b.readMedia(id, "B/h.mkv"); got != saved {
						t.Errorf("%s holds %q at B/h.mkv, want the save", id, got)
					}
					if got := b.readMedia(id, "B/g.mkv"); got != "absent" {
						t.Errorf("%s holds %q at B/g.mkv, want nothing", id, got)
					}
				}
				if out := b.pass(); len(out.Decisions)+len(out.Operations) > 0 {
					t.Errorf("a pass after them does %v %v", out.Decisions, out.Operations)
				}
			})
		}
	}
}

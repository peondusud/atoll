package jobs

import "testing"

func afterTheDiskIsLost(t *testing.T, b *bench, how, disk string) {
	t.Helper()
	pastTick()
	b.neverReadAgain(how, disk)
	restsAsTheDaemon(t, b, disk)
	b.passesLater(1)
	if n := b.count("SELECT count(*) FROM view_ops WHERE taken_ns IS NULL AND state = 'done'"); n != 0 {
		t.Errorf("%d operations of the view not taken in: %s", n, b.filesLine())
	}
}

func heldLeft(t *testing.T, b *bench, lost, name, text string, n int) {
	t.Helper()
	held := 0
	for _, id := range b.ids() {
		if id == lost {
			continue
		}
		switch got := b.readMedia(id, name); got {
		case text:
			held++
		case "absent":
		default:
			t.Errorf("%s holds %q at %s, not %q", id, got, name, text)
		}
	}
	if held != n {
		t.Errorf("%d copies of %s hold %q, want %d: %s", held, name, text, n, b.filesLine())
	}
}

func TestAFilmRenamedTwiceOnADiskThenLostGoesToItsLastName(t *testing.T) {
	const f, a, z = "Films/f.mkv", "Shows/a.mkv", "Shows/z.mkv"
	for _, how := range []string{"failed", "retired"} {
		for _, form := range []string{"free", "over another film", "then deleted", "then saved"} {
			t.Run(how+", "+form, func(t *testing.T) {
				films := map[string][]string{f: {"t2", "t3"}}
				names := []string{f}
				if form == "over another film" {
					films[z], names = []string{"t1", "t3"}, append(names, z)
				}
				b := filmsBench(t, "settle = \"0s\"\nreplicas = 1", "propagate", films, names...)
				if got := b.presented(f); got != "t2" {
					t.Fatalf("the view presents %s from %q", f, got)
				}
				actThroughView(t, b, viewAct{f, a}, viewAct{a, z})
				text, n := "the film "+f, 2
				switch form {
				case "then deleted":
					if err := b.gatedView().Unlink(t.Context(), z, viewer); err != nil {
						t.Fatal(err)
					}
					text, n = "", 0
				case "then saved":
					saveThroughView(t, b, "t3", z, "z, saved")
					text = "z, saved"
				}
				saveThroughView(t, b, "t1", a, "a new film a")
				afterTheDiskIsLost(t, b, how, "t2")
				heldLeft(t, b, "t2", f, "", 0)
				heldLeft(t, b, "t2", a, "a new film a", 2)
				heldLeft(t, b, "t2", z, text, n)
			})
		}
	}
}

func TestAFilmReplacedStaysSoThoughWhatReplacedItWasSavedOverOnADiskLost(t *testing.T) {
	const f, a, z = "Films/f.mkv", "Shows/a.mkv", "Shows/z.mkv"
	for _, how := range []string{"failed", "retired"} {
		for _, form := range []string{"saved over at its last name", "saved over, then renamed"} {
			t.Run(how+", "+form, func(t *testing.T) {
				b := filmsBench(t, "settle = \"0s\"\nreplicas = 1", "propagate", map[string][]string{f: {"t1", "t2"}, z: {"t1", "t2"}}, f, z)
				actThroughView(t, b, viewAct{f, z})
				if form == "saved over, then renamed" {
					saveThroughView(t, b, "t3", z, "z, saved on the disk lost")
					actThroughView(t, b, viewAct{z, a})
				} else {
					actThroughView(t, b, viewAct{z, a})
					saveThroughView(t, b, "t3", a, "a, saved on the disk lost")
				}
				saveThroughView(t, b, "t1", z, "a new film z")
				afterTheDiskIsLost(t, b, how, "t3")
				heldLeft(t, b, "t3", z, "a new film z", 2)
				if got := b.text("SELECT state FROM files WHERE CAST(lpath AS TEXT) = '" + z + "'"); got != "ok" {
					t.Errorf("%s is %s: %s", z, got, b.filesLine())
				}
			})
		}
	}
}

func TestARowWithNoInodeIsNotTheFilmTheViewMovedFromItsName(t *testing.T) {
	const f, a, z = "Films/f.mkv", "Shows/a.mkv", "Shows/z.mkv"
	b := filmsBench(t, "settle = \"0s\"\nreplicas = 1", "propagate", map[string][]string{f: {"t1", "t3"}, a: {"t1", "t3"}, z: {"t2", "t3"}}, f, a, z)
	actThroughView(t, b, viewAct{f, z}, viewAct{z, a})
	createThroughView(t, b, "t1", f, "a new film f")
	actThroughView(t, b, viewAct{f, z})
	b.passesLater(1)
	afterTheDiskIsLost(t, b, "failed", "t1")
	heldLeft(t, b, "t1", a, "the film "+f, 2)
	if got := b.text("SELECT COALESCE(max(CAST(old_lpath AS TEXT)), 'none') FROM copies WHERE disk_id = 't1'"); got != "none" {
		t.Errorf("a copy on the disk lost is at %s: %s", got, b.filesLine())
	}
}

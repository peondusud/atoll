package jobs

import "testing"

func (b *bench) neverVerified() {
	b.t.Helper()
	b.exec("UPDATE copies SET verified_ns = NULL, moved_ctime_ns = NULL")
}

func TestAFilmRenamedThenDeletedWhileADiskIsAwayStaysDeleted(t *testing.T) {
	for _, c := range []struct {
		name    string
		renames []string
	}{{"renamed once", []string{"y.mkv"}}, {"renamed twice", []string{"y.mkv", "z.mkv"}}} {
		for _, away := range []string{"t1", "t2"} {
			t.Run(c.name+", "+away+" away", func(t *testing.T) {
				b := newBenchWith(t, oneReplica, "t1", "t2")
				b.write("t1", "x.mkv", "the film")
				b.write("t2", "other.mkv", "another film")
				b.scan(true)
				b.passesLater(2)
				last := "x.mkv"
				for _, name := range c.renames {
					b.rename("t1", last, name)
					b.rename("t2", last, name)
					b.passesLater(2)
					last = name
				}
				b.gone[b.dirs[away]] = true
				b.passesLater(1)
				b.remove(map[string]string{"t1": "t2", "t2": "t1"}[away], last)
				b.passesLater(3)
				delete(b.gone, b.dirs[away])
				b.passesLater(4)
				for _, id := range b.ids() {
					if got := b.readMedia(id, last); got != "absent" {
						t.Errorf("%s holds %q", id, got)
					}
				}
				if n := b.count("SELECT count(*) FROM trash WHERE disk_id = ? AND reason = 'deleted'", away); n != 1 {
					t.Errorf("%d films in the trash of %s, want 1", n, away)
				}
			})
		}
	}
}

func TestAFilmChangedSinceItsRenameIsNoPeerOfWhatWent(t *testing.T) {
	b := newBenchWith(t, oneReplica, "t1", "t2")
	b.write("t1", "x.mkv", "the film")
	b.write("t2", "other.mkv", "another film")
	b.scan(true)
	b.passesLater(2)
	b.rename("t1", "x.mkv", "y.mkv")
	b.rename("t2", "x.mkv", "y.mkv")
	b.passesLater(2)
	b.gone[b.dirs["t1"]] = true
	b.passesLater(1)
	b.write("t1", "y.mkv", "the film, cut again")
	b.remove("t2", "y.mkv")
	b.passesLater(3)
	delete(b.gone, b.dirs["t1"])
	b.passesLater(4)
	b.wantOnEach(b.ids(), map[string]string{"y.mkv": "the film, cut again"})
}

func TestACopyMovedByHandWhoseOthersAreRemovedIsKept(t *testing.T) {
	for _, c := range []struct{ moved, removed string }{{"t1", "t2"}, {"t2", "t1"}} {
		for _, renamed := range []bool{false, true} {
			b := newBenchWith(t, oneReplica, "t1", "t2")
			b.write("t1", "x.mkv", "the film")
			b.write("t2", "other.mkv", "another film")
			b.scan(true)
			b.passesLater(2)
			from := "x.mkv"
			if renamed {
				from = "y.mkv"
				b.rename("t1", "x.mkv", from)
				b.rename("t2", "x.mkv", from)
				b.passesLater(2)
			}
			b.rename(c.moved, from, "z.mkv")
			b.remove(c.removed, from)
			b.passesLater(4)
			b.wantOnEach(b.ids(), map[string]string{"z.mkv": "the film"})
		}
	}
}

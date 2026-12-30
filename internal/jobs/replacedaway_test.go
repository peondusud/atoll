package jobs

import "testing"

const oneReplica = "[defaults]\nsettle = \"0s\"\nreplicas = 1\n"

func (b *bench) savedElsewhere(from, to, text string) {
	b.t.Helper()
	b.write(to, "x.mkv", text)
	b.remove(from, "x.mkv")
}

func (b *bench) mediaIs(want map[string]string) {
	b.t.Helper()
	for id, text := range want {
		if got := b.readMedia(id, "x.mkv"); got != text {
			b.t.Errorf("%s holds %q, want %q", id, got, text)
		}
	}
}

func TestAFilmReplacedWhileADiskIsAwayIsAModification(t *testing.T) {
	const old = "the old film"
	for _, c := range []struct{ name, text string }{{"another size", "a newer film, longer"}, {"the same size", "the new film"}} {
		for _, looked := range []bool{true, false} {
			t.Run(c.name, func(t *testing.T) {
				b := newBenchWith(t, oneReplica, "t1", "t2", "t3")
				b.write("t1", "x.mkv", old)
				b.scan(true)
				b.passesLater(2)
				b.gone[b.dirs["t2"]] = true
				if looked {
					b.passesLater(1)
				}
				b.savedElsewhere("t1", "t3", c.text)
				b.passesLater(3)
				if got := b.text("SELECT state FROM files"); got == "conflict" {
					t.Errorf("a conflict while the disk is away")
				}
				b.mediaIs(map[string]string{"t1": c.text, "t3": c.text})
				delete(b.gone, b.dirs["t2"])
				b.passesLater(4)
				if got := b.text("SELECT state FROM files"); got != "ok" {
					t.Errorf("the file is %s", got)
				}
				b.mediaIs(map[string]string{"t3": c.text})
				if n := b.count("SELECT count(*) FROM trash WHERE disk_id = 't2' AND reason = 'overwritten'"); n != 1 {
					t.Errorf("%d versions in t2's trash, want the old film", n)
				}
			})
		}
	}
}

func TestAFilmReplacedWhileItsCopyAwayWasEditedIsAConflict(t *testing.T) {
	b := newBenchWith(t, oneReplica, "t1", "t2", "t3")
	b.write("t1", "x.mkv", "the old film")
	b.scan(true)
	b.passesLater(2)
	b.gone[b.dirs["t2"]] = true
	b.savedElsewhere("t1", "t3", "a newer film, longer")
	b.write("t2", "x.mkv", "the old film, cut elsewhere")
	b.passesLater(2)
	delete(b.gone, b.dirs["t2"])
	b.passesLater(4)
	if got := b.text("SELECT state FROM files"); got != "conflict" {
		t.Errorf("the file is %s", got)
	}
	b.mediaIs(map[string]string{"t2": "the old film, cut elsewhere", "t3": "a newer film, longer"})
}

func TestAFilmPutBesideACopyLeftThereIsAConflict(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3", "t4")
	b.write("t1", "x.mkv", "the old film")
	b.scan(true)
	b.passesLater(2)
	b.gone[b.dirs["t2"]] = true
	b.savedElsewhere("t1", "t4", "a newer film, longer")
	b.passesLater(3)
	delete(b.gone, b.dirs["t2"])
	b.passesLater(3)
	if got := b.text("SELECT state FROM files"); got != "conflict" {
		t.Errorf("the file is %s", got)
	}
	b.mediaIs(map[string]string{"t2": "the old film", "t3": "the old film", "t4": "a newer film, longer"})
	if n := b.count("SELECT count(*) FROM trash"); n != 0 {
		t.Errorf("%d versions in the trash", n)
	}
}

func TestAnOlderVersionADiskBringsIsNoReplacement(t *testing.T) {
	b := newBenchWith(t, oneReplica, "t1", "t2", "t3")
	b.write("t3", "x.mkv", "an older cut of the film")
	b.gone[b.dirs["t3"]] = true
	b.write("t1", "x.mkv", "the old film")
	b.scan(true)
	b.passesLater(2)
	delete(b.gone, b.dirs["t3"])
	b.gone[b.dirs["t2"]] = true
	b.remove("t1", "x.mkv")
	b.passesLater(3)
	delete(b.gone, b.dirs["t2"])
	b.passesLater(3)
	if got := b.text("SELECT state FROM files"); got != "conflict" {
		t.Errorf("the file is %s", got)
	}
	b.mediaIs(map[string]string{"t2": "the old film", "t3": "an older cut of the film"})
}

func TestAFilmReplacedAfterARenameThatTheDiskAwayMissedIsAModification(t *testing.T) {
	for _, c := range []struct{ name, text string }{{"another size", "a newer film, longer"}, {"the same size", "the new film"}} {
		t.Run(c.name, func(t *testing.T) {
			b := newBenchWith(t, oneReplica, "t1", "t2", "t3")
			b.write("t1", "w.mkv", "the old film")
			b.scan(true)
			b.passesLater(2)
			b.gone[b.dirs["t2"]] = true
			b.rename("t1", "w.mkv", "x.mkv")
			b.passesLater(3)
			b.savedElsewhere("t1", "t3", c.text)
			b.passesLater(3)
			b.mediaIs(map[string]string{"t1": c.text, "t3": c.text})
			delete(b.gone, b.dirs["t2"])
			b.passesLater(4)
			if got := b.text("SELECT group_concat(CAST(lpath AS TEXT) || ' ' || state) FROM files"); got != "x.mkv ok" {
				t.Errorf("the catalog holds %s", got)
			}
			b.mediaIs(map[string]string{"t3": c.text})
			if got := b.readMedia("t2", "w.mkv"); got != "absent" {
				t.Errorf("t2 still holds %q at the old name", got)
			}
			if n := b.count("SELECT count(*) FROM trash WHERE disk_id = 't2' AND reason = 'overwritten'"); n != 1 {
				t.Errorf("%d versions in t2's trash, want the old film", n)
			}
		})
	}
}

func TestAFilmReplacedAsAPassWalksWithADiskAwayIsAModification(t *testing.T) {
	const old = "the old film"
	for _, c := range []struct{ name, text string }{{"another size", "a newer film, longer"}, {"the same size", "the new film"}} {
		t.Run(c.name, func(t *testing.T) {
			b := newBenchWith(t, oneReplica, "t1", "t2", "t3")
			b.write("t1", "x.mkv", old)
			b.scan(true)
			b.passesLater(2)
			b.gone[b.dirs["t2"]] = true
			b.passesLater(1)
			saved := false
			b.walkFail = map[string]func(call, name string) error{b.dirs["t3"]: func(string, string) error {
				if !saved {
					saved = true
					pastTick()
					b.savedElsewhere("t1", "t3", c.text)
				}
				return nil
			}}
			b.passesLater(1)
			if !saved {
				t.Fatal("t3 was not walked")
			}
			b.walkFail = nil
			b.passesLater(3)
			if got := b.text("SELECT state FROM files"); got == "conflict" {
				t.Errorf("a conflict while the disk is away")
			}
			b.mediaIs(map[string]string{"t1": c.text, "t3": c.text})
			delete(b.gone, b.dirs["t2"])
			b.passesLater(4)
			if got := b.text("SELECT state FROM files"); got != "ok" {
				t.Errorf("the file is %s", got)
			}
			b.mediaIs(map[string]string{"t3": c.text})
			if n := b.count("SELECT count(*) FROM trash WHERE disk_id = 't2' AND reason = 'overwritten'"); n != 1 {
				t.Errorf("%d versions in t2's trash, want the old film", n)
			}
		})
	}
}

func TestAFilmPutBesideACopyLeftThereAsAPassWalksIsAConflict(t *testing.T) {
	b := newBenchWith(t, oneReplica, "t1", "t2", "t3")
	b.write("t1", "x.mkv", "the old film")
	b.scan(true)
	b.passesLater(2)
	b.gone[b.dirs["t2"]] = true
	b.passesLater(1)
	put := false
	b.walkFail = map[string]func(call, name string) error{b.dirs["t3"]: func(string, string) error {
		if !put {
			put = true
			pastTick()
			b.write("t3", "x.mkv", "another film, put there")
		}
		return nil
	}}
	b.passesLater(1)
	b.walkFail = nil
	b.passesLater(2)
	if got := b.text("SELECT state FROM files"); !put || got != "conflict" {
		t.Errorf("the file is %s", got)
	}
	b.mediaIs(map[string]string{"t1": "the old film", "t3": "another film, put there"})
}

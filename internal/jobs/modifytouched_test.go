package jobs

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/catalog"
)

func (b *bench) copyWithItsDates(name, text string, disks ...string) {
	b.t.Helper()
	at := time.Unix(1_650_000_000, 0)
	b.write(disks[0], name, text)
	for _, id := range disks {
		if err := os.Chtimes(filepath.Join(b.dirs[id], "media", filepath.FromSlash(name)), at, at); err != nil {
			b.t.Fatal(err)
		}
	}
}

func TestAFilmCopiedOverWithItsDatesThroughMergerfsIsAModification(t *testing.T) {
	const old = "the old film"
	for _, c := range []struct{ name, text string }{{"another size", "a newer film, longer"}, {"the same size", "the new film"}} {
		t.Run(c.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
			b.write("t1", "x.mkv", old)
			b.scan(true)
			b.passesLater(2)
			b.copyWithItsDates("x.mkv", c.text, "t1", "t2", "t3")
			b.passesLater(3)
			if got := b.text("SELECT state FROM files"); got != "ok" {
				t.Errorf("the file is %s", got)
			}
			for _, id := range []string{"t1", "t2", "t3"} {
				if got := b.readMedia(id, "x.mkv"); got != c.text {
					t.Errorf("%s holds %q", id, got)
				}
			}
			if n := b.count("SELECT count(*) FROM trash WHERE reason = 'overwritten'"); n != 2 {
				t.Errorf("%d versions in the trash, want the two before", n)
			}
			if n := b.count("SELECT count(*) FROM copies WHERE state = 'ok' AND (created_by = 'user') = (disk_id = 't1')"); n != 3 {
				t.Errorf("%d copies as they should be, want 3", n)
			}
		})
	}
}

func TestTwoVersionsBesideATouchedCopyAreAConflict(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
	b.write("t1", "x.mkv", "the old film")
	b.scan(true)
	b.passesLater(2)
	b.copyWithItsDates("x.mkv", "the new film", "t1", "t2", "t3")
	b.write("t2", "x.mkv", "another film")
	b.passesLater(3)
	if got := b.text("SELECT state FROM files"); got != "conflict" {
		t.Errorf("the file is %s", got)
	}
	for id, want := range map[string]string{"t1": "the new film", "t2": "another film", "t3": "the old film"} {
		if got := b.readMedia(id, "x.mkv"); got != want {
			t.Errorf("%s holds %q, want %q", id, got, want)
		}
	}
	if n := b.count("SELECT count(*) FROM trash"); n != 0 {
		t.Errorf("%d versions in the trash", n)
	}
}

func TestARejectOfTheModifyGuardKeepsATouchedCopy(t *testing.T) {
	b := guarded(t, "files = 1\npercent = \"100%\"\nwindow = \"10m\"\n", "a", "b")
	b.rewrite("a", "b")
	at := time.Unix(1_650_000_000, 0)
	for _, id := range []string{"t1", "t2"} {
		if err := os.Chtimes(filepath.Join(b.dirs[id], "media", "b"), at, at); err != nil {
			t.Fatal(err)
		}
	}
	if out := b.pass(); !out.Held {
		t.Fatalf("%+v", out)
	}
	if _, err := catalog.AnswerModifyGuard(t.Context(), b.db, "t1", catalog.EventModifyGuardReject, b.now); err != nil {
		t.Fatal(err)
	}
	if out := b.pass(); !slices.Equal(decisionsOf(out), []Decision{{Path: "b", Kind: "conflict"}}) {
		t.Fatalf("%+v", out)
	}
	if got := b.read("t2", "b"); got != "x" {
		t.Errorf("t2 holds %q", got)
	}
	if n := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE f.lpath = CAST('b' AS BLOB) AND c.state = 'ok' AND c.mtime_ns = ?", at.UnixNano()); n != 2 {
		t.Errorf("%d rows took what their look found, want 2", n)
	}
}

func benchWithAnOlderVersionBack(t *testing.T) *bench {
	t.Helper()
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
	b.write("t1", "x.mkv", "the old film")
	for _, name := range []string{"a.mkv", "b.mkv", "c.mkv"} {
		b.write("t2", name, name)
	}
	b.scan(true)
	b.passesLater(2)
	b.gone[b.dirs["t3"]] = true
	b.write("t1", "x.mkv", "a newer film")
	b.passesLater(2)
	delete(b.gone, b.dirs["t3"])
	return b
}

func TestAnOlderVersionThatOnlyTookTheMetadataIsNoVersion(t *testing.T) {
	everywhere := []string{"t1", "t2", "t3"}
	for _, c := range []struct {
		name, want string
		act        func(b *bench)
	}{
		{"written with its dates, another size", "a film newer still", func(b *bench) { b.copyWithItsDates("x.mkv", "a film newer still", everywhere...) }},
		{"written with its dates, the same size", "newest film!", func(b *bench) { b.copyWithItsDates("x.mkv", "newest film!", everywhere...) }},
		{"its dates alone", "a newer film", func(b *bench) { b.copyWithItsDates("x.mkv", "a newer film", everywhere...) }},
		{"its mode alone", "a newer film", func(b *bench) {
			for _, id := range everywhere {
				if err := os.Chmod(filepath.Join(b.dirs[id], "media", "x.mkv"), 0o600); err != nil {
					b.t.Fatal(err)
				}
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := benchWithAnOlderVersionBack(t)
			c.act(b)
			b.passesLater(3)
			if got := b.text("SELECT state FROM files WHERE lpath = CAST('x.mkv' AS BLOB)"); got != "ok" {
				t.Errorf("the file is %s", got)
			}
			b.wantOnEach(everywhere, map[string]string{"x.mkv": c.want})
			if n := b.count("SELECT count(*) FROM copies WHERE state = 'ok'"); n != 12 {
				t.Errorf("%d copies in sync, want 12", n)
			}
			if n := b.count("SELECT count(*) FROM trash WHERE disk_id = 't3' AND reason = 'overwritten'"); n != 1 {
				t.Errorf("%d versions in the trash of t3, want the older one", n)
			}
		})
	}
}

func TestAnOlderVersionWrittenIntoIsAConflict(t *testing.T) {
	b := benchWithAnOlderVersionBack(t)
	b.write("t1", "x.mkv", "newest film!")
	b.write("t3", "x.mkv", "edited here.")
	at := time.Unix(1_650_000_000, 0)
	if err := os.Chtimes(filepath.Join(b.dirs["t3"], "media", "x.mkv"), at, at); err != nil {
		t.Fatal(err)
	}
	b.passesLater(3)
	if got := b.text("SELECT state FROM files WHERE lpath = CAST('x.mkv' AS BLOB)"); got != "conflict" {
		t.Errorf("the file is %s", got)
	}
	for id, want := range map[string]string{"t1": "newest film!", "t3": "edited here."} {
		if got := b.readMedia(id, "x.mkv"); got != want {
			t.Errorf("%s holds %q, want %q", id, got, want)
		}
	}
}

func (b *bench) givenTheDatesOf(name, from, to string) {
	b.t.Helper()
	look, err := os.Stat(filepath.Join(b.dirs[from], "media", name))
	if err != nil {
		b.t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(b.dirs[to], "media", name), look.ModTime(), look.ModTime()); err != nil {
		b.t.Fatal(err)
	}
}

func TestAnOlderVersionThatTookTheMetadataLaterIsNoVersion(t *testing.T) {
	for _, c := range []struct {
		name  string
		later func(b *bench)
		state string
		on    string
	}{
		{"the times of the copy in sync", func(b *bench) { b.givenTheDatesOf("x.mkv", "t1", "t3") }, "ok", "the newer film"},
		{"its mode", func(b *bench) {
			if err := os.Chmod(filepath.Join(b.dirs["t3"], "media", "x.mkv"), 0o600); err != nil {
				b.t.Fatal(err)
			}
		}, "ok", "the newer film"},
		{"times of its own", func(b *bench) {
			at := time.Unix(1_660_000_000, 0)
			if err := os.Chtimes(filepath.Join(b.dirs["t3"], "media", "x.mkv"), at, at); err != nil {
				b.t.Fatal(err)
			}
		}, "conflict", "the old film"},
		{"written into, at another size", func(b *bench) {
			b.write("t3", "x.mkv", "the old film, edited")
			b.givenTheDatesOf("x.mkv", "t1", "t3")
		}, "conflict", "the old film, edited"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
			b.write("t1", "x.mkv", "the old film")
			b.scan(true)
			b.passesLater(2)
			b.gone[b.dirs["t3"]] = true
			b.write("t1", "x.mkv", "the newer film")
			b.passesLater(2)
			if c.name == "its mode" {
				for _, id := range []string{"t1", "t2"} {
					if err := os.Chmod(filepath.Join(b.dirs[id], "media", "x.mkv"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				b.passesLater(2)
			}
			pastTick()
			c.later(b)
			delete(b.gone, b.dirs["t3"])
			b.passesLater(3)
			if got := b.text("SELECT state FROM files"); got != c.state {
				t.Errorf("the file is %s, want %s", got, c.state)
			}
			if got := b.readMedia("t3", "x.mkv"); got != c.on {
				t.Errorf("t3 holds %q, want %q", got, c.on)
			}
			if n := b.count("SELECT count(*) FROM trash WHERE disk_id = 't3' AND reason = 'overwritten'"); n != 0 != (c.state == "ok") {
				t.Errorf("%d versions in the trash of t3", n)
			}
		})
	}
}

func TestAFilmRepairedThenWrittenBeforeAPassSaysSoIsAModification(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 2\n", "t1", "t2", "t3")
	b.write("t1", "x.mkv", "the old film")
	b.scan(true)
	b.passesLater(2)
	b.exec("UPDATE files SET state = 'corrupt'")
	b.copyWithItsDates("x.mkv", "a newer film, longer", "t1", "t2", "t3")
	b.passesLater(4)
	if got := b.text("SELECT state FROM files"); got != "ok" {
		t.Errorf("the file is %s", got)
	}
	for _, id := range []string{"t1", "t2", "t3"} {
		if got := b.readMedia(id, "x.mkv"); got != "a newer film, longer" {
			t.Errorf("%s holds %q", id, got)
		}
	}
}

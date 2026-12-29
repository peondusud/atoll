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

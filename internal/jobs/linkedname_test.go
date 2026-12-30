package jobs

import (
	"testing"

	"github.com/peondusud/atoll/internal/watch"
)

func TestANameLinkedToAFilmAlreadyReadTakesItsHash(t *testing.T) {
	linked := func(t *testing.T, before func(b *bench)) *bench {
		t.Helper()
		b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 1\n", "t1", "t2", "t3")
		b.write("t1", "A/g.mkv", "a film")
		b.write("t2", "A/g.mkv", "a film")
		b.scan(true)
		b.passesLater(2)
		pastTick()
		if before != nil {
			before(b)
		}
		for _, id := range []string{"t1", "t2"} {
			b.mkdir(id, "B")
			b.linkedTo(id, "A/g.mkv", "B/g.mkv")
		}
		pastTick()
		return b
	}
	read := func(b *bench) int {
		return b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id WHERE CAST(f.lpath AS TEXT) = 'B/g.mkv' AND c.verified_ns IS NOT NULL AND c.verify_began_ns IS NOT NULL AND f.blake3 IS NOT NULL")
	}
	t.Run("both disks there", func(t *testing.T) {
		b := linked(t, nil)
		b.pass()
		if n := read(b); n != 2 {
			t.Errorf("%d copies verified, want 2", n)
		}
		if n := b.count("SELECT count(*) FROM file_chunks"); n != 2 {
			t.Errorf("%d files have their chunks, want 2", n)
		}
	})
	t.Run("a dry run", func(t *testing.T) {
		b := linked(t, nil)
		b.dryPass()
		if n := read(b); n != 0 {
			t.Errorf("a dry run verified %d copies", n)
		}
	})
	t.Run("the film changed since its read", func(t *testing.T) {
		b := linked(t, func(b *bench) {
			b.write("t1", "A/g.mkv", "b film")
			pastTick()
		})
		b.pass()
		if n := b.count("SELECT count(*) FROM copies c JOIN files f ON f.id = c.file_id JOIN copies k ON k.disk_id = c.disk_id AND k.file_id <> c.file_id JOIN files g ON g.id = k.file_id WHERE CAST(f.lpath AS TEXT) = 'B/g.mkv' AND c.verified_ns IS NOT NULL AND f.blake3 <> g.blake3"); n != 0 {
			t.Errorf("%d copies verified against another film's hash", n)
		}
		b.passesLater(4)
		for _, name := range []string{"A/g.mkv", "B/g.mkv"} {
			if b.readMedia("t1", name) != "b film" {
				t.Errorf("t1 holds %q at %s", b.readMedia("t1", name), name)
			}
		}
	})
	t.Run("deleted while a disk is away", func(t *testing.T) {
		b := linked(t, nil)
		b.passesLater(2)
		b.gone[b.dirs["t2"]] = true
		b.remove("t1", "B/g.mkv")
		b.passesLater(2)
		delete(b.gone, b.dirs["t2"])
		b.passesLater(3)
		for _, id := range []string{"t1", "t2", "t3"} {
			if got := b.readMedia(id, "B/g.mkv"); got != "absent" {
				t.Errorf("%s holds %q at the name deleted", id, got)
			}
		}
		if got := b.holders("A/g.mkv"); got != "t1:user:ok t2:user:ok" {
			t.Errorf("the film is on %s", got)
		}
	})
}

func TestAPassOfAFewNamesLooksForNoLinkedNameItDidNotAdd(t *testing.T) {
	b := newBenchWith(t, "[defaults]\nsettle = \"0s\"\nreplicas = 0\n", "t1", "t2")
	b.write("t1", "A/g.mkv", "a film")
	b.scan(true)
	b.passesLater(2)
	b.mkdir("t1", "B")
	b.linkedTo("t1", "A/g.mkv", "B/g.mkv")
	b.passesLater(2)
	unread := func() int { return b.count("SELECT count(*) FROM files WHERE blake3 IS NULL") }
	if n := unread(); n != 0 {
		t.Fatalf("%d names have no hash", n)
	}
	b.exec("UPDATE files SET blake3 = NULL WHERE CAST(lpath AS TEXT) = 'B/g.mkv'")
	b.passNames("t1", watch.Named{Path: "Z"})
	if n := unread(); n != 1 {
		t.Errorf("a pass of another name: %d names have no hash, want 1", n)
	}
	b.pass()
	if n := unread(); n != 0 {
		t.Errorf("a whole pass: %d names have no hash", n)
	}
}
